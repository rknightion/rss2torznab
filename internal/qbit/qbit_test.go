package qbit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const hash = "0123456789abcdef0123456789abcdef01234567"

const title = "Some.Series.S2026E31.1080p.WEB.x264-GRP"

func TestPlan(t *testing.T) {
	job := Job{ReleaseID: 7, Title: title, Files: true}
	pack := job
	pack.Files = false
	for name, c := range map[string]struct {
		job         Job
		files, want []string
	}{
		"single file":   {job, []string{"Programme S01E02.mkv"}, []string{"r2t-7/" + title + ".mkv"}},
		"upper-case":    {job, []string{"Programme.MP4"}, []string{"r2t-7/" + title + ".MP4"}},
		"folder":        {job, []string{"P S01E02/P S01E02.mkv", "P S01E02/info.nfo"}, []string{"r2t-7/" + title + ".mkv", "r2t-7/info.nfo"}},
		"subtitles":     {job, []string{"P/a.mkv", "P/a.en.srt", "P/ab.srt"}, []string{"r2t-7/" + title + ".mkv", "r2t-7/" + title + ".en.srt", "r2t-7/ab.srt"}},
		"no root":       {job, []string{"a.mkv", "x/readme.txt"}, []string{"r2t-7/" + title + ".mkv", "r2t-7/x/readme.txt"}},
		"sample":        {job, []string{"P/a.mkv", "P/Sample/a-sample.mkv"}, []string{"r2t-7/" + title + ".mkv", "r2t-7/Sample/a-sample.mkv"}},
		"sampler":       {job, []string{"The Sampler.mkv"}, []string{"r2t-7/" + title + ".mkv"}},
		"two videos":    {job, []string{"P/a.mkv", "P/b.mkv"}, nil},
		"no video":      {job, []string{"P/a.iso"}, nil},
		"clash":         {job, []string{"P/a.mkv", "P/" + title + ".mkv.txt", "P/a.mkv.txt"}, nil},
		"pack":          {pack, []string{"P/a.mkv"}, nil},
		"already moved": {job, []string{"r2t-7/" + title + ".mkv"}, []string{"r2t-7/" + title + ".mkv"}},
	} {
		if got := plan(c.files, c.job); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

// fakeQB is a qBittorrent with one torrent.
type fakeQB struct {
	mu                sync.Mutex
	present           bool
	category          string
	name              string
	files             []string
	inactive          int            // its inactive-seeding limit; 0 is not reported
	limits            url.Values     // the last limits set
	lateBy            time.Duration  // how long a file rename takes to show
	refuse            map[string]int // renameFile calls to answer 409, by new path
	down              int            // renameFile calls to answer 500
	infoDown          int            // torrents/info calls to answer 500
	password          string         // when set, a session is needed
	expire            bool           // drop the session at the next call
	session           string
	logins, fileCalls int
	calls             []string
}

func (f *fakeQB) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/api/v2/")
	if f.down > 0 && path == "torrents/renameFile" {
		f.down--
		w.WriteHeader(500)
		return
	}
	if f.infoDown > 0 && path == "torrents/info" {
		f.infoDown--
		w.WriteHeader(500)
		return
	}
	if path == "auth/login" {
		f.logins++
		if r.FormValue("password") != f.password {
			_, _ = io.WriteString(w, "Fails.")
			return
		}
		f.session = fmt.Sprintf("s%d", f.logins)
		http.SetCookie(w, &http.Cookie{Name: "SID", Value: f.session, Path: "/"})
		return
	}
	if f.password != "" {
		if f.expire {
			f.expire, f.session = false, "gone"
		}
		if c, err := r.Cookie("SID"); err != nil || c.Value != f.session {
			w.WriteHeader(403)
			return
		}
	}
	f.calls = append(f.calls, path)
	if h := r.FormValue("hash") + r.FormValue("hashes"); h != hash {
		w.WriteHeader(404)
		return
	}
	switch path {
	case "torrents/info":
		out := []map[string]any{}
		if f.present {
			t := map[string]any{"name": f.name, "category": f.category, "ratio_limit": 1.5, "seeding_time_limit": 10080, "share_limit_action": "Remove", "share_limits_mode": "Default"}
			if f.inactive != 0 {
				t["inactive_seeding_time_limit"] = f.inactive
			}
			out = append(out, t)
		}
		_ = json.NewEncoder(w).Encode(out)
	case "torrents/files":
		out := []map[string]string{}
		for _, n := range f.files {
			out = append(out, map[string]string{"name": n})
		}
		_ = json.NewEncoder(w).Encode(out)
	case "torrents/setShareLimits":
		f.limits = r.PostForm
		f.inactive = -1
	case "torrents/rename":
		f.name = r.FormValue("name")
	case "torrents/renameFile":
		f.fileCalls++
		from, to := r.FormValue("oldPath"), r.FormValue("newPath")
		i := slices.Index(f.files, from)
		if f.refuse[to] > 0 || i < 0 {
			f.refuse[to]--
			w.WriteHeader(409)
			return
		}
		apply := func() { f.files[i] = to }
		if f.lateBy == 0 {
			apply()
			return
		}
		time.AfterFunc(f.lateBy, func() { f.mu.Lock(); apply(); f.mu.Unlock() })
	default:
		w.WriteHeader(404)
	}
}

func (f *fakeQB) set(fn func()) { f.mu.Lock(); defer f.mu.Unlock(); fn() }

type rig struct {
	*Renamer
	results chan string
}

func newRig(t *testing.T, f *fakeQB, pw string, keep bool) rig {
	t.Helper()
	if f.refuse == nil {
		f.refuse = map[string]int{}
	}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	o := Options{URL: srv.URL + "/"}
	if pw != "" {
		o.Username, o.Password = "u", pw
	}
	res := make(chan string, 8)
	r := NewRenamer(NewClient(o), "sonarr", keep, slog.New(slog.DiscardHandler), func(s string) { res <- s })
	r.timing = timing{fast: 5 * time.Millisecond, slow: 10 * time.Millisecond, fastFor: time.Second, deadline: 500 * time.Millisecond, resend: 40 * time.Millisecond}
	t.Cleanup(r.Close)
	return rig{r, res}
}

func (r rig) wait(t *testing.T, want string) {
	t.Helper()
	select {
	case got := <-r.results:
		if got != want {
			t.Fatalf("result %q, want %q", got, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no result")
	}
}

func job() Job { return Job{ReleaseID: 7, Infohash: hash, Title: title, Files: true} }

func newQB() *fakeQB {
	return &fakeQB{present: true, category: "sonarr", name: "Programme", files: []string{"P/a.mkv", "P/a.srt"}}
}

func (f *fakeQB) check(t *testing.T, name string, files ...string) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.name != name || !slices.Equal(f.files, files) {
		t.Fatalf("got %q %q", f.name, f.files)
	}
}

func TestRenamesAndReadsBack(t *testing.T) {
	f := newQB()
	r := newRig(t, f, "", false)
	r.Watch(job())
	r.wait(t, "renamed")
	f.check(t, title, "r2t-7/"+title+".mkv", "r2t-7/"+title+".srt")
	r.Watch(job())
	r.wait(t, "unchanged")
}

func TestPackChangesOnlyTheDisplayName(t *testing.T) {
	f := newQB()
	r := newRig(t, f, "", false)
	j := job()
	j.Files = false
	r.Watch(j)
	r.wait(t, "renamed")
	f.check(t, title, "P/a.mkv", "P/a.srt")
}

func TestTorrentAppearsLateAndFilesLater(t *testing.T) {
	f := newQB()
	files := f.files
	f.present, f.files = false, nil
	r := newRig(t, f, "", false)
	r.Watch(job())
	time.Sleep(50 * time.Millisecond)
	f.set(func() { f.present = true })
	time.Sleep(50 * time.Millisecond)
	f.check(t, "Programme") // an empty file list is not a torrent with no video
	f.set(func() { f.files = files })
	r.wait(t, "renamed")
	f.check(t, title, "r2t-7/"+title+".mkv", "r2t-7/"+title+".srt")
}

// The video has moved but its subtitle has not: the subtitle's target must not be forgotten.
func TestRefusedSubtitleIsRetried(t *testing.T) {
	f := newQB()
	f.refuse = map[string]int{"r2t-7/" + title + ".srt": 2}
	r := newRig(t, f, "", false)
	r.Watch(job())
	r.wait(t, "renamed")
	f.check(t, title, "r2t-7/"+title+".mkv", "r2t-7/"+title+".srt")
}

func TestLateRenameIsNotResentAndNotFailed(t *testing.T) {
	f := newQB()
	f.files = []string{"a.mkv"}
	f.lateBy = 30 * time.Millisecond
	r := newRig(t, f, "", false)
	r.Watch(job())
	r.wait(t, "renamed")
	if f.fileCalls != 1 {
		t.Errorf("%d rename calls, want 1", f.fileCalls)
	}
}

func TestRefusedForeverFailsAfterThreeSends(t *testing.T) {
	f := newQB()
	f.files = []string{"a.mkv"}
	f.refuse = map[string]int{"r2t-7/" + title + ".mkv": 99}
	r := newRig(t, f, "", false)
	r.Watch(job())
	r.wait(t, "failed")
	if f.fileCalls != maxSends {
		t.Errorf("%d rename calls, want %d", f.fileCalls, maxSends)
	}
}

func TestErrorsDoNotUseUpTheSends(t *testing.T) {
	f := newQB()
	f.down = 10
	r := newRig(t, f, "", false)
	r.Watch(job())
	r.wait(t, "renamed")
}

func TestOtherCategoryIsNeverTouched(t *testing.T) {
	f := newQB()
	f.category = "films"
	r := newRig(t, f, "", false)
	r.Watch(job())
	r.wait(t, "absent")
	f.check(t, "Programme", "P/a.mkv", "P/a.srt")
}

func TestLaterJobReplacesEarlier(t *testing.T) {
	f := newQB()
	f.present = false
	r := newRig(t, f, "", false)
	old := job()
	old.Title = "Old.Title"
	r.Watch(old)
	r.Watch(job())
	time.Sleep(30 * time.Millisecond)
	f.set(func() { f.present = true })
	r.wait(t, "renamed")
	f.check(t, title, "r2t-7/"+title+".mkv", "r2t-7/"+title+".srt")
	select {
	case got := <-r.results:
		t.Fatalf("replaced watch counted %q", got)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestCloseStopsWatches(t *testing.T) {
	f := newQB()
	f.present = false
	r := newRig(t, f, "", false)
	r.Watch(job())
	r.Close()
	r.Watch(job())
	f.set(func() { f.present = true })
	time.Sleep(50 * time.Millisecond)
	f.check(t, "Programme", "P/a.mkv", "P/a.srt")
	if len(r.results) != 0 {
		t.Fatal("a closed watch was counted")
	}
}

func TestSignsInAndAgainWhenTheSessionExpires(t *testing.T) {
	f := newQB()
	f.password = "pw"
	r := newRig(t, f, "pw", false)
	r.Watch(job())
	r.wait(t, "renamed")
	f.set(func() { f.expire, f.name = true, "Programme" })
	r.Watch(job())
	r.wait(t, "renamed")
	if f.logins != 2 {
		t.Errorf("%d sign-ins, want 2", f.logins)
	}
}

// A finished watch must leave active before reporting its result, so a Watch triggered by that
// result is never dropped as an active duplicate.
func TestRewatchOnResultStartsNewWatch(t *testing.T) {
	f := newQB()
	r := newRig(t, f, "", false)
	orig := r.count
	var rewatched atomic.Bool
	r.count = func(s string) {
		orig(s)
		if rewatched.CompareAndSwap(false, true) {
			f.set(func() { f.name = "Programme" })
			r.Watch(job())
		}
	}
	r.Watch(job())
	r.wait(t, "renamed")
	r.wait(t, "renamed")
}

// qBittorrent bans an address after a few failed sign-ins, so a wrong password is tried once.
func TestWrongPasswordIsTriedOnce(t *testing.T) {
	f := newQB()
	f.password = "pw"
	r := newRig(t, f, "wrong", false)
	r.Watch(job())
	other := job()
	other.Infohash = strings.Repeat("a", 40)
	r.Watch(other)
	r.wait(t, "absent")
	r.wait(t, "absent")
	if f.logins != 1 {
		t.Errorf("%d sign-ins, want 1", f.logins)
	}
}

// The client talks to the configured address only.
func TestFollowsNoRedirect(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("followed a redirect") }))
	defer other.Close()
	srv := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusFound))
	defer srv.Close()
	if _, _, err := NewClient(Options{URL: srv.URL}).Torrent(t.Context(), hash); err == nil {
		t.Fatal("a redirect was taken as an answer")
	}
}

