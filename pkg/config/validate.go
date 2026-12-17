package config

import (
	"fmt"
	"net/netip"
	"regexp"
)

var (
	slugPattern = regexp.MustCompile(`^[a-z0-9-]+$`)
	idPattern   = regexp.MustCompile(`^[a-z2-7]{12}$`)
	// numericLastLabel catches mistyped IPs such as 300.1.1.1, which look like names.
	numericLastLabel = regexp.MustCompile(`(^|\.)[0-9]+$`)
	hostnamePattern  = regexp.MustCompile(`^([a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)*[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)
)

const maxHostnameLength = 253

// UnknownSiteSlug is the site label of requests for IDs that don't exist, so no configured site
// may use it.
const UnknownSiteSlug = "unknown"

// ValidateHostname accepts a DNS name; it does not resolve it.
func ValidateHostname(host string) error {
	if len(host) > maxHostnameLength || !hostnamePattern.MatchString(host) || numericLastLabel.MatchString(host) {
		return fmt.Errorf("%q is not a hostname", host)
	}
	return nil
}

// ValidateExclusion accepts a CIDR, a bare IP address or a hostname.
func ValidateExclusion(entry string) error {
	if _, err := netip.ParsePrefix(entry); err == nil {
		return nil
	}
	if _, err := netip.ParseAddr(entry); err == nil {
		return nil
	}
	if err := ValidateHostname(entry); err != nil {
		return fmt.Errorf("%q is not a CIDR, an IP address or a hostname", entry)
	}
	return nil
}
