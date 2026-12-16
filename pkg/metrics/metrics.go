// Package metrics exports the counters of DESIGN.md "Metrics" and implements pixel.Recorder.
//
// Labels only ever hold configured site slugs, the fixed ignore reasons and country codes, never
// anything taken from a request.
package metrics

import (
	"net/http"
	"strconv"
	"sync"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/gentoomaniac/pixel-tracker/pkg/pixel"
	"github.com/gentoomaniac/pixel-tracker/pkg/store"
)

const (
	hitsName  = "pixel_hits_total"
	siteLabel = "site"
)

var ignoreReasons = []string{
	pixel.ReasonUnknownSite, pixel.ReasonDisabled, pixel.ReasonExcluded,
	pixel.ReasonReferer, pixel.ReasonBot, pixel.ReasonDNT,
}

// siteInfo is what pixel_site_info carries besides the slug.
type siteInfo struct {
	name    string
	enabled bool
}

type Metrics struct {
	registry *prometheus.Registry
	hits     *prometheus.CounterVec
	ignored  *prometheus.CounterVec
	info     *prometheus.GaugeVec

	mu        sync.Mutex // guards infoSites
	infoSites map[string]siteInfo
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
		infoSites: map[string]siteInfo{},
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
	m.precreateIgnored(pixel.UnknownSite)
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

// Sync makes the per-site series match the configured sites: it sets pixel_site_info (dropping
// the series of removed or renamed sites) and creates the ignored counters at 0. Hit counters
// can't be created up front because the countries aren't known.
func (m *Metrics) Sync(configured []store.Site) {
	m.mu.Lock()
	defer m.mu.Unlock()

	current := make(map[string]siteInfo, len(configured))
	for _, site := range configured {
		current[site.Slug] = siteInfo{name: site.Name, enabled: site.Enabled}
	}
	for slug, old := range m.infoSites {
		if now, kept := current[slug]; !kept || now != old {
			m.info.DeleteLabelValues(slug, old.name, strconv.FormatBool(old.enabled))
		}
	}
	for slug, now := range current {
		m.info.WithLabelValues(slug, now.name, strconv.FormatBool(now.enabled)).Set(1)
		m.precreateIgnored(slug)
	}
	m.infoSites = current
}

// ResetSite zeroes the counters of a site, for the admin UI.
func (m *Metrics) ResetSite(slug string) {
	m.deleteCounters(slug)
	m.precreateIgnored(slug)
}

// DeleteSite removes every series of a site, for the admin UI.
func (m *Metrics) DeleteSite(slug string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.deleteCounters(slug)
	m.info.DeletePartialMatch(prometheus.Labels{siteLabel: slug})
	delete(m.infoSites, slug)
}

// HitsSinceStart is the number of counted page views of a site since the start or the last
// reset, over all countries.
func (m *Metrics) HitsSinceStart(slug string) float64 {
	families, err := m.registry.Gather()
	if err != nil {
		return 0
	}
	var total float64
	for _, family := range families {
		if family.GetName() != hitsName {
			continue
		}
		for _, metric := range family.GetMetric() {
			for _, label := range metric.GetLabel() {
				if label.GetName() == siteLabel && label.GetValue() == slug {
					total += metric.GetCounter().GetValue()
				}
			}
		}
	}
	return total
}

func (m *Metrics) deleteCounters(slug string) {
	m.hits.DeletePartialMatch(prometheus.Labels{siteLabel: slug})
	m.ignored.DeletePartialMatch(prometheus.Labels{siteLabel: slug})
}

func (m *Metrics) precreateIgnored(slug string) {
	for _, reason := range ignoreReasons {
		m.ignored.WithLabelValues(slug, reason)
	}
}
