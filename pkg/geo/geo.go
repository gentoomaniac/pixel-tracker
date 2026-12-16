// Package geo maps client addresses to ISO 3166 country codes with an mmdb file
// (DESIGN.md "Geo database"). The file is reloaded when its mtime changes.
package geo

import (
	"context"
	"net/netip"
	"os"
	"sync"
	"time"

	"github.com/oschwald/maxminddb-golang/v2"
	"github.com/rs/zerolog/log"
)

const (
	// ReloadInterval is how often the file's mtime is checked.
	ReloadInterval = 5 * time.Minute

	// Unknown is returned when the database has no country for an address.
	Unknown = "unknown"
	// Private is returned for addresses that are not on the public internet.
	Private = "private"
)

// Database is a country database that can be replaced while lookups are running.
type Database struct {
	path string

	// mu is held for reading during a lookup, so the old reader (which may be memory mapped)
	// is only closed once no lookup uses it.
	mu     sync.RWMutex
	reader *maxminddb.Reader // nil until a file could be loaded
	mtime  time.Time         // of the file the reader was opened from
}

// Open loads the database at path. A missing or broken file is logged, not fatal: every
// lookup returns Unknown until Run finds a usable file, because the deployment downloads the
// file by timer and the tracker must not depend on that having happened already.
func Open(path string) *Database {
	db := &Database{path: path}
	if err := db.Reload(); err != nil {
		log.Error().Err(err).Str("path", path).Msg("loading the geo database failed, counting every hit as unknown")
	}
	return db
}

// Close releases the loaded database. Lookups afterwards return Unknown.
func (db *Database) Close() error {
	db.mu.Lock()
	defer db.mu.Unlock()
	if db.reader == nil {
		return nil
	}
	err := db.reader.Close()
	db.reader = nil
	return err
}

// Country returns the ISO 3166 alpha-2 code of addr, Private for non-public addresses and
// Unknown when the database has no answer. The address is never logged.
func (db *Database) Country(addr netip.Addr) string {
	addr = addr.Unmap()
	if !addr.IsGlobalUnicast() || addr.IsPrivate() {
		return Private
	}

	db.mu.RLock()
	defer db.mu.RUnlock()
	if db.reader == nil {
		return Unknown
	}
	var code string
	if err := db.reader.Lookup(addr).DecodePath(&code, "country", "iso_code"); err != nil || code == "" {
		return Unknown
	}
	return code
}

// BuildEpoch is the build time of the loaded database in Unix seconds, 0 if none is loaded.
func (db *Database) BuildEpoch() int64 {
	db.mu.RLock()
	defer db.mu.RUnlock()
	if db.reader == nil {
		return 0
	}
	return int64(db.reader.Metadata.BuildEpoch)
}

// Reload opens the file again if its mtime differs from the loaded one. On an error the
// previous database stays in use.
func (db *Database) Reload() error {
	info, err := os.Stat(db.path)
	if err != nil {
		return err
	}

	db.mu.RLock()
	unchanged := db.reader != nil && info.ModTime().Equal(db.mtime)
	db.mu.RUnlock()
	if unchanged {
		return nil
	}

	reader, err := maxminddb.Open(db.path)
	if err != nil {
		return err
	}

	db.mu.Lock()
	previous := db.reader
	db.reader = reader
	db.mtime = info.ModTime()
	db.mu.Unlock()

	if previous != nil {
		return previous.Close()
	}
	return nil
}

// Run checks for a changed file every ReloadInterval until ctx is done.
func (db *Database) Run(ctx context.Context) {
	ticker := time.NewTicker(ReloadInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := db.Reload(); err != nil {
				log.Error().Err(err).Str("path", db.path).Msg("reloading the geo database failed, keeping the previous one")
			}
		}
	}
}
