package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rknightion/rss2torznab/internal/catalogue"
	"github.com/rknightion/rss2torznab/internal/config"
	"github.com/rknightion/rss2torznab/internal/model"
	"github.com/rknightion/rss2torznab/internal/store"
)

func freeLoopbackAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func waitHealthy(t *testing.T, addr string) {
	t.Helper()
	tr := &http.Transport{DisableKeepAlives: true}
	defer tr.CloseIdleConnections()
	c := &http.Client{Timeout: time.Second, Transport: tr}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := c.Get("http://" + addr + "/health")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("server on %s did not become healthy", addr)
}

func TestServeShutdown(t *testing.T) {
	const testAPIKey = "PLACEHOLDERKEY00000000000000000000"
	validTorrent := []byte("d4:infod4:name4:testee")

	cases := []struct {
		name      string
		status    int
		retry     string
		body      []byte
		wantBlock bool
	}{
		{
			name:   "in-flight fetch records infohash before store closes",
			status: http.StatusOK,
			body:   validTorrent,
		},
		{
			name:      "in-flight fetch records gate block before store closes",
			status:    http.StatusTooManyRequests,
			retry:     "120",
			wantBlock: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dataDir := t.TempDir()
			dbPath := filepath.Join(dataDir, "rss2torznab.db")
			now := time.Now().UTC().Add(-time.Hour)
			st, err := store.Open(context.Background(), dbPath)
			if err != nil {
				t.Fatal(err)
			}
			_, err = st.UpsertFeedItems(context.Background(), []model.Release{{
				TorrentID:    2,
				RawTitle:     "Test Show S01E01 [1080p]",
				Type:         "HD1080p",
				CategoryName: "HD1080p",
				PublishedAt:  now,
				FirstSeenAt:  now,
				LastSeenAt:   now,
				Source:       "feed:latest",
			}}, func(r model.Release) model.Keys { return model.Keys{NameFold: r.RawTitle} })
			if err != nil {
				t.Fatal(err)
			}
			if err := st.Close(); err != nil {
				t.Fatal(err)
			}

			inflight := make(chan struct{})
			release := make(chan struct{})
			var once sync.Once
			trackerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				once.Do(func() { close(inflight) })
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
				if tc.retry != "" {
					w.Header().Set("Retry-After", tc.retry)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write(tc.body)
			}))
			defer trackerSrv.Close()

			addr := freeLoopbackAddr(t)
			one := 1
			cfg := &config.Config{
				Listen:    addr,
				PublicURL: "http://" + addr,
				DataDir:   dataDir,
				APIKey:    testAPIKey,
				LogLevel:  "error",
				Site: config.Site{
					Adapter:      "unit3d",
					BaseURL:      trackerSrv.URL,
					RSSKey:       "PLACEHOLDERKEY",
					UserAgent:    "test-agent/1",
					MinGap:       config.Duration(2 * time.Second),
					ReleaseGroup: "EXAMPLEGRP",
					FlagLabels:   "unknown",
					Categories:   []config.Category{{ID: 1, Name: "HD1080p"}},
					Types:        []config.SiteType{{Name: "HD1080p", Category: 5040}},
				},
				Feeds: []config.Feed{{
					Name:     "latest",
					ID:       1,
					Interval: config.Duration(30 * time.Minute),
				}},
				Torznab: config.Torznab{Seeders: &one, Peers: &one},
				Download: config.Download{
					WaitMax:      config.Duration(70 * time.Second),
					FetchTimeout: config.Duration(20 * time.Second),
				},
				Backup: config.Backup{Keep: 1},
			}

			serveCtx, serveCancel := context.WithCancel(context.Background())
			defer serveCancel()
			serveErr := make(chan error, 1)
			go func() {
				serveErr <- serve(serveCtx, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
			}()
			waitHealthy(t, addr)

			reqCtx, reqCancel := context.WithCancel(context.Background())
			reqDone := make(chan error, 1)
			go func() {
				tr := &http.Transport{DisableKeepAlives: true}
				defer tr.CloseIdleConnections()
				client := &http.Client{Transport: tr}
				req, err := http.NewRequestWithContext(reqCtx, http.MethodGet,
					fmt.Sprintf("http://%s/download/2?apikey=%s", addr, testAPIKey), nil)
				if err != nil {
					reqDone <- err
					return
				}
				resp, err := client.Do(req)
				if resp != nil {
					_ = resp.Body.Close()
				}
				reqDone <- err
			}()

			select {
			case <-inflight:
			case <-time.After(5 * time.Second):
				t.Fatal("download fetch did not reach tracker")
			}

			// Simulate the Torznab client disconnecting before shutdown, so httpSrv.Shutdown
			// cannot rely on an open HTTP handler to hold the store open.
			reqCancel()
			<-reqDone

			// Trigger shutdown while the tracker request is still in flight.
			serveCancel()

			// Reply well inside the 10s shutdown grace.
			time.Sleep(150 * time.Millisecond)
			close(release)

			select {
			case err := <-serveErr:
				if err != nil {
					t.Fatalf("serve returned error: %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("serve did not exit after tracker replied")
			}

			verifySt, err := store.Open(context.Background(), dbPath)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = verifySt.Close() }()

			if tc.wantBlock {
				gs, err := verifySt.LoadGate(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				if gs.BlockedUntil.IsZero() {
					t.Fatal("gate block was not recorded before store closed")
				}
				return
			}
			hit, err := verifySt.Get(context.Background(), 2)
			if err != nil {
				t.Fatal(err)
			}
			if hit.Release.Infohash == nil {
				t.Fatal("infohash was not recorded before store closed")
			}
		})
	}
}

