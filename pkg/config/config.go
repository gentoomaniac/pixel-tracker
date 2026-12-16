// Package config loads the YAML config file described in DESIGN.md "Configuration".
package config

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strings"

	"gopkg.in/yaml.v2"
)

const (
	defaultPublicListen = ":8080"
	defaultAdminListen  = ":8081"
)

// envReference matches ${env:NAME} and ${env:NAME:-default}.
var envReference = regexp.MustCompile(`\${env:(?P<Env>[a-zA-Z0-9-_]+)(:-(?P<Default>[^}]*))?}`)

// EnvString is a string that expands every ${env:NAME:-default} reference in it, so secrets
// can come from the environment while the config file stays public.
type EnvString string

func (e *EnvString) UnmarshalYAML(unmarshal func(interface{}) error) error {
	var str string
	if err := unmarshal(&str); err != nil {
		return err
	}

	*e = EnvString(envReference.ReplaceAllStringFunc(str, func(reference string) string {
		matches := envReference.FindStringSubmatch(reference)
		if value, ok := os.LookupEnv(matches[1]); ok {
			return value
		}
		return matches[3]
	}))

	return nil
}

// file is the config as written in YAML, before validation.
type file struct {
	PublicListen   EnvString   `yaml:"public_listen"`
	AdminListen    EnvString   `yaml:"admin_listen"`
	Database       EnvString   `yaml:"database"`
	GeoIPDatabase  EnvString   `yaml:"geoip_database"`
	TrustedProxies []EnvString `yaml:"trusted_proxies"`
	AdminOrigin    EnvString   `yaml:"admin_origin"`
	Sites          []siteFile  `yaml:"sites"`
}

// siteFile is a site as written in YAML; Enabled is a pointer to tell "unset" (true) from false.
type siteFile struct {
	Slug           string   `yaml:"slug"`
	ID             string   `yaml:"id"`
	Name           string   `yaml:"name"`
	AllowedHosts   []string `yaml:"allowed_hosts"`
	Exclusions     []string `yaml:"exclusions"`
	Enabled        *bool    `yaml:"enabled"`
	RequireReferer bool     `yaml:"require_referer"`
	CountBots      bool     `yaml:"count_bots"`
	RespectDNT     bool     `yaml:"respect_dnt"`
}

// Site is one tracked website, see DESIGN.md "Sites in the config file".
type Site struct {
	// ID is the random opaque identifier used in the public pixel URL.
	ID string
	// Slug is the readable name used as the Prometheus site label.
	Slug string
	// Name is shown in pixel_site_info; it defaults to the slug.
	Name string
	// AllowedHosts are the Referer hosts that count; empty means any.
	AllowedHosts []string
	// Exclusions are CIDRs, IP addresses or hostnames whose page views are ignored.
	Exclusions     []string
	Enabled        bool
	RequireReferer bool
	CountBots      bool
	RespectDNT     bool
}

type Config struct {
	PublicListen  string
	AdminListen   string
	Database      string
	GeoIPDatabase string
	// TrustedProxies are the peers whose X-Forwarded-For header is believed.
	TrustedProxies []netip.Prefix
	// AdminOrigin is the origin POSTs to the admin UI must come from, e.g. https://host.
	AdminOrigin string
	// Sites may be empty; the tracker then counts nothing.
	Sites []Site
}

// Load reads and validates the config file at path.
func Load(path string) (*Config, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading config: %w", err)
	}
	return Parse(content)
}

// Parse validates config file content; errors name the offending field.
func Parse(content []byte) (*Config, error) {
	var f file
	if err := yaml.UnmarshalStrict(content, &f); err != nil {
		return nil, fmt.Errorf("unmarshaling config failed: %w", err)
	}

	c := &Config{
		PublicListen:  string(f.PublicListen),
		AdminListen:   string(f.AdminListen),
		Database:      string(f.Database),
		GeoIPDatabase: string(f.GeoIPDatabase),
		AdminOrigin:   string(f.AdminOrigin),
	}
	if c.PublicListen == "" {
		c.PublicListen = defaultPublicListen
	}
	if c.AdminListen == "" {
		c.AdminListen = defaultAdminListen
	}

	var errs []error
	if c.Database == "" {
		errs = append(errs, errors.New("database: required"))
	}
	if c.AdminOrigin == "" {
		errs = append(errs, errors.New("admin_origin: required"))
	} else if u, err := url.Parse(c.AdminOrigin); err != nil || u.Scheme == "" || u.Host == "" || u.Path != "" {
		errs = append(errs, fmt.Errorf("admin_origin: %q must look like https://host[:port]", c.AdminOrigin))
	}
	for _, entry := range f.TrustedProxies {
		prefix, err := netip.ParsePrefix(string(entry))
		if err != nil {
			errs = append(errs, fmt.Errorf("trusted_proxies: %q is not a CIDR", entry))
			continue
		}
		c.TrustedProxies = append(c.TrustedProxies, prefix)
	}

	sites, siteErrs := validateSites(f.Sites)
	c.Sites = sites
	errs = append(errs, siteErrs...)

	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return c, nil
}

// validateSites turns the YAML sites into Sites, reporting every problem with the site and field.
func validateSites(files []siteFile) ([]Site, []error) {
	var errs []error
	sites := make([]Site, 0, len(files))
	slugs := map[string]bool{}
	ids := map[string]bool{}

	for i, f := range files {
		// The slug names the site in errors; fall back to the position when it is empty.
		label := fmt.Sprintf("sites[%d]", i)
		if f.Slug != "" {
			label = fmt.Sprintf("site %q", f.Slug)
		}
		fail := func(format string, args ...any) {
			errs = append(errs, fmt.Errorf("%s: %s", label, fmt.Sprintf(format, args...)))
		}

		switch {
		case !slugPattern.MatchString(f.Slug):
			fail("slug %q must match %s", f.Slug, slugPattern)
		case slugs[f.Slug]:
			fail("slug is used by another site")
		}
		slugs[f.Slug] = true

		switch {
		case !idPattern.MatchString(f.ID):
			fail("id %q must be 12 lower-case base32 characters (a-z, 2-7), make one with gen-id", f.ID)
		case ids[f.ID]:
			fail("id is used by another site")
		}
		ids[f.ID] = true

		for _, host := range f.AllowedHosts {
			if err := ValidateHostname(host); err != nil {
				fail("allowed_hosts: %v", err)
			}
		}
		for _, entry := range f.Exclusions {
			if err := ValidateExclusion(entry); err != nil {
				fail("exclusions: %v", err)
			}
		}

		site := Site{
			ID:             f.ID,
			Slug:           f.Slug,
			Name:           f.Name,
			AllowedHosts:   f.AllowedHosts,
			Exclusions:     f.Exclusions,
			Enabled:        f.Enabled == nil || *f.Enabled,
			RequireReferer: f.RequireReferer,
			CountBots:      f.CountBots,
			RespectDNT:     f.RespectDNT,
		}
		if strings.TrimSpace(site.Name) == "" {
			site.Name = site.Slug
		}
		sites = append(sites, site)
	}
	return sites, errs
}
