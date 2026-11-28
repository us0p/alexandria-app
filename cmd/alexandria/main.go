// Command alexandria is the desktop app: a native window whose content is
// served by internal/web.
package main

import (
	"log/slog"
	"os"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/us0p/alexandria-app/internal/web"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	srv, err := web.NewServer(log, web.Options{})
	if err != nil {
		log.Error("build web server", "err", err)
		os.Exit(1)
	}

	app := application.New(application.Options{
		Name:        "Alexandria",
		Description: "Revisão espaçada das suas notas",
		Assets:      application.AssetOptions{Handler: srv},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})

	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:  "Alexandria",
		Width:  1200,
		Height: 800,
		URL:    "/",
	})

	if err := app.Run(); err != nil {
		log.Error("run app", "err", err)
		os.Exit(1)
	}
}
