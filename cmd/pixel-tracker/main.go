package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/alecthomas/kong"
	"github.com/rs/zerolog/log"

	gocli "github.com/gentoomaniac/pixel-tracker/pkg/cli"
	"github.com/gentoomaniac/pixel-tracker/pkg/config"
	"github.com/gentoomaniac/pixel-tracker/pkg/geo"
	"github.com/gentoomaniac/pixel-tracker/pkg/logging"
	"github.com/gentoomaniac/pixel-tracker/pkg/pixel"
	"github.com/gentoomaniac/pixel-tracker/pkg/sites"
	"github.com/gentoomaniac/pixel-tracker/pkg/store"
)

var (
	version = "unknown"
	commit  = "unknown"
	binName = "unknown"
	builtBy = "unknown"
	date    = "unknown"
)

const shutdownTimeout = 10 * time.Second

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

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	registry := sites.New(db, net.DefaultResolver)
	if err := registry.Reload(ctx); err != nil {
		return err
	}
	registryStopped := make(chan struct{})
	go func() {
		registry.Run(ctx)
		close(registryStopped)
	}()
	// Deferred after db.Close, so it runs first: the refresher must stop before the store closes.
	defer func() {
		stop()
		<-registryStopped
	}()

	countries := geo.Open(cfg.GeoIPDatabase)
	defer countries.Close()
	countriesStopped := make(chan struct{})
	go func() {
		countries.Run(ctx)
		close(countriesStopped)
	}()
	// Deferred after Close, so it runs first: the refresher must stop before the database closes.
	defer func() {
		stop()
		<-countriesStopped
	}()

	// TODO(metrics task): replace the placeholder recorder.
	public := pixel.NewServer(cfg.PublicListen, &pixel.Handler{
		Sites:          registry,
		TrustedProxies: cfg.TrustedProxies,
		Country:        countries.Country,
		Recorder:       discardRecorder{},
	})

	serveErr := make(chan error, 1)
	go func() { serveErr <- public.ListenAndServe() }()
	log.Info().
		Str("public_listen", cfg.PublicListen).
		Str("database", cfg.Database).
		Msg("pixel-tracker started")

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := public.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// discardRecorder is a placeholder until the metrics exist.
type discardRecorder struct{}

func (discardRecorder) Hit(string, string)     {}
func (discardRecorder) Ignored(string, string) {}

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
