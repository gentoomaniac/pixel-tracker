package geo

import (
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

const testDatabase = "testdata/GeoIP2-Country-Test.mmdb"

// copyDatabase puts the test database into a temp dir, so tests can touch and replace it.
func copyDatabase(t *testing.T) string {
	t.Helper()
	content, err := os.ReadFile(testDatabase)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "country.mmdb")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func openTestDatabase(t *testing.T, path string) *Database {
	t.Helper()
	db := Open(path)
	t.Cleanup(func() { db.Close() })
	return db
}

func TestCountry(t *testing.T) {
	db := openTestDatabase(t, testDatabase)

	// The addresses come from source-data/GeoIP2-Country-Test.json in MaxMind-DB.
	tests := map[string]string{
		"2.125.160.216":        "GB",
		"74.209.24.1":          "US",
		"2001:218::1":          "JP",
		"::ffff:2.125.160.216": "GB",
		"8.8.8.8":              Unknown,
		"10.1.2.3":             Private,
		"172.16.0.1":           Private,
		"192.168.1.1":          Private,
		"127.0.0.1":            Private,
		"::1":                  Private,
		"::ffff:10.1.2.3":      Private,
		"169.254.1.1":          Private,
		"fe80::1":              Private,
		"fd00::1":              Private,
		"0.0.0.0":              Private,
		"::":                   Private,
		"224.0.0.1":            Private,
	}
	for input, want := range tests {
		if got := db.Country(netip.MustParseAddr(input)); got != want {
			t.Errorf("Country(%s) = %q, want %q", input, got, want)
		}
	}
}

func TestCountryWithoutDatabase(t *testing.T) {
	db := openTestDatabase(t, filepath.Join(t.TempDir(), "missing.mmdb"))

	if got := db.Country(netip.MustParseAddr("2.125.160.216")); got != Unknown {
		t.Errorf("Country = %q, want %q", got, Unknown)
	}
	if got := db.Country(netip.MustParseAddr("10.0.0.1")); got != Private {
		t.Errorf("Country(private) = %q, want %q", got, Private)
	}
	if got := db.BuildEpoch(); got != 0 {
		t.Errorf("BuildEpoch = %d, want 0", got)
	}
}

func TestBuildEpoch(t *testing.T) {
	db := openTestDatabase(t, testDatabase)

	if db.BuildEpoch() <= 0 {
		t.Errorf("BuildEpoch = %d, want a Unix time", db.BuildEpoch())
	}
}

func TestReloadPicksUpFileThatAppears(t *testing.T) {
	path := filepath.Join(t.TempDir(), "country.mmdb")
	db := openTestDatabase(t, path)
	addr := netip.MustParseAddr("2001:218::1")
	if got := db.Country(addr); got != Unknown {
		t.Fatalf("Country before the file exists = %q", got)
	}

	content, err := os.ReadFile(testDatabase)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := db.Reload(); err != nil {
		t.Fatal(err)
	}
	if got := db.Country(addr); got != "JP" {
		t.Errorf("Country after the file appeared = %q, want JP", got)
	}
}

func TestReloadOnMtimeChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "country.mmdb")
	good := copyDatabase(t)
	goodContent, err := os.ReadFile(good)
	if err != nil {
		t.Fatal(err)
	}
	// Replaced by rename like the deployment does: overwriting a mapped file in place breaks it.
	write := func(content []byte, mtime time.Time) {
		t.Helper()
		next := path + ".next"
		if err := os.WriteFile(next, content, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(next, mtime, mtime); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(next, path); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now().Add(-time.Hour)
	addr := netip.MustParseAddr("2001:218::1")

	write(goodContent, start)
	db := openTestDatabase(t, path)

	// Same mtime: the file isn't even opened, so garbage behind it goes unnoticed.
	write([]byte("not a database"), start)
	if err := db.Reload(); err != nil {
		t.Errorf("Reload with unchanged mtime: %v", err)
	}
	if got := db.Country(addr); got != "JP" {
		t.Errorf("Country = %q, want JP", got)
	}

	// New mtime with a broken file: the error is reported and the old database keeps serving.
	write([]byte("not a database"), start.Add(time.Minute))
	if err := db.Reload(); err == nil {
		t.Error("Reload of a broken file returned no error")
	}
	if got := db.Country(addr); got != "JP" {
		t.Errorf("Country after failed reload = %q, want JP", got)
	}

	// New mtime with a good file: loads again.
	write(goodContent, start.Add(2*time.Minute))
	if err := db.Reload(); err != nil {
		t.Errorf("Reload of a good file: %v", err)
	}
	if got := db.Country(addr); got != "JP" {
		t.Errorf("Country after reload = %q, want JP", got)
	}
}

func TestConcurrentLookupsDuringReload(t *testing.T) {
	path := copyDatabase(t)
	db := openTestDatabase(t, path)
	addr := netip.MustParseAddr("2001:218::1")

	var lookups sync.WaitGroup
	stop := make(chan struct{})
	for range 8 {
		lookups.Add(1)
		go func() {
			defer lookups.Done()
			for {
				select {
				case <-stop:
					return
				default:
					if got := db.Country(addr); got != "JP" {
						t.Errorf("Country = %q, want JP", got)
						return
					}
					db.BuildEpoch()
				}
			}
		}()
	}

	mtime := time.Now()
	for range 50 {
		mtime = mtime.Add(time.Second)
		if err := os.Chtimes(path, mtime, mtime); err != nil {
			t.Fatal(err)
		}
		if err := db.Reload(); err != nil {
			t.Error(err)
		}
	}
	close(stop)
	lookups.Wait()
}

func TestCountriesAreUniqueCodes(t *testing.T) {
	seen := map[string]bool{}
	for _, code := range Countries {
		valid := code == Unknown || code == Private ||
			(len(code) == 2 && code[0] >= 'A' && code[0] <= 'Z' && code[1] >= 'A' && code[1] <= 'Z')
		if !valid || seen[code] {
			t.Errorf("bad or duplicate code %q", code)
		}
		seen[code] = true
	}
	if len(Countries) != 252 {
		t.Errorf("len = %d, want 249 ISO codes, XK, unknown and private", len(Countries))
	}
}