func TestServeShutdownAbandonsGateWaiter(t *testing.T) {
	const testAPIKey = "PLACEHOLDERKEY00000000000000000000"
	validTorrent := []byte("d4:infod4:name4:testee")

	dataDir := t.TempDir()
	dbPath := filepath.Join(dataDir, "rss2torznab.db")
	now := time.Now().UTC().Add(-time.Hour)
	st, err := store.Open(context.Background(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.UpsertFeedItems(context.Background(), []model.Release{
		{TorrentID: 1, RawTitle: "Show One S01E01 [1080p]", Type: "HD1080p", CategoryName: "HD1080p", PublishedAt: now, FirstSeenAt: now, LastSeenAt: now, Source: "feed:latest"},
		{TorrentID: 2, RawTitle: "Show Two S01E01 [1080p]", Type: "HD1080p", CategoryName: "HD1080p", PublishedAt: now, FirstSeenAt: now, LastSeenAt: now, Source: "feed:latest"},
	}, func(r model.Release) model.Keys { return model.Keys{NameFold: r.RawTitle} })
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	inflight1, release1 := make(chan struct{}), make(chan struct{})
	var once sync.Once
	var hits2 atomic.Int32
	trackerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/torrent/download/2.PLACEHOLDERKEY" {
			hits2.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(validTorrent)
			return
		}
		once.Do(func() { close(inflight1) })
		select {
		case <-release1:
		case <-r.Context().Done():
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(validTorrent)
	}))
	defer trackerSrv.Close()

	addr := freeLoopbackAddr(t)
	one := 1
	cfg := &config.Config{
		Listen:    addr,
		PublicURL: "http://" + addr,
		DataDir:   dataDir,
		APIKey:    testAPIKey,
		LogLevel:  "error",
		Site: config.Site{
			Adapter:      "unit3d",
			BaseURL:      trackerSrv.URL,
			RSSKey:       "PLACEHOLDERKEY",
			UserAgent:    "test-agent/1",
			MinGap:       config.Duration(5 * time.Second),
			ReleaseGroup: "EXAMPLEGRP",
			FlagLabels:   "unknown",
			Categories:   []config.Category{{ID: 1, Name: "HD1080p"}},
			Types:        []config.SiteType{{Name: "HD1080p", Category: 5040}},
		},
		Feeds:    []config.Feed{{Name: "latest", ID: 1, Interval: config.Duration(30 * time.Minute)}},
		Torznab:  config.Torznab{Seeders: &one, Peers: &one},
		Download: config.Download{WaitMax: config.Duration(70 * time.Second), FetchTimeout: config.Duration(20 * time.Second)},
		Backup:   config.Backup{Keep: 1},
	}

	serveCtx, serveCancel := context.WithCancel(context.Background())
	defer serveCancel()
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- serve(serveCtx, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	}()
	waitHealthy(t, addr)

	// Start download 1 and hold it in flight.
	resp1 := make(chan int, 1)
	go func() {
		tr := &http.Transport{DisableKeepAlives: true}
		defer tr.CloseIdleConnections()
		res, err := (&http.Client{Transport: tr}).Get(fmt.Sprintf("http://%s/download/1?apikey=%s", addr, testAPIKey))
		if err != nil {
			resp1 <- 0
			return
		}
		_ = res.Body.Close()
		resp1 <- res.StatusCode
	}()
	<-inflight1

	// Start download 2 while download 1 holds the 5s min_gap gate.
	resp2 := make(chan int, 1)
	go func() {
		tr := &http.Transport{DisableKeepAlives: true}
		defer tr.CloseIdleConnections()
		res, err := (&http.Client{Transport: tr}).Get(fmt.Sprintf("http://%s/download/2?apikey=%s", addr, testAPIKey))
		if err != nil {
			resp2 <- 0
			return
		}
		_ = res.Body.Close()
		resp2 <- res.StatusCode
	}()
	time.Sleep(100 * time.Millisecond)

	// Trigger shutdown: download 2 (waiting at gate) must abort immediately without waiting 5s,
	// while download 1 finishes when released.
	serveCancel()
	select {
	case code := <-resp2:
		if code == http.StatusOK {
			t.Fatalf("gate-queued download returned 200 during shutdown")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("gate-queued download did not abort promptly at shutdown")
	}

	close(release1)
	if code := <-resp1; code != http.StatusOK {
		t.Fatalf("in-flight download code = %d, want 200", code)
	}
	if err := <-serveErr; err != nil {
		t.Fatalf("serve error = %v", err)
	}
	if hits2.Load() != 0 {
		t.Fatalf("gate waiter sent %d requests after shutdown started", hits2.Load())
	}
}

