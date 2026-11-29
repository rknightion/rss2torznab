package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

const healthcheckTimeout = 5 * time.Second

// runHealthcheck is the "healthcheck" subcommand: the image has no shell or curl, so the container
// health check runs this. It exits 0 when /health answers 200 and 1 otherwise.
func runHealthcheck(args []string) int {
	return healthcheck(args, os.Getenv, &http.Client{Timeout: healthcheckTimeout}, os.Stderr)
}

func healthcheck(args []string, getenv func(string) string, c *http.Client, stderr io.Writer) int {
	fs := flag.NewFlagSet("healthcheck", flag.ContinueOnError)
	fs.SetOutput(stderr)
	listen := fs.String("listen", "", "address the server listens on (default $RSS2TORZNAB_LISTEN, else :8080)")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	addr := *listen
	if addr == "" {
		addr = getenv("RSS2TORZNAB_LISTEN")
	}
	if addr == "" {
		addr = ":8080"
	}
	target, err := healthURL(addr)
	if err != nil {
		fmt.Fprintf(stderr, "healthcheck: %v\n", err)
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), healthcheckTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		fmt.Fprintf(stderr, "healthcheck: %v\n", err)
		return 1
	}
	resp, err := c.Do(req)
	if err != nil {
		fmt.Fprintf(stderr, "healthcheck: %v\n", err)
		return 1
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintf(stderr, "healthcheck: status %d\n", resp.StatusCode)
		return 1
	}
	return 0
}

// healthURL builds the loopback URL for a listen address: only its port matters.
func healthURL(listen string) (string, error) {
	port := listen
	if strings.Contains(listen, ":") {
		_, p, err := net.SplitHostPort(listen)
		if err != nil {
			return "", fmt.Errorf("invalid listen address %q", listen)
		}
		port = p
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("invalid listen address %q", listen)
	}
	return "http://127.0.0.1:" + port + "/health", nil
}
