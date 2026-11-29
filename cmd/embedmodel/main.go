// Command embedmodel downloads the pinned embedding model, its tokenizer and
// the ONNX Runtime library into a folder, checking every SHA-256. It is what
// `make embed-model` runs, so the pins live in one place: internal/embed.
//
// With -runtime-only it fetches only the ONNX Runtime library, for the
// platform named by -goos and -goarch: `make package` uses it to ship the
// library beside the binary.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"

	"github.com/us0p/alexandria-app/internal/embed"
)

type options struct {
	dir         string
	runtimeOnly bool
	goos        string
	goarch      string
	archiveDir  string
}

func main() {
	o, err := parse(os.Args[1:], os.Stderr)
	if err != nil {
		os.Exit(2)
	}
	if err := run(o); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func parse(args []string, out io.Writer) (options, error) {
	var o options
	fs := flag.NewFlagSet("embedmodel", flag.ContinueOnError)
	fs.SetOutput(out)
	fs.StringVar(&o.dir, "dir", ".models/embed", "folder to download into")
	fs.BoolVar(&o.runtimeOnly, "runtime-only", false, "fetch only the ONNX Runtime library")
	fs.StringVar(&o.goos, "goos", runtime.GOOS, "target operating system of the runtime library")
	fs.StringVar(&o.goarch, "goarch", runtime.GOARCH, "target architecture of the runtime library")
	fs.StringVar(&o.archiveDir, "archive-dir", "", "keep the downloaded ONNX Runtime package in this folder for the next run")
	return o, fs.Parse(args)
}

// assets picks what to download.
func (o options) assets() ([]embed.Asset, error) {
	if o.runtimeOnly {
		a, err := embed.RuntimeAsset(o.goos, o.goarch)
		return []embed.Asset{a}, err
	}
	return embed.Assets(o.goos, o.goarch)
}

func run(o options) error {
	assets, err := o.assets()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	last := ""
	d := embed.Downloader{Assets: assets, ArchiveDir: o.archiveDir, Progress: func(p embed.DownloadProgress) {
		if p.File != last {
			last = p.File
			fmt.Fprintf(os.Stderr, "[%d/%d] %s\n", p.Index, p.Files, p.File)
		}
	}}
	return d.Download(ctx, o.dir)
}
