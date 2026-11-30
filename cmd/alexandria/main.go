// Command alexandria is the desktop app: a native window whose content is
// served by internal/web. With --serve it serves the same UI over plain HTTP
// instead, for testing with a browser or curl.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/us0p/alexandria-app/internal/i18n"
	"github.com/us0p/alexandria-app/internal/launch"
	"github.com/us0p/alexandria-app/internal/pricing"
	"github.com/us0p/alexandria-app/internal/version"
	"github.com/us0p/alexandria-app/internal/web"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(log); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		log.Error("alexandria", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := launch.ParseFlags(os.Args[1:], os.Stderr)
	if err != nil {
		return err
	}

	if cfg.Version {
		// Before any window or GTK call, so it works headless too.
		_, err := fmt.Println(version.String())
		return err
	}

	// Prices and the exchange rate load in the background; nothing waits on
	// them (ADR 0008). Settings reads the same service for the AI Cost card.
	feeds, stopFeeds := startPriceFeeds(log, cfg.CacheDir)
	defer stopFeeds()

	if cfg.Serve != "" {
		srv, err := launch.NewServer(log, cfg, web.Options{Prices: feeds})
		if err != nil {
			return err
		}
		defer func() { _ = srv.Close() }()
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return launch.ListenAndServe(ctx, log, cfg.Serve, srv)
	}

	picker := &dialogPicker{}
	srv, err := launch.NewServer(log, cfg, web.Options{Picker: picker, Prices: feeds})
	if err != nil {
		return err
	}
	defer func() { _ = srv.Close() }()
	app := application.New(application.Options{
		Name:        "Alexandria",
		Description: i18n.T(i18n.Default, "app.description"),
		Assets:      application.AssetOptions{Handler: srv},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
		// Matches the installed .desktop file, so the desktop shows its
		// name and icon for the window (packaging/linux).
		Linux: application.LinuxOptions{ApplicationID: launch.AppID},
	})
	picker.app = app
	picker.window = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:  "Alexandria",
		Width:  1200,
		Height: 800,
		// The layout works down to 300px wide (docs/design-system.md, Layout).
		MinWidth:  300,
		MinHeight: 400,
		URL:       "/",
	})
	return app.Run()
}

// startPriceFeeds starts the price and exchange-rate refresh and returns the
// function that stops it. A failure to set it up is logged, not fatal: only
// the reais figures go missing.
func startPriceFeeds(log *slog.Logger, cacheDir string) (feeds web.PriceFeeds, stop func()) {
	if cacheDir == "" {
		dir, err := os.UserCacheDir()
		if err != nil {
			log.Warn("price feeds disabled: no cache directory", "err", err)
			return nil, func() {}
		}
		cacheDir = dir
	}
	svc, err := pricing.New(pricing.Options{CacheDir: cacheDir, Log: log})
	if err != nil {
		log.Warn("price feeds disabled", "err", err)
		return nil, func() {}
	}
	svc.Start()
	return svc, svc.Stop
}

// dialogPicker asks for the Library folder with the native Wails dialog.
type dialogPicker struct {
	app    *application.App
	window application.Window
}

func (p *dialogPicker) PickFolder(context.Context) (string, error) {
	d := p.app.Dialog.OpenFile().
		CanChooseDirectories(true).
		CanChooseFiles(false).
		CanCreateDirectories(false).
		SetTitle(i18n.T(i18n.Default, "today.folder_dialog"))
	if p.window != nil {
		d = d.AttachToWindow(p.window)
	}
	return d.PromptForSingleSelection()
}
