package metrics

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/gentoomaniac/pixel-tracker/pkg/store"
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

func TestSyncCreatesInfoAndZeroCounters(t *testing.T) {
	m := newMetrics()
	m.Sync([]store.Site{{Slug: "blog", Name: "My Blog", Enabled: true}})

	assertScrape(t, m, []string{
		`pixel_site_info{enabled="true",name="My Blog",site="blog"} 1`,
		`pixel_ignored_total{reason="unknown_site",site="blog"} 0`,
		`pixel_ignored_total{reason="dnt",site="blog"} 0`,
		`pixel_ignored_total{reason="unknown_site",site="unknown"} 0`,
		`pixel_geoip_build_timestamp_seconds 1.7e+09`,
	}, nil)
	if got := testutil.CollectAndCount(m.ignored); got != 12 {
		t.Errorf("ignored series = %d, want 6 reasons for blog and for unknown", got)
	}
	body := scrape(t, m)
	for _, name := range []string{"go_goroutines", "process_open_fds"} {
		if !strings.Contains(body, name) {
			t.Errorf("scrape lacks %s", name)
		}
	}
}

func TestSyncDropsGoneAndChangedSites(t *testing.T) {
	m := newMetrics()
	m.Sync([]store.Site{
		{Slug: "blog", Name: "Blog", Enabled: true},
		{Slug: "shop", Name: "Shop", Enabled: true},
	})
	m.Sync([]store.Site{{Slug: "blog", Name: "Blog", Enabled: false}})

	assertScrape(t, m,
		[]string{`pixel_site_info{enabled="false",name="Blog",site="blog"} 1`},
		[]string{`enabled="true"`, `pixel_site_info{enabled="true",name="Shop"`})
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
	if got := m.HitsSinceStart("blog"); got != 3 {
		t.Errorf("HitsSinceStart(blog) = %v, want 3", got)
	}
	if got := m.HitsSinceStart("none"); got != 0 {
		t.Errorf("HitsSinceStart(none) = %v", got)
	}
}

func TestResetSiteKeepsOtherSitesAndZeroCounters(t *testing.T) {
	m := newMetrics()
	m.Sync([]store.Site{{Slug: "blog", Name: "Blog", Enabled: true}, {Slug: "shop", Name: "Shop", Enabled: true}})
	m.Hit("blog", "DE")
	m.Hit("shop", "DE")
	m.Ignored("blog", "bot")

	m.ResetSite("blog")

	assertScrape(t, m, []string{
		`pixel_ignored_total{reason="bot",site="blog"} 0`,
		`pixel_hits_total{country="DE",site="shop"} 1`,
		`pixel_site_info{enabled="true",name="Blog",site="blog"} 1`,
	}, []string{`pixel_hits_total{country="DE",site="blog"}`})
}

func TestDeleteSiteRemovesEverySeries(t *testing.T) {
	m := newMetrics()
	m.Sync([]store.Site{{Slug: "blog", Name: "Blog", Enabled: true}, {Slug: "shop", Name: "Shop", Enabled: true}})
	m.Hit("blog", "DE")

	m.DeleteSite("blog")

	assertScrape(t, m,
		[]string{`pixel_site_info{enabled="true",name="Shop",site="shop"} 1`},
		[]string{`site="blog"`})

	// A later sync must not trip over the info series that is already gone.
	m.Sync([]store.Site{{Slug: "shop", Name: "Shop", Enabled: true}})
}
