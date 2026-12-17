package metrics

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/gentoomaniac/pixel-tracker/pkg/config"
	"github.com/gentoomaniac/pixel-tracker/pkg/geo"
)

func newMetrics() *Metrics { return New(func() int64 { return 1700000000 }) }

func scrape(t *testing.T, m *Metrics) string {
	t.Helper()
	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	return rec.Body.String()
}

func assertScrape(t *testing.T, m *Metrics, present, absent []string) {
	t.Helper()
	body := scrape(t, m)
	for _, line := range present {
		if !strings.Contains(body, line+"\n") {
			t.Errorf("scrape lacks %q", line)
		}
	}
	for _, text := range absent {
		if strings.Contains(body, text) {
			t.Errorf("scrape has %q", text)
		}
	}
}

func TestRegisterSitesCreatesInfoAndZeroCounters(t *testing.T) {
	m := newMetrics()
	m.RegisterSites([]config.Site{{Slug: "blog", Name: "My Blog", Enabled: true}})

	assertScrape(t, m, []string{
		`pixel_site_info{enabled="true",name="My Blog",site="blog"} 1`,
		`pixel_ignored_total{reason="unknown_site",site="blog"} 0`,
		`pixel_ignored_total{reason="dnt",site="blog"} 0`,
		`pixel_ignored_total{reason="unknown_site",site="unknown"} 0`,
		`pixel_hits_total{country="SE",site="blog"} 0`,
		`pixel_hits_total{country="XK",site="blog"} 0`,
		`pixel_hits_total{country="unknown",site="blog"} 0`,
		`pixel_hits_total{country="private",site="blog"} 0`,
		`pixel_geoip_build_timestamp_seconds 1.7e+09`,
	}, []string{`pixel_hits_total{country="SE",site="unknown"}`, `reason="dnt",site="unknown"`})
	if got := testutil.CollectAndCount(m.hits); got != len(geo.Countries) {
		t.Errorf("hit series = %d, want one per country for blog only", got)
	}
	if got := testutil.CollectAndCount(m.ignored); got != 7 {
		t.Errorf("ignored series = %d, want 6 reasons for blog and unknown_site for unknown", got)
	}
	body := scrape(t, m)
	for _, name := range []string{"go_goroutines", "process_open_fds"} {
		if !strings.Contains(body, name) {
			t.Errorf("scrape lacks %s", name)
		}
	}
}

func TestRecording(t *testing.T) {
	m := newMetrics()
	m.Hit("blog", "DE")
	m.Hit("blog", "DE")
	m.Hit("blog", "FR")
	m.Hit("shop", "DE")
	m.Ignored("blog", "bot")

	if got := testutil.ToFloat64(m.hits.WithLabelValues("blog", "DE")); got != 2 {
		t.Errorf("blog DE = %v", got)
	}
}
