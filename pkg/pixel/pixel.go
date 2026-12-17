// Package pixel serves the public pixel (DESIGN.md "Pixel request").
//
// Nothing here logs, stores or exports the client IP or a header value: they are compared
// against the site's filters and then go out of scope with the request.
package pixel

import (
	"io"
	"log"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gentoomaniac/pixel-tracker/pkg/config"
	"github.com/gentoomaniac/pixel-tracker/pkg/sites"
)

// transparentGIF is the 43-byte 1x1 transparent GIF every valid route answers with.
const transparentGIF = "GIF89a\x01\x00\x01\x00\x80\x00\x00\x00\x00\x00\xff\xff\xff" +
	"!\xf9\x04\x01\x00\x00\x00\x00,\x00\x00\x00\x00\x01\x00\x01\x00\x00\x02\x02D\x01\x00;"

// Reasons of the ignored requests, the `reason` label of pixel_ignored_total.
const (
	ReasonUnknownSite = "unknown_site"
	ReasonDisabled    = "disabled"
	ReasonExcluded    = "excluded"
	ReasonReferer     = "referer"
	ReasonBot         = "bot"
	ReasonDNT         = "dnt"
)

// UnknownSite is the site label of requests for IDs that don't exist.
const UnknownSite = config.UnknownSiteSlug

const (
	pathPrefix = "/p/"
	pathSuffix = ".gif"
)

// botMarkers are lower-case substrings of User-Agents that are not people. Deliberately short.
var botMarkers = []string{
	"bot", "crawl", "spider", "slurp", "headless", "curl", "wget", "python-requests", "go-http-client",
}

// Sites looks up a site by the ID in the pixel URL; *sites.Registry implements it.
type Sites interface {
	Lookup(id string) (*sites.Site, bool)
}

// Recorder counts the outcome of each request; the metrics implement it.
type Recorder interface {
	Hit(site, country string)
	Ignored(site, reason string)
}

type Handler struct {
	Sites Sites
	// TrustedProxies are the peers whose X-Forwarded-For header is believed.
	TrustedProxies []netip.Prefix
	// Country returns the ISO 3166 alpha-2 code of addr, "private" or "unknown".
	Country  func(addr netip.Addr) string
	Recorder Recorder
}

// ServeHTTP answers GET and HEAD /p/{id}.gif; everything else is a bare 404. It routes by hand
// because http.ServeMux would answer 405 with an Allow header and redirect unclean paths.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id, ok := pixelID(r)
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}

	header := w.Header()
	header.Set("Content-Type", "image/gif")
	header.Set("Content-Length", strconv.Itoa(len(transparentGIF)))
	header.Set("Cache-Control", "no-store")
	if r.Method == http.MethodGet {
		io.WriteString(w, transparentGIF)
	}

	// The response is on the wire before the filters run, so its timing is the same for
	// unknown, disabled, filtered and counted IDs.
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
	h.count(id, r)
}

// pixelID extracts {id} from the path of a GET or HEAD request for /p/{id}.gif.
func pixelID(r *http.Request) (string, bool) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return "", false
	}
	id, ok := strings.CutPrefix(r.URL.Path, pathPrefix)
	if !ok {
		return "", false
	}
	id, ok = strings.CutSuffix(id, pathSuffix)
	if !ok || id == "" || strings.Contains(id, "/") {
		return "", false
	}
	return id, true
}

// count applies the steps of DESIGN.md "Pixel request" and records the outcome.
func (h *Handler) count(id string, r *http.Request) {
	site, ok := h.Sites.Lookup(id)
	if !ok {
		h.Recorder.Ignored(UnknownSite, ReasonUnknownSite)
		return
	}
	if !site.Enabled {
		h.Recorder.Ignored(site.Slug, ReasonDisabled)
		return
	}

	clientIP := h.clientIP(r)
	if clientIP.IsValid() && site.Excludes(clientIP) {
		h.Recorder.Ignored(site.Slug, ReasonExcluded)
		return
	}
	if !refererAllowed(site, r.Referer()) {
		h.Recorder.Ignored(site.Slug, ReasonReferer)
		return
	}
	if !site.CountBots && isBot(r.UserAgent()) {
		h.Recorder.Ignored(site.Slug, ReasonBot)
		return
	}
	if site.RespectDNT && (r.Header.Get("DNT") == "1" || r.Header.Get("Sec-GPC") == "1") {
		h.Recorder.Ignored(site.Slug, ReasonDNT)
		return
	}

	country := "unknown"
	if clientIP.IsValid() {
		country = h.Country(clientIP)
	}
	h.Recorder.Hit(site.Slug, country)
}

// clientIP is the TCP peer or, if that is a trusted proxy, the right-most X-Forwarded-For
// entry that is not one. A malformed entry stops the walk and the peer is used, because
// guessing a client from a header we can't read would let visitors pick their own country.
// It returns the zero Addr if even the peer is unreadable.
func (h *Handler) clientIP(r *http.Request) netip.Addr {
	peerPort, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	peer := peerPort.Addr().Unmap()
	if !h.isTrustedProxy(peer) {
		return peer
	}

	entries := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(entries) - 1; i >= 0; i-- {
		addr, err := netip.ParseAddr(strings.TrimSpace(entries[i]))
		if err != nil {
			return peer
		}
		addr = addr.Unmap()
		if !h.isTrustedProxy(addr) {
			return addr
		}
	}
	return peer
}

func (h *Handler) isTrustedProxy(addr netip.Addr) bool {
	for _, prefix := range h.TrustedProxies {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// refererAllowed accepts a missing Referer unless the site requires one, and any Referer if
// the site lists no allowed hosts.
func refererAllowed(site *sites.Site, referer string) bool {
	if referer == "" {
		return !site.RequireReferer
	}
	if len(site.AllowedHosts) == 0 {
		return true
	}
	parsed, err := url.Parse(referer)
	if err != nil {
		return false
	}
	for _, allowed := range site.AllowedHosts {
		if strings.EqualFold(parsed.Hostname(), allowed) {
			return true
		}
	}
	return false
}

func isBot(userAgent string) bool {
	if userAgent == "" {
		return true
	}
	userAgent = strings.ToLower(userAgent)
	for _, marker := range botMarkers {
		if strings.Contains(userAgent, marker) {
			return true
		}
	}
	return false
}

// NewServer returns the public listener with the hardening of DESIGN.md "Exposing only the
// pixel". Its ErrorLog discards everything: net/http's messages include the peer address.
func NewServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    8 << 10,
		// Otherwise net/http answers `OPTIONS *` with 200 and an Allow header itself.
		DisableGeneralOptionsHandler: true,
		ErrorLog:                     log.New(io.Discard, "", 0),
	}
}
