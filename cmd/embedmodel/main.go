// Command embedmodel downloads the pinned embedding model, its tokenizer and
// the ONNX Runtime library into a folder, checking every SHA-256. It is what
// `make embed-model` runs, so the pins live in one place: internal/embed.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"

	"github.com/us0p/alexandria-app/internal/embed"
)

func main() {
	dir := flag.String("dir", ".models/embed", "folder to download into")
	flag.Parse()
	if err := run(*dir); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(dir string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	last := ""
	d := embed.Downloader{Progress: func(p embed.DownloadProgress) {
		if p.File != last {
			last = p.File
			fmt.Fprintf(os.Stderr, "[%d/%d] %s\n", p.Index, p.Files, p.File)
		}
	}}
	return d.Download(ctx, dir)
}
