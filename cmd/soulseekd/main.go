package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"soulseekarr/internal/api"
	"soulseekarr/internal/app"
	"soulseekarr/internal/config"
	"soulseekarr/internal/engine"
	"soulseekarr/web"
)

var version = "dev"

func main() {
	var cfgFile, listen string
	var showVersion, demo bool
	flag.StringVar(&cfgFile, "config", "", "YAML configuration file")
	flag.StringVar(&listen, "listen", "", "override the HTTP listen address")
	flag.BoolVar(&showVersion, "version", false, "print the version and exit")
	flag.BoolVar(&demo, "demo", false, "run a local fixture with separate demo data")
	flag.Parse()
	if showVersion {
		fmt.Println(version)
		return
	}
	if err := run(cfgFile, listen, demo); err != nil {
		slog.Error("soulseekarr stopped", "error", err)
		os.Exit(1)
	}
}
func run(cfgFile, listen string, demo bool) error {
	if demo && cfgFile != "" {
		return errors.New("demo uses isolated defaults; omit --config")
	}
	var cfg config.Config
	var err error
	if demo {
		cfg, err = config.LoadDemo()
	} else {
		cfg, err = config.Load(cfgFile)
	}
	if err != nil {
		return err
	}
	if listen != "" {
		cfg.HTTP.Listen = listen
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	a, err := app.Open(ctx, cfg)
	if err != nil {
		return err
	}
	defer a.Close()
	if demo {
		a.Start(engine.Demo{Ctx: ctx, Hooks: a.Hooks()})
	} else {
		c, err := engine.New(ctx, engine.Options{Server: cfg.Soulseek.Address, Username: cfg.Soulseek.Username, Password: cfg.Soulseek.Password,
			Port: cfg.Soulseek.ListenPort, UploadSlots: cfg.Transfers.UploadSlots, AllowPrivate: cfg.Soulseek.AllowPrivatePeers}, a.Hooks())
		if err != nil {
			return err
		}
		defer func() {
			stop()
			c.Close()
		}()
		a.Start(c)
		c.Start()
		if cfg.APIKey == "" && cfg.HTTP.WebLoginRequired {
			slog.Info("initial access setup uses API_TOKEN_FILE")
		}
	}
	h, err := api.New(a, version, web.Handler())
	if err != nil {
		return err
	}
	server := &http.Server{Addr: cfg.HTTP.Listen, Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second, WriteTimeout: 30 * time.Second}
	stopped := make(chan error, 1)
	go func() {
		slog.Info("HTTP listening", "address", cfg.HTTP.Listen, "demo", demo, "version", version)
		stopped <- server.ListenAndServe()
	}()
	select {
	case err = <-stopped:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		if err = server.Shutdown(shutdown); err != nil {
			_ = server.Close()
		}
		if err = <-stopped; !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}