// An error must not show where qBittorrent is or what was asked.
func TestErrorsHideTheURL(t *testing.T) {
	_, _, err := NewClient(Options{URL: "http://127.0.0.1:1/hidden"}).Torrent(t.Context(), hash)
	if err == nil || strings.Contains(err.Error(), "hidden") || strings.Contains(err.Error(), hash) {
		t.Fatal(err)
	}
}

// The same download again, while its subtitle is still to move, keeps the targets already worked out.
func TestRepeatedJobKeepsItsPlan(t *testing.T) {
	f := newQB()
	f.refuse = map[string]int{"r2t-7/" + title + ".srt": 2}
	r := newRig(t, f, "", false)
	r.Watch(job())
	time.Sleep(30 * time.Millisecond)
	f.check(t, title, "r2t-7/"+title+".mkv", "P/a.srt")
	r.Watch(job())
	r.wait(t, "renamed")
	f.check(t, title, "r2t-7/"+title+".mkv", "r2t-7/"+title+".srt")
}

func TestKeepSeedingLiftsOnlyTheInactiveLimit(t *testing.T) {
	f := newQB()
	f.inactive = -2
	r := newRig(t, f, "", true)
	j := job()
	j.Title = "" // a download that renames nothing is kept seeding too
	r.Watch(j)
	r.wait(t, "renamed")
	f.check(t, "Programme", "P/a.mkv", "P/a.srt")
	want := url.Values{"hashes": {hash}, "ratioLimit": {"1.5"}, "seedingTimeLimit": {"10080"}, "inactiveSeedingTimeLimit": {"-1"}, "shareLimitAction": {"Remove"}, "shareLimitsMode": {"Default"}}
	if f.limits.Encode() != want.Encode() {
		t.Fatalf("limits %v, want %v", f.limits, want)
	}
}

