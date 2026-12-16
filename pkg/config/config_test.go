package config

import (
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	t.Setenv("PIXEL_TEST_ORIGIN", "https://admin.example.org")

	c, err := Parse([]byte(`
database: /data/p.db
geoip_database: /data/geo.mmdb
trusted_proxies: ["172.16.0.0/12", "::1/128"]
admin_origin: ${env:PIXEL_TEST_ORIGIN}
`))
	if err != nil {
		t.Fatal(err)
	}
	if c.PublicListen != ":8080" || c.AdminListen != ":8081" {
		t.Errorf("listen defaults = %q, %q", c.PublicListen, c.AdminListen)
	}
	if c.AdminOrigin != "https://admin.example.org" {
		t.Errorf("admin_origin = %q", c.AdminOrigin)
	}
	want := []netip.Prefix{netip.MustParsePrefix("172.16.0.0/12"), netip.MustParsePrefix("::1/128")}
	if !slices.Equal(c.TrustedProxies, want) {
		t.Errorf("trusted_proxies = %v, want %v", c.TrustedProxies, want)
	}
}

func TestParseEnvDefault(t *testing.T) {
	c, err := Parse([]byte("database: ${env:PIXEL_TEST_UNSET:-/data/p.db}\nadmin_origin: http://a:1\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Database != "/data/p.db" {
		t.Errorf("database = %q", c.Database)
	}
}

func TestParseEnvInsideString(t *testing.T) {
	t.Setenv("PIXEL_TEST_HOST", "admin.example.org")

	c, err := Parse([]byte("database: /d.db\nadmin_origin: https://${env:PIXEL_TEST_HOST}:${env:PIXEL_TEST_UNSET:-8081}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.AdminOrigin != "https://admin.example.org:8081" {
		t.Errorf("admin_origin = %q", c.AdminOrigin)
	}
}

func TestParseTwoEnvReferences(t *testing.T) {
	const config = "database: /d.db\nadmin_origin: https://${env:PIXEL_TEST_A:-a}.${env:PIXEL_TEST_B:-b}\n"

	c, err := Parse([]byte(config))
	if err != nil {
		t.Fatal(err)
	}
	if c.AdminOrigin != "https://a.b" {
		t.Errorf("defaults: admin_origin = %q", c.AdminOrigin)
	}

	t.Setenv("PIXEL_TEST_A", "x")
	t.Setenv("PIXEL_TEST_B", "y")
	c, err = Parse([]byte(config))
	if err != nil {
		t.Fatal(err)
	}
	if c.AdminOrigin != "https://x.y" {
		t.Errorf("set: admin_origin = %q", c.AdminOrigin)
	}
}

func TestParseErrors(t *testing.T) {
	const valid = "database: /d.db\nadmin_origin: https://a.example\n"
	tests := map[string]struct {
		content string
		field   string
	}{
		"missing database":      {"admin_origin: https://a.example\n", "database"},
		"missing admin_origin":  {"database: /d.db\n", "admin_origin"},
		"origin without scheme": {"database: /d.db\nadmin_origin: a.example\n", "admin_origin"},
		"origin with path":      {"database: /d.db\nadmin_origin: https://a.example/x\n", "admin_origin"},
		"bad CIDR":              {valid + "trusted_proxies: [10.0.0.0/33]\n", "trusted_proxies"},
		"bare IP":               {valid + "trusted_proxies: [10.0.0.1]\n", "trusted_proxies"},
		"unknown field":         {valid + "databse: x\n", "databse"},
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
	_, err := Parse([]byte("trusted_proxies: [nope]\n"))
	if err == nil {
		t.Fatal("want error")
	}
	for _, field := range []string{"database", "admin_origin", "trusted_proxies"} {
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
