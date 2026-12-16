package sites

import (
	"context"
	"errors"
	"net/netip"
	"testing"

	"github.com/gentoomaniac/pixel-tracker/pkg/config"
)

type fakeResolver struct {
	addrs map[string][]netip.Addr
	fail  bool
	calls int
}

func (f *fakeResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	f.calls++
	if f.fail {
		return nil, errors.New("lookup failed")
	}
	return f.addrs[host], nil
}

func TestResolveAndLookup(t *testing.T) {
	registry := New([]config.Site{{ID: "aaa", Slug: "one", Enabled: true}}, &fakeResolver{})

	if _, ok := registry.Lookup("aaa"); ok {
		t.Fatal("site found before Resolve")
	}
	registry.Resolve(context.Background())
	site, ok := registry.Lookup("aaa")
	if !ok || site.Slug != "one" || !site.Enabled {
		t.Fatalf("Lookup(aaa) = %+v, %v", site, ok)
	}
	if _, ok := registry.Lookup("bbb"); ok {
		t.Error("unknown site found")
	}
}

func TestExclusions(t *testing.T) {
	resolver := &fakeResolver{addrs: map[string][]netip.Addr{
		"home.example.org": {netip.MustParseAddr("203.0.113.7"), netip.MustParseAddr("2001:db8::7")},
	}}
	sites := []config.Site{{
		ID:         "aaa",
		Exclusions: []string{"10.1.1.0/24", "::ffff:198.51.100.0/120", "192.0.2.5", "home.example.org"},
	}}
	registry := New(sites, resolver)
	registry.Resolve(context.Background())
	site, _ := registry.Lookup("aaa")

	tests := map[string]bool{
		"10.1.1.200":         true,
		"10.1.2.1":           false,
		"198.51.100.77":      true,
		"198.51.101.1":       false,
		"192.0.2.5":          true,
		"192.0.2.6":          false,
		"203.0.113.7":        true,
		"::ffff:203.0.113.7": true,
		"2001:db8::7":        true,
		"2001:db8::8":        false,
	}
	for addr, want := range tests {
		if got := site.Excludes(netip.MustParseAddr(addr)); got != want {
			t.Errorf("Excludes(%s) = %v, want %v", addr, got, want)
		}
	}
}

func TestFailedLookupKeepsLastAddresses(t *testing.T) {
	resolver := &fakeResolver{addrs: map[string][]netip.Addr{
		"home.example.org": {netip.MustParseAddr("203.0.113.7")},
	}}
	sites := []config.Site{{ID: "aaa", Exclusions: []string{"home.example.org"}}}
	registry := New(sites, resolver)
	ctx := context.Background()
	registry.Resolve(ctx)

	resolver.fail = true
	registry.Resolve(ctx)
	site, _ := registry.Lookup("aaa")
	if !site.Excludes(netip.MustParseAddr("203.0.113.7")) {
		t.Error("failed lookup dropped the last good address")
	}

	resolver.fail = false
	resolver.addrs["home.example.org"] = []netip.Addr{netip.MustParseAddr("203.0.113.8")}
	registry.Resolve(ctx)
	site, _ = registry.Lookup("aaa")
	if site.Excludes(netip.MustParseAddr("203.0.113.7")) || !site.Excludes(netip.MustParseAddr("203.0.113.8")) {
		t.Error("address change not followed")
	}
}

func TestHostnameResolvedOncePerResolve(t *testing.T) {
	resolver := &fakeResolver{addrs: map[string][]netip.Addr{}}
	sites := []config.Site{
		{ID: "aaa", Exclusions: []string{"home.example.org"}},
		{ID: "bbb", Exclusions: []string{"home.example.org"}},
	}
	registry := New(sites, resolver)
	registry.Resolve(context.Background())
	if resolver.calls != 1 {
		t.Errorf("lookups = %d, want 1", resolver.calls)
	}
}
