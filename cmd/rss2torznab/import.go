package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/rknightion/rss2torznab/internal/config"
	"github.com/rknightion/rss2torznab/internal/importer"
	"github.com/rknightion/rss2torznab/internal/model"
	"github.com/rknightion/rss2torznab/internal/normalise"
	"github.com/rknightion/rss2torznab/internal/store"
)

func init() { subcommands["import"] = runImport }

// openFromConfig loads the config and opens the store it names, for the offline subcommands.
func openFromConfig(ctx context.Context, cfgPath string) (*config.Config, normalise.Profile, *store.Store, error) {
	cfg, err := config.Load(configPath(cfgPath), os.LookupEnv, version)
	if err != nil {
		return nil, normalise.Profile{}, nil, err
	}
	prof, err := normalise.ProfileFromConfig(cfg.Site)
	if err != nil {
		return nil, normalise.Profile{}, nil, err
	}
	st, err := store.Open(ctx, filepath.Join(cfg.DataDir, "rss2torznab.db"))
	if err != nil {
		return nil, normalise.Profile{}, nil, fmt.Errorf("open store: %w", err)
	}
	return cfg, prof, st, nil
}

func runImport(args []string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return importMain(ctx, args, os.Stdout, os.Stderr)
}

// importMain implements "rss2torznab import [--config f] [--format jsonl|csv] <file>". It never
// sends a request to the site.
func importMain(ctx context.Context, args []string, out, errw io.Writer) int {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	fs.SetOutput(errw)
	cfgPath := fs.String("config", "", "config file (default $RSS2TORZNAB_CONFIG or /config/config.yaml)")
	format := fs.String("format", "", "jsonl or csv (default: by file extension)")
	batch := fs.Int("batch", importer.DefaultBatchSize, "rows per batch and checkpoint")
	usage := func() int {
		fmt.Fprintln(errw, "usage: rss2torznab import [--config file] [--format jsonl|csv] [--batch n] <file>")
		return 2
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	rest := fs.Args()
	if len(rest) == 0 {
		return usage()
	}
	file := rest[0]
	if len(rest) > 1 { // flags may follow the file name
		if err := fs.Parse(rest[1:]); err != nil || fs.NArg() > 0 {
			return usage()
		}
	}
	cfg, prof, st, err := openFromConfig(ctx, *cfgPath)
	if err != nil {
		fmt.Fprintf(errw, "rss2torznab: import: %v\n", err)
		return 1
	}
	defer func() { _ = st.Close() }()
	keys := func(r model.Release) model.Keys { return normalise.Parse(r, prof).Keys() }
	im := importer.New(st, keys, cfg.Site.Categories)
	res, err := im.Import(ctx, file, importer.Options{Format: *format, BatchSize: *batch})
	if err != nil {
		fmt.Fprintf(errw, "rss2torznab: import: %v\n", err)
		if res.Lines > 0 {
			fmt.Fprintf(errw, "progress is saved: run the same command again to resume after line %d\n", res.Lines)
		}
		return 1
	}
	fmt.Fprintf(out, "import %s: new %d, duplicate %d, rejected %d (read to line %d", file, res.New, res.Duplicate, res.Rejected, res.Lines)
	if res.ResumedFrom > 0 {
		fmt.Fprintf(out, ", resumed after line %d", res.ResumedFrom)
	}
	fmt.Fprintln(out, ")")
	if res.Rejected > 0 {
		fmt.Fprintf(out, "rejected rows and their reasons: %s\n", res.RejectsPath)
	}
	return 0
}
