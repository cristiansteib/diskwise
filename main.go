// Command diskwise shows where disk space goes and what can be cleaned up.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"

	"diskwise/internal/clean"
	"diskwise/internal/cli"
	"diskwise/internal/ui"
	"diskwise/internal/update"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "diskwise:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	u, err := clean.CurrentUser()
	if err != nil {
		return err
	}
	var roots []string
	if len(args) > 0 {
		switch {
		case args[0] == "--version":
			args[0] = "version"
			return cli.Run(context.Background(), os.Stdout, u, args)
		case args[0] == "update":
			up, err := update.New(cli.Version)
			if err != nil {
				return err
			}
			return up.Now()
		case args[0] == "help" || args[0] == "-h" || args[0] == "--help":
			fmt.Print(cli.Usage)
			return nil
		case cli.Is(args[0]):
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
			defer stop()
			return cli.Run(ctx, os.Stdout, u, args)
		case strings.HasPrefix(args[0], "-") || len(args) > 1:
			return fmt.Errorf("unknown arguments\n\n%s", cli.Usage)
		}
		root, err := filepath.EvalSymlinks(args[0])
		if err == nil {
			root, err = filepath.Abs(root)
		}
		if err != nil {
			return fmt.Errorf("%w\n\n%s", err, cli.Usage)
		}
		roots = []string{root}
	}
	up, _ := update.New(cli.Version) // without its own path it only cannot update
	up.AtStart()
	for {
		again, err := ui.Run(roots, u, up)
		if err != nil || !again {
			return err
		}
		up.Apply()
	}
}
