package config

import (
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	t.Setenv("PIXEL_TEST_GEO", "/data/geo.mmdb")

	c, err := Parse([]byte(`
geoip_database: ${env:PIXEL_TEST_GEO}
trusted_proxies: ["172.16.0.0/12", "::1/128"]
`))
	if err != nil {
		t.Fatal(err)
	}
	if c.PublicListen != ":8080" || c.AdminListen != ":8081" {
		t.Errorf("listen defaults = %q, %q", c.PublicListen, c.AdminListen)
	}
	if c.GeoIPDatabase != "/data/geo.mmdb" {
		t.Errorf("geoip_database = %q", c.GeoIPDatabase)
	}
	want := []netip.Prefix{netip.MustParsePrefix("172.16.0.0/12"), netip.MustParsePrefix("::1/128")}
	if !slices.Equal(c.TrustedProxies, want) {
		t.Errorf("trusted_proxies = %v, want %v", c.TrustedProxies, want)
	}
	if len(c.Sites) != 0 {
		t.Errorf("sites = %v, want none", c.Sites)
	}
}

func TestParseEnvDefault(t *testing.T) {
	c, err := Parse([]byte("geoip_database: ${env:PIXEL_TEST_UNSET:-/data/geo.mmdb}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.GeoIPDatabase != "/data/geo.mmdb" {
		t.Errorf("geoip_database = %q", c.GeoIPDatabase)
	}
}

func TestParseEnvInsideString(t *testing.T) {
	t.Setenv("PIXEL_TEST_HOST", "10.0.0.1")

	c, err := Parse([]byte("public_listen: ${env:PIXEL_TEST_HOST}:${env:PIXEL_TEST_UNSET:-8081}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.PublicListen != "10.0.0.1:8081" {
		t.Errorf("public_listen = %q", c.PublicListen)
	}
}

func TestParseTwoEnvReferences(t *testing.T) {
	const config = "public_listen: ${env:PIXEL_TEST_A:-a}.${env:PIXEL_TEST_B:-b}\n"

	c, err := Parse([]byte(config))
	if err != nil {
		t.Fatal(err)
	}
	if c.PublicListen != "a.b" {
		t.Errorf("defaults: public_listen = %q", c.PublicListen)
	}

	t.Setenv("PIXEL_TEST_A", "x")
	t.Setenv("PIXEL_TEST_B", "y")
	c, err = Parse([]byte(config))
	if err != nil {
		t.Fatal(err)
	}
	if c.PublicListen != "x.y" {
		t.Errorf("set: public_listen = %q", c.PublicListen)
	}
}

func TestParseErrors(t *testing.T) {
	tests := map[string]struct {
		content string
		field   string
	}{
		"bad CIDR":      {"trusted_proxies: [10.0.0.0/33]\n", "trusted_proxies"},
		"bare IP":       {"trusted_proxies: [10.0.0.1]\n", "trusted_proxies"},
		"unknown field": {"databse: x\n", "databse"},
		"removed field": {"database: /d.db\n", "database"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(tc.content))
			if err == nil || !strings.Contains(err.Error(), tc.field) {
				t.Errorf("error = %v, want it to name %q", err, tc.field)
			}
		})
	}
}

func TestParseReportsAllErrors(t *testing.T) {
	_, err := Parse([]byte("trusted_proxies: [nope]\nsites: [{slug: Bad, id: x}]\n"))
	if err == nil {
		t.Fatal("want error")
	}
	for _, field := range []string{"trusted_proxies", "slug", "id"} {
		if !strings.Contains(err.Error(), field) {
			t.Errorf("error %q does not name %s", err, field)
		}
	}
}

func TestLoadMissingFile(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "nope.yaml")); err == nil {
		t.Fatal("want error")
	}
}

func TestExampleConfigLoads(t *testing.T) {
	cfg, err := Load("../../config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Sites) == 0 {
		t.Error("example config has no sites")
	}
}
