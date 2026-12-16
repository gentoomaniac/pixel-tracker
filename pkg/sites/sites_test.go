package sites

import (
	"context"
	"errors"
	"net/netip"
	"testing"

	"github.com/gentoomaniac/pixel-tracker/pkg/store"
)

type fakeSource struct {
	sites []store.Site
	err   error
}

func (f *fakeSource) ListSites(context.Context) ([]store.Site, error) { return f.sites, f.err }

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

func TestOnReloadGetsTheStoredSitesAfterEverySuccessfulReload(t *testing.T) {
	source := &fakeSource{sites: []store.Site{{ID: "aaa", Slug: "one"}}}
	registry := New(source, &fakeResolver{})
	var seen [][]store.Site
	registry.OnReload = func(stored []store.Site) { seen = append(seen, stored) }

	if err := registry.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	source.err = errors.New("db down")
	if err := registry.Reload(context.Background()); err == nil {
		t.Fatal("Reload succeeded with a failing source")
	}

	if len(seen) != 1 || len(seen[0]) != 1 || seen[0][0].Slug != "one" {
		t.Errorf("OnReload calls = %+v, want one call with site one", seen)
	}
}

func TestReloadAndLookup(t *testing.T) {
	source := &fakeSource{sites: []store.Site{{ID: "aaa", Slug: "one", Enabled: true}}}
	registry := New(source, &fakeResolver{})

	if _, ok := registry.Lookup("aaa"); ok {
		t.Fatal("site found before the first reload")
	}
	if err := registry.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	site, ok := registry.Lookup("aaa")
	if !ok || site.Slug != "one" || !site.Enabled {
		t.Fatalf("Lookup(aaa) = %+v, %v", site, ok)
	}

	source.sites = []store.Site{{ID: "bbb", Slug: "two"}}
	if err := registry.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := registry.Lookup("aaa"); ok {
		t.Error("deleted site still found")
	}
	if _, ok := registry.Lookup("bbb"); !ok {
		t.Error("new site not found")
	}

	source.err = errors.New("db down")
	if err := registry.Reload(context.Background()); err == nil {
		t.Error("Reload hid the source error")
	}
	if _, ok := registry.Lookup("bbb"); !ok {
		t.Error("failed reload dropped the previous sites")
	}
}

func TestExclusions(t *testing.T) {
	resolver := &fakeResolver{addrs: map[string][]netip.Addr{
		"home.example.org": {netip.MustParseAddr("203.0.113.7"), netip.MustParseAddr("2001:db8::7")},
	}}
	source := &fakeSource{sites: []store.Site{{
		ID:         "aaa",
		Exclusions: []string{"10.1.1.0/24", "::ffff:198.51.100.0/120", "192.0.2.5", "home.example.org"},
	}}}
	registry := New(source, resolver)
	if err := registry.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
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
	source := &fakeSource{sites: []store.Site{{ID: "aaa", Exclusions: []string{"home.example.org"}}}}
	registry := New(source, resolver)
	ctx := context.Background()
	if err := registry.Reload(ctx); err != nil {
		t.Fatal(err)
	}

	resolver.fail = true
	if err := registry.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	site, _ := registry.Lookup("aaa")
	if !site.Excludes(netip.MustParseAddr("203.0.113.7")) {
		t.Error("failed lookup dropped the last good address")
	}

	resolver.fail = false
	resolver.addrs["home.example.org"] = []netip.Addr{netip.MustParseAddr("203.0.113.8")}
	if err := registry.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	site, _ = registry.Lookup("aaa")
	if site.Excludes(netip.MustParseAddr("203.0.113.7")) || !site.Excludes(netip.MustParseAddr("203.0.113.8")) {
		t.Error("address change not followed")
	}
}

func TestHostnameResolvedOncePerReload(t *testing.T) {
	resolver := &fakeResolver{addrs: map[string][]netip.Addr{}}
	source := &fakeSource{sites: []store.Site{
		{ID: "aaa", Exclusions: []string{"home.example.org"}},
		{ID: "bbb", Exclusions: []string{"home.example.org"}},
	}}
	registry := New(source, resolver)
	if err := registry.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	if resolver.calls != 1 {
		t.Errorf("lookups = %d, want 1", resolver.calls)
	}
}