func TestLimitsAreLeftAlone(t *testing.T) {
	for name, c := range map[string]struct {
		inactive int
		keep     bool
	}{"off": {-2, false}, "own limit": {30, true}, "none": {-1, true}, "not reported": {0, true}} {
		f := newQB()
		f.inactive = c.inactive
		r := newRig(t, f, "", c.keep)
		r.Watch(job())
		r.wait(t, "renamed")
		if f.limits != nil {
			t.Errorf("%s: limits set to %v", name, f.limits)
		}
	}
}

func TestNothingToDoStartsNoWatch(t *testing.T) {
	f := newQB()
	r := newRig(t, f, "", false)
	j := job()
	j.Title = ""
	r.Watch(j)
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.active) != 0 {
		t.Fatal("a watch was started")
	}
}

func TestRenamerFailedAt(t *testing.T) {
	var nilRenamer *Renamer
	if !nilRenamer.FailedAt().IsZero() {
		t.Fatal("nil renamer reported FailedAt")
	}

	f := newQB()
	r := newRig(t, f, "", false)
	clock := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return clock }

	if !r.FailedAt().IsZero() {
		t.Fatalf("initial FailedAt = %v, want zero", r.FailedAt())
	}

	// Absent with no qBittorrent error does not raise an alert.
	f.set(func() { f.present = false })
	r.Watch(job())
	r.wait(t, "absent")
	if !r.FailedAt().IsZero() {
		t.Fatalf("absent without error set FailedAt = %v", r.FailedAt())
	}

	// Absent after an earlier transient error that later cleared cleanly does not raise an alert.
	f.set(func() { f.infoDown = 1 })
	r.Watch(job())
	r.wait(t, "absent")
	if !r.FailedAt().IsZero() {
		t.Fatalf("absent after transient error set FailedAt = %v", r.FailedAt())
	}

	// Absent because qBittorrent could not be read raises an alert.
	clock = clock.Add(time.Minute)
	f.set(func() { f.infoDown = 1000 })
	r.Watch(job())
	r.wait(t, "absent")
	if !r.FailedAt().Equal(clock) {
		t.Fatalf("absent with read error FailedAt = %v, want %v", r.FailedAt(), clock)
	}

	// Absent with no error does not clear an existing alert.
	f.set(func() { f.infoDown = 0; f.present = false })
	r.Watch(job())
	r.wait(t, "absent")
	if !r.FailedAt().Equal(clock) {
		t.Fatalf("absent without error cleared FailedAt to %v", r.FailedAt())
	}

	// A later renamed watch clears the alert.
	f.set(func() { f.present = true })
	r.Watch(job())
	r.wait(t, "renamed")
	if !r.FailedAt().IsZero() {
		t.Fatalf("renamed did not clear FailedAt: %v", r.FailedAt())
	}

	// A failed watch raises the alert, and a later unchanged watch clears it.
	clock = clock.Add(time.Minute)
	f.set(func() {
		f.name = "Programme"
		f.files = []string{"a.mkv"}
		f.refuse = map[string]int{"r2t-7/" + title + ".mkv": 99}
	})
	r.Watch(job())
	r.wait(t, "failed")
	if !r.FailedAt().Equal(clock) {
		t.Fatalf("failed FailedAt = %v, want %v", r.FailedAt(), clock)
	}

	f.set(func() {
		f.refuse = map[string]int{}
		f.name = title
		f.files = []string{"r2t-7/" + title + ".mkv"}
	})
	r.Watch(job())
	r.wait(t, "unchanged")
	if !r.FailedAt().IsZero() {
		t.Fatalf("unchanged did not clear FailedAt: %v", r.FailedAt())
	}
}

