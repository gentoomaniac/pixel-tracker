// Package sites keeps the configured sites in memory for the pixel path, so a hit never touches
// the database (DESIGN.md "Storage"), and resolves hostname exclusions (DESIGN.md "Exclusions").
package sites

import (
	"context"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/gentoomaniac/pixel-tracker/pkg/store"
)

const (
	// RefreshInterval is how often hostname exclusions are resolved again, to follow dynamic IPs.
	RefreshInterval = 5 * time.Minute
	lookupTimeout   = 5 * time.Second
)

// Source lists the sites to serve; *store.Store implements it.
type Source interface {
	ListSites(ctx context.Context) ([]store.Site, error)
}

// Resolver looks up a hostname's addresses; *net.Resolver implements it.
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// Site is the read-only, pixel-path view of a store.Site.
type Site struct {
	ID             string
	Slug           string
	AllowedHosts   []string
	Enabled        bool
	RequireReferer bool
	CountBots      bool
	RespectDNT     bool

	// excluded holds the CIDRs and IPs of the exclusion entries plus the resolved hostnames.
	excluded []netip.Prefix
}

// Excludes reports whether page views from addr must be ignored.
func (s *Site) Excludes(addr netip.Addr) bool {
	addr = addr.Unmap()
	for _, prefix := range s.excluded {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// snapshot is replaced as a whole on every reload, so readers need no lock.
type snapshot struct {
	sites map[string]*Site
	// resolved holds the last good addresses per exclusion hostname.
	resolved map[string][]netip.Addr
}

type Registry struct {
	source   Source
	resolver Resolver

	// OnReload, if set before the first Reload, is called with the stored sites after every
	// successful Reload, e.g. to keep the metrics in line with the configured sites.
	OnReload func([]store.Site)

	reloadMu sync.Mutex // serialises Reload; readers use current only
	current  atomic.Pointer[snapshot]
}

// New returns an empty registry; call Reload to fill it.
func New(source Source, resolver Resolver) *Registry {
	r := &Registry{source: source, resolver: resolver}
	r.current.Store(&snapshot{})
	return r
}

// Lookup returns the site with this ID, without touching the database.
func (r *Registry) Lookup(id string) (*Site, bool) {
	site, ok := r.current.Load().sites[id]
	return site, ok
}

// Reload reads all sites from the source and resolves their exclusion hostnames. On an error
// from the source the previous sites stay; a hostname that fails keeps its last good addresses.
func (r *Registry) Reload(ctx context.Context) error {
	r.reloadMu.Lock()
	defer r.reloadMu.Unlock()

	storedSites, err := r.source.ListSites(ctx)
	if err != nil {
		return err
	}
	previous := r.current.Load()
	next := &snapshot{
		sites:    make(map[string]*Site, len(storedSites)),
		resolved: map[string][]netip.Addr{},
	}

	for _, stored := range storedSites {
		site := &Site{
			ID:             stored.ID,
			Slug:           stored.Slug,
			AllowedHosts:   stored.AllowedHosts,
			Enabled:        stored.Enabled,
			RequireReferer: stored.RequireReferer,
			CountBots:      stored.CountBots,
			RespectDNT:     stored.RespectDNT,
		}
		for _, entry := range stored.Exclusions {
			if prefix, err := netip.ParsePrefix(entry); err == nil {
				site.excluded = append(site.excluded, unmapPrefix(prefix).Masked())
			} else if addr, err := netip.ParseAddr(entry); err == nil {
				site.excluded = append(site.excluded, hostPrefix(addr))
			} else {
				for _, addr := range r.resolve(ctx, entry, previous, next) {
					site.excluded = append(site.excluded, hostPrefix(addr))
				}
			}
		}
		next.sites[site.ID] = site
	}

	r.current.Store(next)
	if r.OnReload != nil {
		r.OnReload(storedSites)
	}
	return nil
}

// resolve returns the addresses of hostname, looking it up once per reload. A failed lookup
// falls back to the previous snapshot. Only the hostname is logged, never an address.
func (r *Registry) resolve(ctx context.Context, hostname string, previous, next *snapshot) []netip.Addr {
	if addrs, done := next.resolved[hostname]; done {
		return addrs
	}

	lookupCtx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	addrs, err := r.resolver.LookupNetIP(lookupCtx, "ip", hostname)
	if err != nil {
		log.Warn().Err(err).Str("hostname", hostname).Msg("resolving excluded hostname failed, keeping the last addresses")
		addrs = previous.resolved[hostname]
	}
	next.resolved[hostname] = addrs
	return addrs
}

// Run reloads every RefreshInterval until ctx is done.
func (r *Registry) Run(ctx context.Context) {
	ticker := time.NewTicker(RefreshInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := r.Reload(ctx); err != nil {
				log.Error().Err(err).Msg("reloading sites failed, keeping the previous ones")
			}
		}
	}
}

// unmapPrefix turns ::ffff:a.b.c.d/N into a.b.c.d/(N-96), because client addresses are
// unmapped before matching and a mapped prefix would never match.
func unmapPrefix(prefix netip.Prefix) netip.Prefix {
	if !prefix.Addr().Is4In6() || prefix.Bits() < 96 {
		return prefix
	}
	return netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96)
}

// hostPrefix is the single-address prefix of addr, with IPv4-mapped IPv6 turned into IPv4.
func hostPrefix(addr netip.Addr) netip.Prefix {
	addr = addr.Unmap()
	return netip.PrefixFrom(addr, addr.BitLen())
}
