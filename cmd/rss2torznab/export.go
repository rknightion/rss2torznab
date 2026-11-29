package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/rknightion/rss2torznab/internal/importer"
)

func init() { subcommands["export"] = runExport }

// parseWindow reads a duration such as "36h" or "7d" (days are accepted too).
func parseWindow(s string) (time.Duration, error) {
	if days, ok := strings.CutSuffix(s, "d"); ok {
		n, err := strconv.ParseFloat(days, 64)
		if err != nil || n <= 0 {
			return 0, fmt.Errorf("bad window %q", s)
		}
		return time.Duration(n * float64(24*time.Hour)), nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("bad window %q", s)
	}
	return d, nil
}

func runExport(args []string) int {
	return exportMain(context.Background(), args, os.Stdout, os.Stderr)
}

// exportMain implements "rss2torznab export --since <duration>": TSV (raw, category_id, type) of
// the releases first seen in the window, the input of the normalise subcommand.
func exportMain(ctx context.Context, args []string, out, errw io.Writer) int {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	fs.SetOutput(errw)
	cfgPath := fs.String("config", "", "config file (default $RSS2TORZNAB_CONFIG or /config/config.yaml)")
	since := fs.String("since", "", "window, such as 24h or 7d (required)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *since == "" || fs.NArg() > 0 {
		fmt.Fprintln(errw, "usage: rss2torznab export --since <duration> [--config file]")
		return 2
	}
	window, err := parseWindow(*since)
	if err != nil {
		fmt.Fprintf(errw, "rss2torznab: export: %v\n", err)
		return 2
	}
	_, _, st, err := openFromConfig(ctx, *cfgPath)
	if err != nil {
		fmt.Fprintf(errw, "rss2torznab: export: %v\n", err)
		return 1
	}
	defer func() { _ = st.Close() }()
	if _, err := importer.Export(ctx, st, window, time.Now(), out); err != nil {
		fmt.Fprintf(errw, "rss2torznab: export: %v\n", err)
		return 1
	}
	return 0
}
