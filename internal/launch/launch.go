// Package launch holds what cmd/alexandria does before showing the UI:
// reading flags, building the web Server and, in dev mode, serving it over
// plain HTTP instead of a window. It keeps main thin and testable.
package launch

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/us0p/alexandria-app/internal/web"
)

// Config is what the command line asks for.
type Config struct {
	// Library is a folder to open at startup, or "".
	Library string
	// Serve is an address to serve the UI on over plain HTTP instead of
	// opening a window, or "".
	Serve string
}

// ParseFlags reads the command line (without the program name).
func ParseFlags(args []string, output io.Writer) (Config, error) {
	var c Config
	fs := flag.NewFlagSet("alexandria", flag.ContinueOnError)
	fs.SetOutput(output)
	fs.StringVar(&c.Library, "library", "", "open the Library at this folder on startup")
	fs.StringVar(&c.Serve, "serve", "", "serve the UI over HTTP at this address (e.g. 127.0.0.1:8765) instead of opening a window")
	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}
	if fs.NArg() > 0 {
		return Config{}, fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	return c, nil
}

// NewServer builds the web Server and opens the Library from the config. A
// Library that cannot be opened is logged, not fatal: the user can still
// choose another folder.
func NewServer(log *slog.Logger, c Config, opts web.Options) (*web.Server, error) {
	srv, err := web.NewServer(log, opts)
	if err != nil {
		return nil, err
	}
	if c.Library != "" {
		if err := srv.OpenLibrary(c.Library); err != nil {
			log.Error("open library", "path", c.Library, "err", err)
		} else {
			log.Info("library opened", "path", c.Library)
		}
	}
	return srv, nil
}

// Serve serves h on l until ctx is done, then shuts down gracefully.
func Serve(ctx context.Context, log *slog.Logger, l net.Listener, h http.Handler) error {
	hs := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	errc := make(chan error, 1)
	go func() { errc <- hs.Serve(l) }()
	log.Info("serving UI over HTTP", "url", "http://"+l.Addr().String())

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := hs.Shutdown(shutdown); err != nil {
		return err
	}
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// ListenAndServe listens on addr and calls Serve.
func ListenAndServe(ctx context.Context, log *slog.Logger, addr string, h http.Handler) error {
	var lc net.ListenConfig
	l, err := lc.Listen(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	return Serve(ctx, log, l, h)
}
