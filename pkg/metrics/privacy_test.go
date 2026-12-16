package metrics

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/gentoomaniac/pixel-tracker/pkg/pixel"
	"github.com/gentoomaniac/pixel-tracker/pkg/sites"
	"github.com/gentoomaniac/pixel-tracker/pkg/store"
)

type storedSites []store.Site

func (s storedSites) ListSites(context.Context) ([]store.Site, error) { return s, nil }

type noResolver struct{}

func (noResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return nil, nil
}

// TestNoClientDataInMetricsOrLogs drives the real handler with the real recorder and checks that
// neither the scrape nor the debug log contains a client address or any header value.
func TestNoClientDataInMetricsOrLogs(t *testing.T) {
	var logged bytes.Buffer
	previous := log.Logger
	log.Logger = zerolog.New(&logged).Level(zerolog.DebugLevel)
	t.Cleanup(func() { log.Logger = previous })

	configured := []store.Site{
		{ID: "open", Slug: "open", Name: "Open", Enabled: true},
		{ID: "strict", Slug: "strict", Name: "Strict", Enabled: true, AllowedHosts: []string{"allowed.example"}},
	}
	registry := sites.New(storedSites(configured), noResolver{})
	m := newMetrics()
	registry.OnReload = m.Sync
	if err := registry.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	handler := &pixel.Handler{
		Sites:          registry,
		TrustedProxies: []netip.Prefix{netip.MustParsePrefix("172.16.0.0/12")},
		Country:        func(netip.Addr) string { return "DE" },
		Recorder:       m,
	}

	// Each request carries values that must never show up; every outcome is exercised.
	forbidden := []string{
		"198.51.100.23", "203.0.113.77", "192.0.2.99", // peer, forwarded client, spoofed hop
		"ua-marker-5e1f", "referer-marker-9c2d", "cookie-marker-71aa", "xff-marker-33be", "custom-marker-b4d0",
	}
	requests := []struct {
		target, remoteAddr string
		headers            map[string]string
	}{
		{"/p/open.gif", "198.51.100.23:4711", map[string]string{ // counted, direct peer
			"User-Agent": "Mozilla/5.0 ua-marker-5e1f", "Referer": "https://referer-marker-9c2d.example/page",
			"Cookie": "session=cookie-marker-71aa", "X-Custom": "custom-marker-b4d0",
		}},
		{"/p/open.gif", "172.16.0.5:4711", map[string]string{ // counted, client from X-Forwarded-For
			"X-Forwarded-For": "192.0.2.99, 203.0.113.77, 172.16.0.9", "X-Marker": "xff-marker-33be",
			"User-Agent": "Mozilla/5.0 ua-marker-5e1f",
		}},
		{"/p/strict.gif", "198.51.100.23:4711", map[string]string{ // ignored: referer
			"Referer": "https://referer-marker-9c2d.example/", "User-Agent": "Mozilla/5.0 ua-marker-5e1f",
		}},
		{"/p/open.gif", "198.51.100.23:4711", map[string]string{ // ignored: bot
			"User-Agent": "ua-marker-5e1f Googlebot",
		}},
		{"/p/ua-marker-5e1f.gif", "203.0.113.77:1", nil}, // ignored: unknown site
	}
	for _, r := range requests {
		req := httptest.NewRequest(http.MethodGet, r.target, nil)
		req.RemoteAddr = r.remoteAddr
		for name, value := range r.headers {
			req.Header.Set(name, value)
		}
		handler.ServeHTTP(httptest.NewRecorder(), req)
	}

	scraped := scrape(t, m)
	for _, want := range []string{
		`pixel_hits_total{country="DE",site="open"} 2`,
		`pixel_ignored_total{reason="referer",site="strict"} 1`,
		`pixel_ignored_total{reason="bot",site="open"} 1`,
		`pixel_ignored_total{reason="unknown_site",site="unknown"} 1`,
	} {
		if !strings.Contains(scraped, want) {
			t.Fatalf("scrape lacks %q, so the test would prove nothing", want)
		}
	}
	for _, value := range forbidden {
		if strings.Contains(scraped, value) {
			t.Errorf("scrape contains %q", value)
		}
		if strings.Contains(logged.String(), value) {
			t.Errorf("log contains %q", value)
		}
	}
	if logged.Len() != 0 {
		t.Errorf("unexpected log output: %s", logged.String())
	}
}
