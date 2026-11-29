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

	"go.yaml.in/yaml/v4"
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
	listen := fs.String("listen", "", "address the server listens on (default $RSS2TORZNAB_LISTEN, then listen in the config file, then :8080)")
	cfgFlag := fs.String("config", "", "config file (default $RSS2TORZNAB_CONFIG, then /config/config.yaml)")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	addr := *listen
	if addr == "" {
		addr = getenv("RSS2TORZNAB_LISTEN")
	}
	if addr == "" {
		path := *cfgFlag
		if path == "" {
			path = getenv("RSS2TORZNAB_CONFIG")
		}
		if path == "" {
			path = "/config/config.yaml"
		}
		addr = listenFromFile(path)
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

// healthURL builds the probe URL for a listen address. An explicit bind host is kept, because a
// server bound to one interface does not answer on loopback; only wildcard listeners (empty host,
// 0.0.0.0, ::) are probed over loopback, in the matching address family.
func healthURL(listen string) (string, error) {
	host, port := "127.0.0.1", listen
	if strings.Contains(listen, ":") {
		h, p, err := net.SplitHostPort(listen)
		if err != nil {
			return "", fmt.Errorf("invalid listen address %q", listen)
		}
		port = p
		switch h {
		case "", "0.0.0.0":
		case "::":
			host = "[::1]"
		default:
			host = h
			if strings.Contains(h, ":") {
				host = "[" + h + "]"
			}
		}
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("invalid listen address %q", listen)
	}
	return "http://" + host + ":" + port + "/health", nil
}

// listenFromFile reads only the listen key, so the probe agrees with serve without needing the
// secrets a full config load would check. A missing or unreadable file gives "".
func listenFromFile(path string) string {
	b, err := os.ReadFile(path) // #nosec G304 -- the operator's own config path
	if err != nil {
		return ""
	}
	var c struct {
		Listen string `yaml:"listen"`
	}
	if yaml.Unmarshal(b, &c) != nil {
		return ""
	}
	return c.Listen
}
