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

	if cfg.Serve != "" {
		srv, err := launch.NewServer(log, cfg, web.Options{})
		if err != nil {
			return err
		}
		defer func() { _ = srv.Close() }()
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return launch.ListenAndServe(ctx, log, cfg.Serve, srv)
	}

	picker := &dialogPicker{}
	srv, err := launch.NewServer(log, cfg, web.Options{Picker: picker})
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
		URL:    "/",
	})
	return app.Run()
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
