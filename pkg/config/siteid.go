package config

import (
	"crypto/rand"
	"encoding/base32"
	"fmt"
	"strings"
)

// idEncoding is lower-case base32 without padding.
var idEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

const (
	idLength     = 12
	idRandomSize = 8 // bytes; 64 bits give 13 base32 characters, of which idLength are used
)

// NewSiteID returns a random, opaque site ID for the public pixel URL.
func NewSiteID() (string, error) {
	random := make([]byte, idRandomSize)
	if _, err := rand.Read(random); err != nil {
		return "", fmt.Errorf("generating site ID: %w", err)
	}
	return strings.ToLower(idEncoding.EncodeToString(random))[:idLength], nil
}
