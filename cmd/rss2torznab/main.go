// Command rss2torznab caches a tracker's RSS feed and serves it as a searchable Torznab indexer.
package main

import (
	"fmt"
	"os"
	"slices"
)

// Set at build time with -ldflags.
var (
	version   = "dev"
	commit    = "unknown"
	buildDate = "unknown"
)

// subcommands maps each subcommand to its entry point. A subcommand that is not built yet is
// absent, and dispatch reports it as not implemented.
var subcommands = map[string]func(args []string) int{
	"version":     runVersion,
	"healthcheck": runHealthcheck,
}

// known lists every subcommand the design defines, built or not.
var known = []string{"serve", "import", "export", "normalise", "healthcheck", "version"}

func main() {
	os.Exit(dispatch(os.Args[1:]))
}

func dispatch(args []string) int {
	name := "serve"
	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		name, args = args[0], args[1:]
	}
	if run, ok := subcommands[name]; ok {
		return run(args)
	}
	if slices.Contains(known, name) {
		fmt.Fprintf(os.Stderr, "rss2torznab: %s: not implemented yet\n", name)
		return 2
	}
	fmt.Fprintf(os.Stderr, "rss2torznab: unknown subcommand %q (known: %v)\n", name, known)
	return 2
}

func runVersion(_ []string) int {
	fmt.Printf("rss2torznab %s (commit %s, built %s)\n", version, commit, buildDate)
	return 0
}
