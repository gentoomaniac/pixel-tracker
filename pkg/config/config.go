// Package config loads the YAML config file described in DESIGN.md "Configuration".
package config

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"regexp"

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

	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return c, nil
}
