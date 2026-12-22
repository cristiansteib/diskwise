// Command diskwise-scan measures one folder and writes the result to stdout.
//
// It is the only part of diskwise that runs as root. Keep it read-only: it
// must not write files, start programs or read settings.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"diskwise/internal/scan"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) != 2 || !filepath.IsAbs(os.Args[1]) {
		return fmt.Errorf("usage: diskwise-scan /absolute/folder")
	}
	if err := scan.WriteHead(os.Stdout); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// The caller cannot signal a root process, so it closes stdin to stop.
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		cancel()
	}()
	prog := &scan.Progress{}
	go func() {
		for range time.Tick(200 * time.Millisecond) {
			cur, _ := prog.Current.Load().(string)
			fmt.Fprintf(os.Stderr, "progress %d %d %q\n", prog.Files.Load(), prog.Bytes.Load(), cur)
		}
	}()
	res, err := scan.Scan(ctx, os.Args[1], prog)
	if err != nil {
		return err
	}
	res.Admin = scan.IsAdmin()
	return scan.WriteBody(os.Stdout, res)
}
