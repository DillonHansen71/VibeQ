package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"vibeq/internal/update"
)

func runUpdate(args []string) int {
	current := update.Current()
	fs := flag.NewFlagSet("vibeq update", flag.ContinueOnError)
	check := fs.Bool("check", false, "only check for an update")
	channel := fs.String("channel", current.Channel(), "update channel: stable or main")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 1
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: vibeq update [--check] [--channel stable|main]")
		return 1
	}
	// Capture the executable before discovery so another updater cannot swap it
	// while this invocation is choosing a release and then be overwritten.
	var path string
	var original os.FileInfo
	var err error
	if !*check {
		path, err = update.Executable()
		if err == nil {
			original, err = os.Stat(path)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "vibeq update: %v\n", err)
			return 1
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	discovery, cancel := context.WithTimeout(ctx, 15*time.Second)
	release, err := update.Check(discovery, *channel)
	cancel()
	if err != nil {
		fmt.Fprintf(os.Stderr, "vibeq update: %v\n", err)
		return 1
	}
	if release.Name == "" {
		fmt.Println("No stable vMAJOR.MINOR.PATCH tags are published yet.")
		return 0
	}
	if !release.Available(current) {
		fmt.Printf("vibeq %s is current for the %s channel.\n", current, *channel)
		return 0
	}
	fmt.Printf("Installed: %s\nAvailable: %s (%.12s)\n", current, release.Name, release.Revision)
	if *check {
		return 0
	}
	if err := update.Install(ctx, release, path, original, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "vibeq update: %v\n", err)
		return 1
	}
	fmt.Printf("Installed %s at %s. Reopen the TUI to use it.\n", release.Name, path)
	return 0
}