func TestLogTitleStripsControlChars(t *testing.T) {
	f := newQB()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)

	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	res := make(chan string, 1)
	r := NewRenamer(NewClient(Options{URL: srv.URL + "/"}), "sonarr", false, log, func(s string) { res <- s })
	r.timing = timing{fast: 5 * time.Millisecond, slow: 10 * time.Millisecond, fastFor: time.Second, deadline: 500 * time.Millisecond, resend: 40 * time.Millisecond}
	t.Cleanup(r.Close)

	dirty := "Some.Series\r\nFAKE\x00\x1b"
	r.Watch(Job{ReleaseID: 7, Infohash: hash, Title: dirty, Files: true})
	select {
	case got := <-res:
		if got != "renamed" {
			t.Fatalf("result %q, want renamed", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no result")
	}
	f.check(t, dirty, "r2t-7/"+dirty+".mkv", "r2t-7/"+dirty+".srt")

	line := buf.String()
	if strings.Contains(line, `\r`) || strings.Contains(line, `\n`) || strings.Contains(line, `\x00`) || strings.Contains(line, `\x1b`) {
		t.Fatalf("logged line retained control chars: %s", line)
	}
	if !strings.Contains(line, "title=Some.SeriesFAKE") {
		t.Fatalf("logged line = %q, want sanitised title", line)
	}
}
