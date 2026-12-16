package main

import (
	"context"
	"errors"
	"fmt"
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
	"github.com/gentoomaniac/pixel-tracker/pkg/metrics"
	"github.com/gentoomaniac/pixel-tracker/pkg/pixel"
	"github.com/gentoomaniac/pixel-tracker/pkg/sites"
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
	GenID genIDCmd `cmd:"" name:"gen-id" help:"Print a new random site ID for the config file."`
}

type genIDCmd struct{}

func (genIDCmd) Run() error {
	id, err := config.NewSiteID()
	if err != nil {
		return err
	}
	fmt.Println(id)
	return nil
}

type serveCmd struct {
	Config string `help:"config file path" required:""`
}

func (c *serveCmd) Run() error {
	cfg, err := config.Load(c.Config)
	if err != nil {
		return err
	}
	if len(cfg.Sites) == 0 {
		log.Warn().Msg("no sites configured, every pixel request will be ignored")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	countries := geo.Open(cfg.GeoIPDatabase)
	defer countries.Close()
	countriesStopped := make(chan struct{})
	go func() {
		countries.Run(ctx)
		close(countriesStopped)
	}()
	// Deferred after Close, so it runs first: the refresher must stop before the geo database closes.
	defer func() {
		stop()
		<-countriesStopped
	}()

	recorder := metrics.New(countries.BuildEpoch)
	recorder.RegisterSites(cfg.Sites)
	registry := sites.New(cfg.Sites, net.DefaultResolver)
	registry.Resolve(ctx)
	go registry.Run(ctx)

	public := pixel.NewServer(cfg.PublicListen, &pixel.Handler{
		Sites:          registry,
		TrustedProxies: cfg.TrustedProxies,
		Country:        countries.Country,
		Recorder:       recorder,
	})

	serveErr := make(chan error, 1)
	go func() { serveErr <- public.ListenAndServe() }()
	log.Info().
		Str("public_listen", cfg.PublicListen).
		Int("sites", len(cfg.Sites)).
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
