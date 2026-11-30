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
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/us0p/alexandria-app/internal/challenge"
	"github.com/us0p/alexandria-app/internal/embed"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/settings"
	"github.com/us0p/alexandria-app/internal/web"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// AppID identifies the app to the desktop: the Linux application id and
// .desktop file name, and the macOS bundle identifier.
const AppID = "io.github.us0p.alexandria"

// Config is what the command line asks for.
type Config struct {
	// Library is a folder to open at startup, or "".
	Library string
	// Serve is an address to serve the UI on over plain HTTP instead of
	// opening a window, or "".
	Serve string
	// ConfigDir and CacheDir override the per-machine directories
	// (os.UserConfigDir and os.UserCacheDir), for development and tests.
	ConfigDir string
	CacheDir  string
	// ExtractOnly, a comma-separated list of Note paths, limits Claim
	// extraction to those Notes: a development aid to keep a run cheap.
	ExtractOnly string
	// DevLevelQuestions, when above 0, caps how many Questions each
	// Challenge Level asks: a development aid to try a Challenge on a
	// small Topic (a few Links). Never set in a release.
	DevLevelQuestions int
	// Version asks only for the version: print it and exit.
	Version bool
}

// ParseFlags reads the command line (without the program name).
func ParseFlags(args []string, output io.Writer) (Config, error) {
	var c Config
	fs := flag.NewFlagSet("alexandria", flag.ContinueOnError)
	fs.SetOutput(output)
	fs.StringVar(&c.Library, "library", "", "open the Library at this folder on startup")
	fs.StringVar(&c.Serve, "serve", "", "serve the UI over HTTP at this address (e.g. 127.0.0.1:8765) instead of opening a window")
	fs.StringVar(&c.ConfigDir, "config-dir", "", "per-machine config directory (default: the user config directory); for development")
	fs.StringVar(&c.CacheDir, "cache-dir", "", "per-machine cache directory (default: the user cache directory); for development")
	fs.StringVar(&c.ExtractOnly, "extract-only", "", "extract Claims only from these comma-separated Note paths; for development")
	fs.IntVar(&c.DevLevelQuestions, "dev-level-questions", 0, "cap the Questions of every Challenge Level at this number; for development")
	fs.BoolVar(&c.Version, "version", false, "print the version and exit")
	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}
	if fs.NArg() > 0 {
		return Config{}, fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	return c, nil
}

// NewServer builds the web Server and opens a Library: the one from the
// config or, without one, the last Library opened on this machine. A Library
// that cannot be opened is logged, not fatal: the opening screen explains
// why and the user can choose another folder.
func NewServer(log *slog.Logger, c Config, opts web.Options) (*web.Server, error) {
	dirs, err := c.machineDirs()
	if err != nil {
		return nil, err
	}
	if c.DevLevelQuestions > 0 {
		capLevels(c.DevLevelQuestions)
		log.Warn("development: Challenge Levels capped", "questions", c.DevLevelQuestions)
	}
	store := &settings.Store{ConfigDir: dirs.ConfigDir}
	st, err := store.Load()
	damaged := err != nil
	if damaged {
		log.Warn("read settings, using defaults", "err", err)
	}
	backend := &settingsBackend{store: store, ledger: &llm.FileLedger{Path: filepath.Join(dirs.ConfigDir, "alexandria", "usage.json")}}
	if opts.Settings == nil {
		opts.Settings = backend
	}
	dirs.Extraction = workspace.ExtractionConfig{NewExtractor: backend.extractor, NewInferrer: backend.inferrer, Only: c.extractOnly(), Log: log}
	dirs.Review = workspace.ReviewConfig{
		NewGenerator: backend.generator, NewCorrector: backend.corrector, NewTranslator: backend.translator,
		NewClaimsPerDay: backend.newClaimsPerDay, NewLinksPerDay: backend.newLinksPerDay,
	}
	dirs.NoteEdits = workspace.NoteEditConfig{NewProvider: backend.correctionLLM}
	dirs.AppLanguage = backend.appLanguage
	if opts.Prices != nil {
		wirePrices(&dirs, store, opts.Prices)
	}
	models := newModelManager(dirs.CacheDir, bundledRuntime())
	dirs.Continuity = workspace.ContinuityConfig{NewEmbedder: models.embedder, NewJudge: backend.judge, Log: log}
	if opts.Model == nil {
		opts.Model = models
	}
	if opts.Workspaces == nil {
		opts.Workspaces = func(ctx context.Context, root string) (web.Workspace, error) {
			return workspace.Open(ctx, root, dirs)
		}
	}
	if opts.OnOpen == nil {
		opts.OnOpen = func(root string) {
			if _, err := store.Update(func(s *settings.Settings) { s.LastLibrary = root }); err != nil {
				log.Warn("remember last library", "err", err)
			}
		}
	}
	// The first-run guide opens when no Library was ever opened and the
	// guide was never finished; a --library run goes straight to it.
	opts.FirstRun = opts.FirstRun || (!damaged && st.FirstRun() && c.Library == "")
	if opts.OnOnboarded == nil {
		opts.OnOnboarded = func() error {
			_, err := store.Update(func(s *settings.Settings) { s.Onboarded = true })
			return err
		}
	}
	srv, err := web.NewServer(log, opts)
	if err != nil {
		return nil, err
	}
	root := c.Library
	if root == "" {
		root = st.LastLibrary
	}
	if root != "" {
		if err := srv.OpenLibrary(root); err != nil {
			log.Error("open library", "path", root, "err", err)
		} else {
			log.Info("library opened", "path", root)
		}
	}
	return srv, nil
}

func (c Config) extractOnly() []string {
	var out []string
	for _, p := range strings.Split(c.ExtractOnly, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// machineDirs resolves the per-machine directories.
func (c Config) machineDirs() (workspace.Config, error) {
	cfg := workspace.Config{ConfigDir: c.ConfigDir, CacheDir: c.CacheDir}
	var err error
	if cfg.ConfigDir == "" {
		if cfg.ConfigDir, err = os.UserConfigDir(); err != nil {
			return cfg, fmt.Errorf("find the config directory: %w", err)
		}
	}
	if cfg.CacheDir == "" {
		if cfg.CacheDir, err = os.UserCacheDir(); err != nil {
			return cfg, fmt.Errorf("find the cache directory: %w", err)
		}
	}
	return cfg, nil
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

// bundledRuntime is the ONNX Runtime library a release ships beside the
// binary, or "" in a development build.
func bundledRuntime() string {
	exe, err := executable()
	if err != nil {
		return ""
	}
	return embed.BundledRuntime(exe, runtime.GOOS)
}

// capLevels caps the Questions of every Challenge Level at n
// (--dev-level-questions).
func capLevels(n int) {
	for i := range challenge.Levels {
		challenge.Levels[i].Questions = min(challenge.Levels[i].Questions, n)
	}
}
