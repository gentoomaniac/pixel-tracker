package main

import (
	"github.com/alecthomas/kong"
	"github.com/rs/zerolog/log"

	gocli "github.com/gentoomaniac/pixel-tracker/pkg/cli"
	"github.com/gentoomaniac/pixel-tracker/pkg/config"
	"github.com/gentoomaniac/pixel-tracker/pkg/logging"
	"github.com/gentoomaniac/pixel-tracker/pkg/store"
)

var (
	version = "unknown"
	commit  = "unknown"
	binName = "unknown"
	builtBy = "unknown"
	date    = "unknown"
)

var cli struct {
	logging.LoggingConfig

	Version gocli.VersionFlag `short:"V" help:"Display version."`

	Serve serveCmd `cmd:"" default:"withargs" help:"Run the pixel tracker."`
}

type serveCmd struct {
	Config string `help:"config file path" required:""`
}

func (c *serveCmd) Run() error {
	cfg, err := config.Load(c.Config)
	if err != nil {
		return err
	}
	db, err := store.Open(cfg.Database)
	if err != nil {
		return err
	}
	defer db.Close()

	// Listeners are built from TASKS.md.
	log.Info().
		Str("public_listen", cfg.PublicListen).
		Str("admin_listen", cfg.AdminListen).
		Str("database", cfg.Database).
		Msg("pixel-tracker started")
	return nil
}

func main() {
	ctx := kong.Parse(&cli, kong.UsageOnError(), kong.Vars{
		"version": version,
		"commit":  commit,
		"binName": binName,
		"builtBy": builtBy,
		"date":    date,
	})
	logging.Setup(&cli.LoggingConfig)

	ctx.FatalIfErrorf(ctx.Run())
}
