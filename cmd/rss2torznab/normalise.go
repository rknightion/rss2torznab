package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/rknightion/rss2torznab/internal/config"
	"github.com/rknightion/rss2torznab/internal/model"
	"github.com/rknightion/rss2torznab/internal/normalise"
)

func init() { subcommands["normalise"] = runNormalise }

// configPath resolves the config file: the flag value, else RSS2TORZNAB_CONFIG, else the default.
func configPath(flagValue string) string {
	if flagValue != "" {
		return flagValue
	}
	if v := os.Getenv(config.EnvPrefix + "CONFIG"); v != "" {
		return v
	}
	return "/config/config.yaml"
}

func runNormalise(args []string) int {
	return normaliseMain(args, os.Stdin, os.Stdout, os.Stderr)
}

// normaliseMain reads TSV (raw, category_id, type) on in and writes TSV (raw, form, rendered, ok),
// or with --explain (raw, form, rendered, ok, reason), one row per form. It loads the config only
// for the site profile and the category names.
func normaliseMain(args []string, in io.Reader, out, errw io.Writer) int {
	fs := flag.NewFlagSet("normalise", flag.ContinueOnError)
	fs.SetOutput(errw)
	cfgPath := fs.String("config", "", "config file (default $RSS2TORZNAB_CONFIG or /config/config.yaml)")
	explain := fs.Bool("explain", false, "append a fifth column giving the reason when a title is not recognised")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := config.Load(configPath(*cfgPath), os.LookupEnv, version)
	if err != nil {
		fmt.Fprintf(errw, "rss2torznab: normalise: %v\n", err)
		return 1
	}
	prof, err := normalise.ProfileFromConfig(cfg.Site)
	if err != nil {
		fmt.Fprintf(errw, "rss2torznab: normalise: %v\n", err)
		return 1
	}
	cats := make(map[int]string, len(cfg.Site.Categories))
	for _, c := range cfg.Site.Categories {
		cats[c.ID] = c.Name
	}
	if err := normaliseTSV(in, out, prof, cats, *explain); err != nil {
		fmt.Fprintf(errw, "rss2torznab: normalise: %v\n", err)
		return 1
	}
	return 0
}

// normaliseTSV converts each input row to one output row per form. A title that cannot be placed
// gives one row with form "raw", the raw text and ok false. When explain is true, every row has a
// fifth column: the fixed unplaced reason for raw rows, and empty for placed rows.
func normaliseTSV(in io.Reader, out io.Writer, prof normalise.Profile, cats map[int]string, explain bool) error {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	w := bufio.NewWriter(out)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		cols := strings.SplitN(line, "\t", 3)
		rel := model.Release{RawTitle: cols[0]}
		if len(cols) > 1 {
			if id, err := strconv.Atoi(strings.TrimSpace(cols[1])); err == nil {
				rel.CategoryID, rel.CategoryName = &id, cats[id]
			}
		}
		if len(cols) > 2 {
			rel.Type = strings.TrimSpace(cols[2])
		}
		p := normalise.Parse(rel, prof)
		forms := normalise.Ordered(p.Forms)
		if !p.OK || len(forms) == 0 {
			if explain {
				fmt.Fprintf(w, "%s\traw\t%s\tfalse\t%s\n", rel.RawTitle, rel.RawTitle, p.Reason)
			} else {
				fmt.Fprintf(w, "%s\traw\t%s\tfalse\n", rel.RawTitle, rel.RawTitle)
			}
			continue
		}
		for _, f := range forms {
			rendered, ok := normalise.Render(p, f, "")
			if explain {
				fmt.Fprintf(w, "%s\t%s\t%s\t%t\t\n", rel.RawTitle, normalise.FormName(f), rendered, ok)
			} else {
				fmt.Fprintf(w, "%s\t%s\t%s\t%t\n", rel.RawTitle, normalise.FormName(f), rendered, ok)
			}
		}
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("read input: %w", err)
	}
	return w.Flush()
}
