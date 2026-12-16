// Package store keeps the sites and settings in SQLite (DESIGN.md "Storage").
package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base32"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/gentoomaniac/pixel-tracker/pkg/config"
)

var (
	ErrNotFound  = errors.New("not found")
	ErrSlugTaken = errors.New("slug already in use")

	slugPattern = regexp.MustCompile(`^[a-z0-9-]+$`)
)

// migrations run in order; the number applied is kept in PRAGMA user_version.
// Only ever append to this list.
var migrations = []string{
	`CREATE TABLE sites (
		id              TEXT PRIMARY KEY,
		slug            TEXT NOT NULL UNIQUE,
		name            TEXT NOT NULL,
		allowed_hosts   TEXT NOT NULL,
		exclusions      TEXT NOT NULL,
		enabled         INTEGER NOT NULL,
		require_referer INTEGER NOT NULL,
		count_bots      INTEGER NOT NULL,
		respect_dnt     INTEGER NOT NULL,
		created_at      INTEGER NOT NULL
	)`,
	`CREATE TABLE settings (
		key   TEXT PRIMARY KEY,
		value TEXT NOT NULL
	)`,
}

const siteColumns = `id, slug, name, allowed_hosts, exclusions, enabled, require_referer, count_bots, respect_dnt, created_at`

// Site is one tracked website. ID and Slug are immutable once created.
type Site struct {
	// ID is the random opaque identifier used in the public pixel URL.
	ID   string
	Slug string
	Name string
	// AllowedHosts are the Referer hosts that count; empty means any.
	AllowedHosts []string
	// Exclusions are CIDRs, IP addresses or hostnames whose page views are ignored.
	Exclusions     []string
	Enabled        bool
	RequireReferer bool
	CountBots      bool
	RespectDNT     bool
	CreatedAt      time.Time
}

type Store struct {
	db *sql.DB
}

// Open opens the database file and applies pending migrations.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("opening database: %w", err)
	}
	// Only the admin UI writes, so one connection keeps SQLite free of lock errors.
	db.SetMaxOpenConns(1)

	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) migrate() error {
	var applied int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&applied); err != nil {
		return fmt.Errorf("reading schema version: %w", err)
	}

	for i := applied; i < len(migrations); i++ {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		// PRAGMA takes no bound parameters; i is ours, not input.
		_, err = tx.Exec(migrations[i])
		if err == nil {
			_, err = tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", i+1))
		}
		if err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
	}
	return nil
}

// ListSites returns all sites ordered by slug.
func (s *Store) ListSites(ctx context.Context) ([]Site, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+siteColumns+" FROM sites ORDER BY slug")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var sites []Site
	for rows.Next() {
		site, err := scanSite(rows)
		if err != nil {
			return nil, err
		}
		sites = append(sites, site)
	}
	return sites, rows.Err()
}

// GetSite returns ErrNotFound if there is no site with this ID.
func (s *Store) GetSite(ctx context.Context, id string) (Site, error) {
	site, err := scanSite(s.db.QueryRowContext(ctx, "SELECT "+siteColumns+" FROM sites WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return Site{}, ErrNotFound
	}
	return site, err
}

// CreateSite stores a new site with a generated ID and creation time; the
// ID and CreatedAt of the argument are ignored. It returns the stored site.
func (s *Store) CreateSite(ctx context.Context, site Site) (Site, error) {
	if !slugPattern.MatchString(site.Slug) {
		return Site{}, fmt.Errorf("slug %q must match %s", site.Slug, slugPattern)
	}
	if err := validateEditable(site); err != nil {
		return Site{}, err
	}

	id, err := newID()
	if err != nil {
		return Site{}, err
	}
	site.ID = id
	site.CreatedAt = time.Now().UTC().Truncate(time.Second)

	_, err = s.db.ExecContext(ctx,
		"INSERT INTO sites ("+siteColumns+") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		site.ID, site.Slug, site.Name, joinLines(site.AllowedHosts), joinLines(site.Exclusions),
		site.Enabled, site.RequireReferer, site.CountBots, site.RespectDNT, site.CreatedAt.Unix())
	if isUniqueViolation(err) {
		return Site{}, ErrSlugTaken
	}
	if err != nil {
		return Site{}, err
	}
	return site, nil
}

// UpdateSite changes everything except ID, Slug and CreatedAt.
// It returns ErrNotFound if there is no site with this ID.
func (s *Store) UpdateSite(ctx context.Context, site Site) error {
	if err := validateEditable(site); err != nil {
		return err
	}

	result, err := s.db.ExecContext(ctx,
		`UPDATE sites SET name = ?, allowed_hosts = ?, exclusions = ?, enabled = ?,
			require_referer = ?, count_bots = ?, respect_dnt = ? WHERE id = ?`,
		site.Name, joinLines(site.AllowedHosts), joinLines(site.Exclusions), site.Enabled,
		site.RequireReferer, site.CountBots, site.RespectDNT, site.ID)
	return requireRowAffected(result, err)
}

// DeleteSite returns ErrNotFound if there is no site with this ID.
func (s *Store) DeleteSite(ctx context.Context, id string) error {
	result, err := s.db.ExecContext(ctx, "DELETE FROM sites WHERE id = ?", id)
	return requireRowAffected(result, err)
}

// GetSetting returns ErrNotFound if the key is not set.
func (s *Store) GetSetting(ctx context.Context, key string) (string, error) {
	var value string
	err := s.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = ?", key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return value, err
}

func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx,
		"INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value",
		key, value)
	return err
}

// DeleteSetting is a no-op if the key is not set.
func (s *Store) DeleteSetting(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM settings WHERE key = ?", key)
	return err
}

func validateEditable(site Site) error {
	if strings.TrimSpace(site.Name) == "" {
		return errors.New("name must not be empty")
	}
	for _, host := range site.AllowedHosts {
		if err := config.ValidateHostname(host); err != nil {
			return fmt.Errorf("allowed host: %w", err)
		}
	}
	for _, entry := range site.Exclusions {
		if err := config.ValidateExclusion(entry); err != nil {
			return fmt.Errorf("exclusion: %w", err)
		}
	}
	return nil
}

// scanner is the part of sql.Row and sql.Rows that scanSite needs.
type scanner interface {
	Scan(dest ...any) error
}

func scanSite(row scanner) (Site, error) {
	var site Site
	var allowedHosts, exclusions string
	var createdAt int64
	err := row.Scan(&site.ID, &site.Slug, &site.Name, &allowedHosts, &exclusions,
		&site.Enabled, &site.RequireReferer, &site.CountBots, &site.RespectDNT, &createdAt)
	if err != nil {
		return Site{}, err
	}
	site.AllowedHosts = splitLines(allowedHosts)
	site.Exclusions = splitLines(exclusions)
	site.CreatedAt = time.Unix(createdAt, 0).UTC()
	return site, nil
}

func joinLines(lines []string) string {
	return strings.Join(lines, "\n")
}

func splitLines(text string) []string {
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

// idEncoding is lower-case base32 without padding.
var idEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

const (
	idLength     = 12
	idRandomSize = 8 // bytes; 64 bits give 13 base32 characters, of which idLength are used
)

func newID() (string, error) {
	random := make([]byte, idRandomSize)
	if _, err := rand.Read(random); err != nil {
		return "", fmt.Errorf("generating site ID: %w", err)
	}
	return strings.ToLower(idEncoding.EncodeToString(random))[:idLength], nil
}

func isUniqueViolation(err error) bool {
	var sqliteErr *sqlite.Error
	return errors.As(err, &sqliteErr) && sqliteErr.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE
}

func requireRowAffected(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
