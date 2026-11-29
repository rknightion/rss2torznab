package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type fakeBackuper struct{ fail bool }

func (f fakeBackuper) Backup(_ context.Context, dest string) error {
	if err := os.WriteFile(dest, []byte("partial"), 0o600); err != nil {
		return err
	}
	if f.fail {
		return errors.New("disk full")
	}
	return nil
}

func TestFailedBackupKeepsExistingSnapshots(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "rss2torznab-20261128.db")
	if err := os.WriteFile(old, []byte("good"), 0o600); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	now := time.Date(2026, 11, 29, 3, 0, 0, 0, time.UTC)
	if err := backupOnce(context.Background(), fakeBackuper{fail: true}, dir, 1, now, log); err == nil {
		t.Fatal("want the backup error")
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 || ents[0].Name() != filepath.Base(old) {
		var names []string
		for _, e := range ents {
			names = append(names, e.Name())
		}
		t.Fatalf("after a failed backup the directory holds %v, want only the old snapshot", names)
	}
	// The next attempt the same day retries and, on success, publishes and prunes.
	if err := backupOnce(context.Background(), fakeBackuper{}, dir, 1, now, log); err != nil {
		t.Fatal(err)
	}
	ents, _ = os.ReadDir(dir)
	if len(ents) != 1 || ents[0].Name() != "rss2torznab-20261129.db" {
		t.Fatalf("after a good backup: %v", ents)
	}
}
