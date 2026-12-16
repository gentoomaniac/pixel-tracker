package config

import "testing"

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
