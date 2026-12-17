// Package metrics exports the counters of DESIGN.md "Metrics" and implements pixel.Recorder.
//
// Labels only ever hold configured site slugs, the fixed ignore reasons and country codes, never
// anything taken from a request.
package metrics

import (
	"net/http"
	"strconv"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/gentoomaniac/pixel-tracker/pkg/config"
	"github.com/gentoomaniac/pixel-tracker/pkg/geo"
	"github.com/gentoomaniac/pixel-tracker/pkg/pixel"
)

const (
	hitsName  = "pixel_hits_total"
	siteLabel = "site"
)

var ignoreReasons = []string{
	pixel.ReasonUnknownSite, pixel.ReasonDisabled, pixel.ReasonExcluded,
	pixel.ReasonReferer, pixel.ReasonBot, pixel.ReasonDNT,
}

type Metrics struct {
	registry *prometheus.Registry
	hits     *prometheus.CounterVec
	ignored  *prometheus.CounterVec
	info     *prometheus.GaugeVec
}

// New registers all metrics on a registry of its own. geoBuildEpoch returns the build time of
// the loaded geo database in Unix seconds; it is read on every scrape, so reloads show up.
func New(geoBuildEpoch func() int64) *Metrics {
	m := &Metrics{
		registry: prometheus.NewRegistry(),
		hits: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: hitsName, Help: "Counted page views.",
		}, []string{siteLabel, "country"}),
		ignored: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "pixel_ignored_total", Help: "Requests that were not counted.",
		}, []string{siteLabel, "reason"}),
		info: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "pixel_site_info", Help: "One per configured site, always 1.",
		}, []string{siteLabel, "name", "enabled"}),
	}
	m.registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		m.hits, m.ignored, m.info,
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Name: "pixel_geoip_build_timestamp_seconds",
			Help: "Build date of the loaded geo database, 0 if none is loaded.",
		}, func() float64 { return float64(geoBuildEpoch()) }),
	)
	// Unknown IDs only ever count as unknown_site, so that is the one zero series they need.
	m.ignored.WithLabelValues(pixel.UnknownSite, pixel.ReasonUnknownSite)
	return m
}

// Handler serves the metrics in the Prometheus text format.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}

func (m *Metrics) Hit(site, country string) {
	m.hits.WithLabelValues(site, country).Inc()
}

func (m *Metrics) Ignored(site, reason string) {
	m.ignored.WithLabelValues(site, reason).Inc()
}

// RegisterSites sets pixel_site_info and creates the ignored and hit counters at 0 for the
// configured sites, once at startup. Prometheus' increase() doesn't count a series' first
// sample, so a counter that first appears at 1 would lose that hit on the dashboard.
func (m *Metrics) RegisterSites(configured []config.Site) {
	for _, site := range configured {
		m.info.WithLabelValues(site.Slug, site.Name, strconv.FormatBool(site.Enabled)).Set(1)
		m.precreateIgnored(site.Slug)
		for _, country := range geo.Countries {
			m.hits.WithLabelValues(site.Slug, country)
		}
	}
}

func (m *Metrics) precreateIgnored(slug string) {
	for _, reason := range ignoreReasons {
		m.ignored.WithLabelValues(slug, reason)
	}
}
