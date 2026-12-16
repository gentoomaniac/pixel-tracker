package store

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"regexp"
	"testing"
)

var ctx = context.Background()

func openTemp(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, path
}

func newSite(slug string) Site {
	return Site{Slug: slug, Name: "Site " + slug, Enabled: true}
}

func TestMigrationsAreIdempotent(t *testing.T) {
	s, path := openTemp(t)
	created, err := s.CreateSite(ctx, newSite("blog"))
	if err != nil {
		t.Fatal(err)
	}
	s.Close()

	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()

	var version int
	if err := reopened.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != len(migrations) {
		t.Errorf("user_version = %d, want %d", version, len(migrations))
	}
	got, err := reopened.GetSite(ctx, created.ID)
	if err != nil || got.Slug != "blog" {
		t.Errorf("site after reopen = %+v, %v", got, err)
	}
}

func TestCreateAndGetSite(t *testing.T) {
	s, _ := openTemp(t)
	in := Site{
		Slug: "blog", Name: "My blog",
		AllowedHosts:   []string{"example.org", "www.example.org"},
		Exclusions:     []string{"10.1.1.0/24", "192.0.2.7", "vpn.example.org"},
		Enabled:        true,
		RequireReferer: true, CountBots: true, RespectDNT: true,
	}
	created, err := s.CreateSite(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[a-z2-7]{12}$`).MatchString(created.ID) {
		t.Errorf("ID = %q, want 12 lower-case base32 characters", created.ID)
	}
	if created.CreatedAt.IsZero() {
		t.Error("CreatedAt not set")
	}

	got, err := s.GetSite(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, created) {
		t.Errorf("got %+v, want %+v", got, created)
	}
}

func TestGetSiteNotFound(t *testing.T) {
	s, _ := openTemp(t)
	if _, err := s.GetSite(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestCreateSiteRejectsDuplicateSlug(t *testing.T) {
	s, _ := openTemp(t)
	if _, err := s.CreateSite(ctx, newSite("blog")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateSite(ctx, newSite("blog")); !errors.Is(err, ErrSlugTaken) {
		t.Errorf("err = %v, want ErrSlugTaken", err)
	}
}

func TestCreateSiteValidation(t *testing.T) {
	s, _ := openTemp(t)
	tests := map[string]Site{
		"empty slug":      {Slug: "", Name: "x"},
		"upper-case slug": {Slug: "Blog", Name: "x"},
		"slug with space": {Slug: "my blog", Name: "x"},
		"empty name":      {Slug: "blog", Name: " "},
		"bad host":        {Slug: "blog", Name: "x", AllowedHosts: []string{"not a host"}},
		"bad exclusion":   {Slug: "blog", Name: "x", Exclusions: []string{"10.0.0.0/99"}},
	}
	for name, site := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := s.CreateSite(ctx, site); err == nil {
				t.Error("want error")
			}
		})
	}
	if sites, _ := s.ListSites(ctx); len(sites) != 0 {
		t.Errorf("invalid sites were stored: %+v", sites)
	}
}

func TestListSitesOrderedBySlug(t *testing.T) {
	s, _ := openTemp(t)
	for _, slug := range []string{"b", "c", "a"} {
		if _, err := s.CreateSite(ctx, newSite(slug)); err != nil {
			t.Fatal(err)
		}
	}
	sites, err := s.ListSites(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var slugs []string
	for _, site := range sites {
		slugs = append(slugs, site.Slug)
	}
	if !reflect.DeepEqual(slugs, []string{"a", "b", "c"}) {
		t.Errorf("slugs = %v", slugs)
	}
}

func TestUpdateSiteKeepsImmutableFields(t *testing.T) {
	s, _ := openTemp(t)
	created, err := s.CreateSite(ctx, newSite("blog"))
	if err != nil {
		t.Fatal(err)
	}

	change := created
	change.Slug = "other"
	change.Name = "Renamed"
	change.Enabled = false
	change.Exclusions = []string{"vpn.example.org"}
	if err := s.UpdateSite(ctx, change); err != nil {
		t.Fatal(err)
	}

	got, err := s.GetSite(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := change
	want.Slug = "blog"
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestUpdateSiteErrors(t *testing.T) {
	s, _ := openTemp(t)
	if err := s.UpdateSite(ctx, Site{ID: "nope", Name: "x"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown ID: err = %v, want ErrNotFound", err)
	}
	created, _ := s.CreateSite(ctx, newSite("blog"))
	created.Name = ""
	if err := s.UpdateSite(ctx, created); err == nil {
		t.Error("empty name: want error")
	}
}

func TestDeleteSite(t *testing.T) {
	s, _ := openTemp(t)
	created, _ := s.CreateSite(ctx, newSite("blog"))
	if err := s.DeleteSite(ctx, created.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetSite(ctx, created.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("after delete: err = %v, want ErrNotFound", err)
	}
	if err := s.DeleteSite(ctx, created.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete: err = %v, want ErrNotFound", err)
	}
}

func TestSettings(t *testing.T) {
	s, _ := openTemp(t)
	if _, err := s.GetSetting(ctx, "k"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unset: err = %v, want ErrNotFound", err)
	}
	for _, value := range []string{"one", "two"} {
		if err := s.SetSetting(ctx, "k", value); err != nil {
			t.Fatal(err)
		}
		if got, err := s.GetSetting(ctx, "k"); err != nil || got != value {
			t.Errorf("got %q, %v, want %q", got, err, value)
		}
	}
	if err := s.DeleteSetting(ctx, "k"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetSetting(ctx, "k"); !errors.Is(err, ErrNotFound) {
		t.Errorf("after delete: err = %v, want ErrNotFound", err)
	}
	if err := s.DeleteSetting(ctx, "k"); err != nil {
		t.Errorf("deleting an unset key: %v", err)
	}
}

func TestValidateExclusion(t *testing.T) {
	valid := []string{"10.1.1.0/24", "192.0.2.7", "2001:db8::/32", "::1", "vpn.example.org", "localhost"}
	invalid := []string{"", "10.0.0.0/33", "300.1.1.1", "-bad.example.org", "a b", "example..org", "https://example.org"}
	for _, entry := range valid {
		if err := ValidateExclusion(entry); err != nil {
			t.Errorf("%q: %v", entry, err)
		}
	}
	for _, entry := range invalid {
		if err := ValidateExclusion(entry); err == nil {
			t.Errorf("%q: want error", entry)
		}
	}
}
