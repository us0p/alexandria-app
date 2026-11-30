package launch

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/challenge"

	"github.com/us0p/alexandria-app/internal/web"
)

func TestParseFlags(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		want    Config
		wantErr bool
	}{
		{name: "no flags opens a window with no Library", args: nil, want: Config{}},
		{name: "library", args: []string{"--library", "/notes"}, want: Config{Library: "/notes"}},
		{name: "serve", args: []string{"-serve=127.0.0.1:8765"}, want: Config{Serve: "127.0.0.1:8765"}},
		{name: "both", args: []string{"--serve", ":0", "--library", "/n"}, want: Config{Library: "/n", Serve: ":0"}},
		{name: "machine dirs", args: []string{"--config-dir", "/c", "--cache-dir", "/k"}, want: Config{ConfigDir: "/c", CacheDir: "/k"}},
		{name: "dev level size", args: []string{"--dev-level-questions", "4"}, want: Config{DevLevelQuestions: 4}},
		{name: "version", args: []string{"--version"}, want: Config{Version: true}},
		{name: "unknown flag", args: []string{"--nope"}, wantErr: true},
		{name: "stray argument", args: []string{"/notes"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseFlags(tt.args, io.Discard)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("Config = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestParseFlagsHelp(t *testing.T) {
	var out bytes.Buffer
	if _, err := ParseFlags([]string{"-h"}, &out); !errors.Is(err, flag.ErrHelp) {
		t.Errorf("err = %v, want flag.ErrHelp", err)
	}
	if !strings.Contains(out.String(), "-library") || !strings.Contains(out.String(), "-serve") {
		t.Errorf("usage does not list the flags:\n%s", out.String())
	}
}

func testLog(buf *bytes.Buffer) *slog.Logger { return slog.New(slog.NewTextHandler(buf, nil)) }

func get(t *testing.T, h http.Handler, path string) string {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, http.NoBody))
	return rec.Body.String()
}

func TestNewServerOpensTheLibrary(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.md"), []byte("---\nid: a\ntags: [x]\n---\n# Alpha\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	machine := Config{ConfigDir: t.TempDir(), CacheDir: t.TempDir()}
	c := machine
	c.Library = dir
	srv, err := NewServer(testLog(&logs), c, web.Options{})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	if body := get(t, srv, "/notes"); !strings.Contains(body, "Alpha") {
		t.Error("the --library folder was not opened")
	}
	if !strings.Contains(logs.String(), "library opened") {
		t.Errorf("logs = %s", logs.String())
	}
	if _, err := os.Stat(filepath.Join(dir, ".alexandria", "events")); err != nil {
		t.Errorf("the applied Scan was not recorded in the Library's event log: %v", err)
	}
	_ = srv.Close()

	// Started again without --library, it reopens the last Library.
	again, err := NewServer(testLog(&logs), machine, web.Options{})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	t.Cleanup(func() { _ = again.Close() })
	if body := get(t, again, "/notes"); !strings.Contains(body, "Alpha") {
		t.Error("the last Library was not reopened")
	}
	data, err := os.ReadFile(filepath.Join(machine.ConfigDir, "alexandria", "settings.json"))
	if err != nil || !strings.Contains(string(data), "lastLibrary") {
		t.Errorf("last Library not remembered in the per-machine settings: %s %v", data, err)
	}
}

func TestSecondInstanceIsToldTheLibraryIsInUse(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.md"), []byte("# Alpha\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := Config{Library: dir, ConfigDir: t.TempDir(), CacheDir: t.TempDir()}
	var logs bytes.Buffer
	first, err := NewServer(testLog(&logs), c, web.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = first.Close() })
	second, err := NewServer(testLog(&logs), c, web.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if body := get(t, second, "/"); !strings.Contains(body, "Esta Biblioteca já está aberta em outra janela do Alexandria") {
		t.Errorf("second instance does not explain the lock:\n%s", body)
	}
}

func TestNewServerSurvivesABadLibrary(t *testing.T) {
	var logs bytes.Buffer
	srv, err := NewServer(testLog(&logs), Config{Library: filepath.Join(t.TempDir(), "missing"), ConfigDir: t.TempDir(), CacheDir: t.TempDir()}, web.Options{})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	if body := get(t, srv, "/"); !strings.Contains(body, "Escolher pasta") {
		t.Error("a bad --library should leave the opening screen usable")
	}
	if !strings.Contains(logs.String(), "open library") {
		t.Errorf("the failure was not logged: %s", logs.String())
	}
}

func TestServeUntilCancelled(t *testing.T) {
	var lc net.ListenConfig
	l, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") })
	done := make(chan error, 1)
	var logs bytes.Buffer
	go func() { done <- Serve(ctx, testLog(&logs), l, h) }()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+l.Addr().String()+"/", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(body) != "ok" {
		t.Errorf("body = %q", body)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Serve returned %v after shutdown, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not stop after the context was canceled")
	}
}

func TestServeReportsAClosedListener(t *testing.T) {
	var lc net.ListenConfig
	l, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = l.Close()
	if err := Serve(t.Context(), testLog(&bytes.Buffer{}), l, http.NotFoundHandler()); err == nil {
		t.Error("Serve on a closed listener succeeded")
	}
}

func TestListenAndServeBadAddress(t *testing.T) {
	if err := ListenAndServe(t.Context(), testLog(&bytes.Buffer{}), "not-an-address", http.NotFoundHandler()); err == nil {
		t.Error("ListenAndServe accepted a bad address")
	}
}

func TestCapLevelsForDevelopment(t *testing.T) {
	saved := challenge.Levels
	t.Cleanup(func() { challenge.Levels = saved })
	capLevels(12)
	if got := []int{challenge.Levels[0].Questions, challenge.Levels[1].Questions, challenge.Levels[2].Questions}; got[0] != 10 || got[1] != 12 || got[2] != 12 {
		t.Errorf("capped levels = %v, want 10 12 12", got)
	}
}

// TestNormalRunKeepsTheLevelSizes: without --dev-level-questions (or with a
// value that is not positive), a run asks the full 10 / 15 / 20 Questions.
func TestNormalRunKeepsTheLevelSizes(t *testing.T) {
	saved := challenge.Levels
	t.Cleanup(func() { challenge.Levels = saved })
	for _, args := range [][]string{nil, {"--dev-level-questions", "0"}, {"--dev-level-questions", "-3"}} {
		c, err := ParseFlags(args, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		c.ConfigDir, c.CacheDir = t.TempDir(), t.TempDir()
		var logs bytes.Buffer
		srv, err := NewServer(testLog(&logs), c, web.Options{})
		if err != nil {
			t.Fatal(err)
		}
		_ = srv.Close()
		if challenge.Levels != saved {
			t.Errorf("args %v changed the levels to %+v", args, challenge.Levels)
		}
		if strings.Contains(logs.String(), "capped") {
			t.Errorf("args %v logged a cap:\n%s", args, logs.String())
		}
	}
}

func post(t *testing.T, h http.Handler, path string, form url.Values) string {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	h.ServeHTTP(rec, req)
	return rec.Body.String()
}

func TestFirstRunOpensTheGuideUntilItIsFinished(t *testing.T) {
	machine := Config{ConfigDir: t.TempDir(), CacheDir: t.TempDir()}
	srv, err := NewServer(testLog(&bytes.Buffer{}), machine, web.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if body := get(t, srv, "/"); !strings.Contains(body, "Boas-vindas ao Alexandria") {
		t.Fatalf("a fresh install opens the guide:\n%s", body)
	}
	if body := post(t, srv, "/welcome/done", url.Values{}); !strings.Contains(body, "Hoje") || strings.Contains(body, "Boas-vindas") {
		t.Errorf("finishing the guide shows Hoje:\n%s", body)
	}
	_ = srv.Close()

	again, err := NewServer(testLog(&bytes.Buffer{}), machine, web.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = again.Close() }()
	if body := get(t, again, "/"); strings.Contains(body, "Boas-vindas ao Alexandria") {
		t.Error("the guide was remembered as finished, so it does not open again")
	}
}

func TestLibraryOnTheCommandLineSkipsTheGuide(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.md"), []byte("---\nid: a\ntags: [x]\n---\n# Alpha\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := Config{ConfigDir: t.TempDir(), CacheDir: t.TempDir(), Library: dir}
	srv, err := NewServer(testLog(&bytes.Buffer{}), c, web.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = srv.Close() }()
	if body := get(t, srv, "/"); strings.Contains(body, "Boas-vindas ao Alexandria") {
		t.Error("--library opens the Library, not the guide")
	}
}

func TestAppIDIsAValidApplicationID(t *testing.T) {
	// GTK and D-Bus: at least two dot-separated elements of [A-Za-z0-9_-],
	// none starting with a digit. The .desktop file is named after it.
	elems := strings.Split(AppID, ".")
	if len(elems) < 2 {
		t.Fatalf("AppID %q needs two elements", AppID)
	}
	for _, e := range elems {
		if e == "" || (e[0] >= '0' && e[0] <= '9') || strings.Trim(e, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-") != "" {
			t.Errorf("invalid element %q in %q", e, AppID)
		}
	}
	desktop := filepath.Join("..", "..", "packaging", "linux", AppID+".desktop")
	data, err := os.ReadFile(desktop)
	if err != nil {
		t.Fatalf("the .desktop file must be named after AppID: %v", err)
	}
	if !strings.Contains(string(data), "StartupWMClass="+AppID) || !strings.Contains(string(data), "Icon="+AppID) {
		t.Errorf("%s does not use the AppID:\n%s", desktop, data)
	}
}