func TestCatalogueAdapterMatchSeriesTypePrecedence(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "rss2torznab.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	series := []store.Series{
		{TVDBID: 1001, Title: "Harbour Lights", SeriesType: "daily", TitlesFold: []string{" harbour lights "}},
		{TVDBID: 1003, TMDBID: 555, Title: "Still Water", SeriesType: "standard", TitlesFold: []string{" still water "}},
	}
	if _, err := st.ReplaceCatalogueUmbrellaAndTVDB(ctx, series, nil, time.Now().UTC(), nil); err != nil {
		t.Fatal(err)
	}
	cat := catalogue.New(st, "https://sonarr.example.invalid", "PLACEHOLDERKEY")
	if err := cat.Load(ctx); err != nil {
		t.Fatal(err)
	}

	ad := catalogueAdapter{cat}
	kHarbour := model.Keys{NameFold: " harbour lights "}
	tvdb1003, tvdb9999, tmdb555 := int64(1003), int64(9999), int64(555)

	if stype, title, ok := ad.MatchSeriesType(model.Release{TVDBID: &tvdb1003, TMDBID: &tmdb555}, kHarbour); !ok || stype != "standard" || title != "Still Water" {
		t.Fatalf("TVDB match = (%q, %q, %v), want (standard, Still Water, true)", stype, title, ok)
	}
	if stype, title, ok := ad.MatchSeriesType(model.Release{TMDBID: &tmdb555}, kHarbour); !ok || stype != "standard" || title != "Still Water" {
		t.Fatalf("TMDB match = (%q, %q, %v), want (standard, Still Water, true)", stype, title, ok)
	}
	if _, _, ok := ad.MatchSeriesType(model.Release{TVDBID: &tvdb9999, TMDBID: &tmdb555}, kHarbour); ok {
		t.Fatal("unknown TVDB id fell back to TMDB/name match")
	}
	if stype, title, ok := ad.MatchSeriesType(model.Release{}, kHarbour); !ok || stype != "daily" || title != "Harbour Lights" {
		t.Fatalf("name fallback = (%q, %q, %v), want (daily, Harbour Lights, true)", stype, title, ok)
	}
}
