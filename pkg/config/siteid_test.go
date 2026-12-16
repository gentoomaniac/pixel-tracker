package config

import "testing"

func TestNewSiteID(t *testing.T) {
	seen := map[string]bool{}
	for range 50 {
		id, err := NewSiteID()
		if err != nil {
			t.Fatal(err)
		}
		if !idPattern.MatchString(id) {
			t.Fatalf("id %q is not 12 lower-case base32 characters", id)
		}
		if seen[id] {
			t.Fatalf("id %q generated twice", id)
		}
		seen[id] = true
	}
}
