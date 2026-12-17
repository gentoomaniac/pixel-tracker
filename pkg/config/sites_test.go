package config

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseSites(t *testing.T) {
	c, err := Parse([]byte(`
sites:
  - slug: blog
    id: 7k2m5q4x6c3w
    name: My Blog
    allowed_hosts: [blog.example.org]
    exclusions: [vpn.example.org, 10.1.1.0/24]
    require_referer: true
    count_bots: true
    respect_dnt: true
  - slug: shop
    id: aaaaaaaaaaaa
    enabled: false
`))
	if err != nil {
		t.Fatal(err)
	}
	want := []Site{
		{
			ID: "7k2m5q4x6c3w", Slug: "blog", Name: "My Blog", AllowedHosts: []string{"blog.example.org"},
			Exclusions: []string{"vpn.example.org", "10.1.1.0/24"}, Enabled: true,
			RequireReferer: true, CountBots: true, RespectDNT: true,
		},
		{ID: "aaaaaaaaaaaa", Slug: "shop", Name: "shop", Enabled: false},
	}
	if !reflect.DeepEqual(c.Sites, want) {
		t.Errorf("sites = %+v, want %+v", c.Sites, want)
	}
}

func TestParseSiteErrors(t *testing.T) {
	const prefix = "sites:\n  - {slug: good, id: aaaaaaaaaaaa}\n"
	tests := map[string]struct {
		site string
		want []string
	}{
		"bad slug":         {"  - {slug: Blog, id: bbbbbbbbbbbb}\n", []string{"slug", "Blog"}},
		"empty slug":       {"  - {id: bbbbbbbbbbbb}\n", []string{"sites[1]", "slug"}},
		"reserved slug":    {"  - {slug: unknown, id: bbbbbbbbbbbb}\n", []string{`site "unknown"`, "reserved"}},
		"duplicate slug":   {"  - {slug: good, id: bbbbbbbbbbbb}\n", []string{`site "good"`, "slug"}},
		"short id":         {"  - {slug: other, id: abc}\n", []string{`site "other"`, "id"}},
		"id with 1, 8, 9":  {"  - {slug: other, id: aaaaaaaa1890}\n", []string{`site "other"`, "id"}},
		"upper-case id":    {"  - {slug: other, id: AAAAAAAAAAAA}\n", []string{`site "other"`, "id"}},
		"duplicate id":     {"  - {slug: other, id: aaaaaaaaaaaa}\n", []string{`site "other"`, "id"}},
		"bad allowed host": {"  - {slug: other, id: bbbbbbbbbbbb, allowed_hosts: ['https://x.org']}\n", []string{`site "other"`, "allowed_hosts"}},
		"bad exclusion":    {"  - {slug: other, id: bbbbbbbbbbbb, exclusions: ['10.0.0.0/33']}\n", []string{`site "other"`, "exclusions"}},
		"unknown field":    {"  - {slug: other, id: bbbbbbbbbbbb, alowed_hosts: []}\n", []string{"alowed_hosts"}},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(prefix + tc.site))
			if err == nil {
				t.Fatal("want error")
			}
			for _, part := range tc.want {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error %q does not contain %q", err, part)
				}
			}
		})
	}
}
