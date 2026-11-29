package tracker_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rknightion/rss2torznab/internal/ratelimit"
	"github.com/rknightion/rss2torznab/internal/testutil"
	"github.com/rknightion/rss2torznab/internal/tracker"
)

var t0 = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

const secret = "PLACEHOLDERKEY"

type rig struct {
	clk   *testutil.FakeClock
	store *testutil.MemGateStore
	gate  *ratelimit.Gate
	cl    *tracker.Client
}

func newRig(t *testing.T, gap time.Duration, last time.Time) *rig {
	t.Helper()
	r := &rig{clk: testutil.NewFakeClock(t0), store: &testutil.MemGateStore{}}
	r.store.Set(ratelimit.GateState{LastRequestAt: last})
	g, err := ratelimit.New(context.Background(), gap, r.clk, r.store, "fp", ratelimit.WithRand(func() float64 { return 0 }))
	if err != nil {
		t.Fatal(err)
	}
	r.gate = g
	r.cl = tracker.NewClient(g, tracker.Options{UserAgent: "test-agent/1", FetchTimeout: 2 * time.Second, PollTimeout: 200 * time.Millisecond, Clock: r.clk})
	return r
}

func acceptXML(b []byte) error {
	if !bytes.HasPrefix(b, []byte("<?xml")) {
		return errors.New("not xml")
	}
	return nil
}

func TestClassificationAndGateEffects(t *testing.T) {
	const xmlBody = "<?xml version=\"1.0\"?><rss/>"
	cases := []struct {
		name        string
		purpose     tracker.Purpose
		status      int
		header      map[string]string
		body        string
		want        tracker.Class
		blocked     time.Duration // expected block length, 0 for none
		wantLatched bool
	}{
		{name: "ok feed", purpose: tracker.PurposePoll, status: 200, body: xmlBody, want: tracker.ClassOK},
		{name: "html 200 is a block page", purpose: tracker.PurposePoll, status: 200, body: "<html>maintenance</html>", want: tracker.ClassBlockPage, blocked: 30 * time.Minute},
		{name: "empty 200 rejected", purpose: tracker.PurposePoll, status: 200, body: "", want: tracker.ClassBlockPage, blocked: 30 * time.Minute},
		{name: "302 is a block page", purpose: tracker.PurposePoll, status: 302, header: map[string]string{"Location": "/login"}, want: tracker.ClassBlockPage, blocked: 30 * time.Minute},
		{name: "cloudflare 403 with cf-mitigated", purpose: tracker.PurposePoll, status: 403, header: map[string]string{"Server": "cloudflare", "Cf-Mitigated": "challenge"}, want: tracker.ClassChallenge, blocked: 30 * time.Minute},
		{name: "cloudflare 403 attention required", purpose: tracker.PurposeDownload, status: 403, header: map[string]string{"Server": "cloudflare"}, body: "<title>Attention Required! | Cloudflare</title>", want: tracker.ClassChallenge, blocked: 30 * time.Minute},
		{name: "cloudflare 503 cf-chl", purpose: tracker.PurposePoll, status: 503, header: map[string]string{"Server": "cloudflare"}, body: "<script>window._cf_chl_opt</script> cf-chl", want: tracker.ClassChallenge, blocked: 30 * time.Minute},
		{name: "cloudflare 403 error 1020", purpose: tracker.PurposePoll, status: 403, header: map[string]string{"Server": "cloudflare"}, body: "error code: 1020", want: tracker.ClassChallenge, blocked: 30 * time.Minute},
		{name: "cloudflare 429 challenge-platform", purpose: tracker.PurposePoll, status: 429, header: map[string]string{"Server": "cloudflare", "Retry-After": "7200"}, body: "/cdn-cgi/challenge-platform/", want: tracker.ClassChallenge, blocked: 30 * time.Minute},
		{name: "cloudflare 403 with no marker is another 4xx", purpose: tracker.PurposePoll, status: 403, header: map[string]string{"Server": "cloudflare"}, body: "denied", want: tracker.ClassError, blocked: 30 * time.Minute},
		{name: "marker without cloudflare server header is auth failure", purpose: tracker.PurposePoll, status: 403, body: "cf-chl", want: tracker.ClassAuthFailed, wantLatched: true},
		{name: "plain 403", purpose: tracker.PurposePoll, status: 403, want: tracker.ClassAuthFailed, wantLatched: true},
		{name: "401", purpose: tracker.PurposeDownload, status: 401, want: tracker.ClassAuthFailed, wantLatched: true},
		{name: "feed 404 is auth failed", purpose: tracker.PurposePoll, status: 404, want: tracker.ClassAuthFailed, wantLatched: true},
		{name: "feed 410 is auth failed", purpose: tracker.PurposePoll, status: 410, want: tracker.ClassAuthFailed, wantLatched: true},
		{name: "download 404 is gone", purpose: tracker.PurposeDownload, status: 404, want: tracker.ClassGone},
		{name: "download 410 is gone", purpose: tracker.PurposeDownload, status: 410, want: tracker.ClassGone},
		{name: "429 seconds", purpose: tracker.PurposeDownload, status: 429, header: map[string]string{"Retry-After": "3600"}, want: tracker.ClassRateLimited, blocked: time.Hour},
		{name: "429 http date", purpose: tracker.PurposePoll, status: 429, header: map[string]string{"Retry-After": t0.Add(2 * time.Hour).Format(http.TimeFormat)}, want: tracker.ClassRateLimited, blocked: 2 * time.Hour},
		{name: "429 without Retry-After", purpose: tracker.PurposePoll, status: 429, want: tracker.ClassRateLimited, blocked: time.Hour},
		{name: "429 with junk Retry-After", purpose: tracker.PurposePoll, status: 429, header: map[string]string{"Retry-After": "soon"}, want: tracker.ClassRateLimited, blocked: time.Hour},
		{name: "other 4xx", purpose: tracker.PurposePoll, status: 418, want: tracker.ClassError, blocked: 30 * time.Minute},
		{name: "500 is transient", purpose: tracker.PurposePoll, status: 500, want: tracker.ClassTransient},
		{name: "plain 503 is transient", purpose: tracker.PurposeDownload, status: 503, want: tracker.ClassTransient},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				for k, v := range c.header {
					w.Header().Set(k, v)
				}
				w.WriteHeader(c.status)
				_, _ = w.Write([]byte(c.body))
			}))
			defer srv.Close()
			r := newRig(t, 0, time.Time{})
			// The rig draws 0, so the first backoff is the full d of 30 minutes.
			resp, err := r.cl.Do(context.Background(), c.purpose, srv.URL+"/x/"+secret, 0, acceptXML)
			if err != nil {
				t.Fatalf("Do: %v", err)
			}
			if resp.Class != c.want {
				t.Fatalf("class = %s, want %s", resp.Class, c.want)
			}
			if resp.Status != c.status {
				t.Errorf("status = %d, want %d", resp.Status, c.status)
			}
			st := r.gate.State()
			if c.blocked == 0 {
				if !st.BlockedUntil.IsZero() && st.BlockedUntil.After(t0) {
					t.Errorf("gate blocked until %s, want unblocked", st.BlockedUntil)
				}
			} else if want := t0.Add(c.blocked); !st.BlockedUntil.Equal(want) {
				t.Errorf("blocked until %s, want %s", st.BlockedUntil, want)
			}
			if st.AuthFailed != c.wantLatched {
				t.Errorf("auth latch = %v, want %v", st.AuthFailed, c.wantLatched)
			}
			// Blocking classes block every purpose.
			if c.blocked > 0 {
				other := tracker.PurposeDownload
				if c.purpose == tracker.PurposeDownload {
					other = tracker.PurposePoll
				}
				var eb *tracker.ErrBlocked
				if _, err := r.cl.Do(context.Background(), other, srv.URL, 0, nil); !errors.As(err, &eb) {
					t.Errorf("other purpose after a block: err = %v, want ErrBlocked", err)
				}
				if hits.Load() != 1 {
					t.Errorf("server saw %d requests, want 1", hits.Load())
				}
			}
		})
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	}))
	defer srv.Close()
	r := newRig(t, 0, time.Time{})
	resp, err := r.cl.Do(context.Background(), tracker.PurposePoll, srv.URL, 0, nil)
	if err != nil || resp.Class != tracker.ClassBlockPage || resp.Status != http.StatusFound {
		t.Fatalf("resp = %+v, err = %v", resp, err)
	}
	if hits.Load() != 1 {
		t.Fatalf("server saw %d requests, want exactly 1", hits.Load())
	}
}

func TestSuccessResetsFailureCount(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("<?xml?>")) }))
	defer srv.Close()
	r := newRig(t, 0, time.Time{})
	r.gate.Fail(context.Background(), "x")
	r.clk.Advance(time.Hour)
	if _, err := r.cl.Do(context.Background(), tracker.PurposePoll, srv.URL, 0, acceptXML); err != nil {
		t.Fatal(err)
	}
	if got := r.gate.State().Failures; got != 0 {
		t.Fatalf("Failures = %d after an ok reply", got)
	}
}

func TestTransientFailuresDoNotBlock(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select { // longer than the 200 ms poll timeout in the rig
		case <-r.Context().Done():
		case <-time.After(time.Second):
		}
	}))
	r := newRig(t, 0, time.Time{})
	resp, err := r.cl.Do(context.Background(), tracker.PurposePoll, srv.URL+"/"+secret, 0, nil)
	if err != nil || resp.Class != tracker.ClassTransient {
		t.Fatalf("timeout: resp = %+v, err = %v", resp, err)
	}
	srv.CloseClientConnections()
	srv.Close()
	resp, err = r.cl.Do(context.Background(), tracker.PurposeDownload, srv.URL+"/"+secret, 0, nil)
	if err != nil || resp.Class != tracker.ClassTransient {
		t.Fatalf("connection refused: resp = %+v, err = %v", resp, err)
	}
	if st := r.gate.State(); st.BlockedUntil.After(t0) || st.Failures != 0 {
		t.Fatalf("transient failures changed the gate: %+v", st)
	}
}

func TestBodyCap(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(bytes.Repeat([]byte("a"), tracker.PollBodyCap+1))
	}))
	defer srv.Close()
	r := newRig(t, 0, time.Time{})
	resp, err := r.cl.Do(context.Background(), tracker.PurposePoll, srv.URL, 0, nil)
	if err != nil || resp.Class != tracker.ClassBlockPage {
		t.Fatalf("oversize poll body: resp class %s, err %v", resp.Class, err)
	}
	if len(resp.Body) > tracker.PollBodyCap {
		t.Fatalf("body of %d bytes returned, cap is %d", len(resp.Body), tracker.PollBodyCap)
	}
}

func TestUserAgentSentAndNoCookies(t *testing.T) {
	var agents []string
	var cookies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		agents = append(agents, r.UserAgent())
		cookies = append(cookies, r.Header.Get("Cookie"))
		http.SetCookie(w, &http.Cookie{Name: "session", Value: "abc"})
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	r := newRig(t, 0, time.Time{})
	for range 2 {
		if _, err := r.cl.Do(context.Background(), tracker.PurposePoll, srv.URL, 0, nil); err != nil {
			t.Fatal(err)
		}
	}
	if len(agents) != 2 {
		t.Fatalf("server saw %d requests, want 2", len(agents))
	}
	for i := range agents {
		if agents[i] != "test-agent/1" || cookies[i] != "" {
			t.Errorf("request %d: agent %q cookie %q", i, agents[i], cookies[i])
		}
	}
}

func TestGateRefusalsBecomeTypedErrorsWithoutSending(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer srv.Close()
	url := srv.URL + "/torrent/download/1." + secret

	t.Run("blocked", func(t *testing.T) {
		r := newRig(t, 0, time.Time{})
		until := r.gate.RateLimited(context.Background(), time.Hour)
		var e *tracker.ErrBlocked
		_, err := r.cl.Do(context.Background(), tracker.PurposeDownload, url, 0, nil)
		if !errors.As(err, &e) || !e.Until.Equal(until) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("auth failed", func(t *testing.T) {
		r := newRig(t, 0, time.Time{})
		r.gate.AuthFail(context.Background())
		var e *tracker.ErrAuthFailed
		if _, err := r.cl.Do(context.Background(), tracker.PurposePoll, url, 0, nil); !errors.As(err, &e) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("wait too long", func(t *testing.T) {
		r := newRig(t, 10*time.Second, t0)
		var e *tracker.ErrWaitTooLong
		_, err := r.cl.Do(context.Background(), tracker.PurposeDownload, url, 5*time.Second, nil)
		if !errors.As(err, &e) || !e.ExpectedStart.Equal(t0.Add(10*time.Second)) {
			t.Fatalf("err = %v", err)
		}
		if err != nil && strings.Contains(err.Error(), secret) {
			t.Fatal("error contains the key")
		}
	})
	t.Run("context cancelled while queued", func(t *testing.T) {
		r := newRig(t, 10*time.Second, t0)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, err := r.cl.Do(ctx, tracker.PurposePoll, url, 0, nil)
			done <- err
		}()
		r.clk.WaitForWaiters(t, 1)
		cancel()
		err := <-done
		if !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), secret) {
			t.Fatalf("err = %v", err)
		}
	})
	if hits.Load() != 0 {
		t.Fatalf("a refused request reached the server %d times", hits.Load())
	}
}

func TestLogLineHasNoURL(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(old)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	r := newRig(t, 0, time.Time{})
	if _, err := r.cl.Do(context.Background(), tracker.PurposePoll, srv.URL+"/rss/7."+secret, 0, nil); err != nil {
		t.Fatal(err)
	}
	srv.Close()
	if _, err := r.cl.Do(context.Background(), tracker.PurposeDownload, srv.URL+"/rss/7."+secret, 0, nil); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{"purpose=poll", "purpose=download", "class=transient", "status=500", "duration="} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q:\n%s", want, out)
		}
	}
	for _, bad := range []string{secret, "/rss/", srv.URL, "127.0.0.1"} {
		if strings.Contains(out, bad) {
			t.Errorf("log contains %q:\n%s", bad, out)
		}
	}
}

// Only the packages that serve or call HTTP on purpose may import net/http.
func TestOnlyAllowedPackagesImportNetHTTP(t *testing.T) {
	cmd := exec.Command("go", "list", "-f", "{{.ImportPath}} {{join .Imports \" \"}}", "./...") // #nosec G204 -- fixed arguments
	cmd.Dir = "../.."
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Skipf("go list unavailable: %v\n%s", err, out)
	}
	const mod = "github.com/rknightion/rss2torznab/"
	allowed := map[string]bool{
		mod + "internal/tracker": true, mod + "internal/torznab": true, mod + "internal/catalogue": true,
		mod + "internal/telemetry": true, mod + "cmd/rss2torznab": true,
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || allowed[f[0]] {
			continue
		}
		for _, imp := range f[1:] {
			if imp == "net/http" || strings.HasPrefix(imp, "net/http/") {
				t.Errorf("%s imports %s; only the tracker, torznab, catalogue, telemetry and the command may", f[0], imp)
			}
		}
	}
}

func TestStatusWithUnreadableBodyStillCounts(t *testing.T) {
	cases := []struct {
		name    string
		purpose tracker.Purpose
		status  int
		header  map[string]string
		want    tracker.Class
		blocked time.Duration
		latched bool
	}{
		{name: "429 with Retry-After", purpose: tracker.PurposePoll, status: 429, header: map[string]string{"Retry-After": "3600"}, want: tracker.ClassRateLimited, blocked: time.Hour},
		{name: "403", purpose: tracker.PurposePoll, status: 403, want: tracker.ClassAuthFailed, latched: true},
		{name: "cloudflare challenge", purpose: tracker.PurposePoll, status: 403, header: map[string]string{"Server": "cloudflare", "Cf-Mitigated": "challenge"}, want: tracker.ClassChallenge, blocked: 30 * time.Minute},
		{name: "feed 404", purpose: tracker.PurposePoll, status: 404, want: tracker.ClassAuthFailed, latched: true},
		{name: "download 410", purpose: tracker.PurposeDownload, status: 410, want: tracker.ClassGone},
		{name: "302", purpose: tracker.PurposePoll, status: 302, header: map[string]string{"Location": "/login"}, want: tracker.ClassBlockPage, blocked: 30 * time.Minute},
		{name: "200 stays transient", purpose: tracker.PurposePoll, status: 200, want: tracker.ClassTransient},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				for k, v := range c.header {
					w.Header().Set(k, v)
				}
				w.Header().Set("Content-Length", "100") // promise more than is sent, then hang up
				w.WriteHeader(c.status)
				_, _ = w.Write([]byte("partial"))
			}))
			defer srv.Close()
			r := newRig(t, 0, time.Time{})
			resp, err := r.cl.Do(context.Background(), c.purpose, srv.URL+"/x/"+secret, 0, acceptXML)
			if err != nil {
				t.Fatalf("Do: %v", err)
			}
			if resp.Class != c.want {
				t.Fatalf("class = %s, want %s", resp.Class, c.want)
			}
			st := r.gate.State()
			if c.blocked == 0 {
				if st.BlockedUntil.After(t0) {
					t.Errorf("gate blocked until %s, want unblocked", st.BlockedUntil)
				}
			} else if want := t0.Add(c.blocked); !st.BlockedUntil.Equal(want) {
				t.Errorf("blocked until %s, want %s", st.BlockedUntil, want)
			}
			if st.AuthFailed != c.latched {
				t.Errorf("auth latch = %v, want %v", st.AuthFailed, c.latched)
			}
		})
	}
}

// net/http resends a GET once, at once, when a reused connection is closed without a reply. That
// resend would skip the gate, so the client must not reuse connections.
func TestNoTransportReplayOutsideTheGate(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 2 {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close() // read the request, close without replying
			}
			return
		}
		_, _ = w.Write([]byte("<?xml version=\"1.0\"?><rss/>"))
	}))
	defer srv.Close()
	r := newRig(t, 0, time.Time{})
	for range 2 {
		if _, err := r.cl.Do(context.Background(), tracker.PurposePoll, srv.URL+"/x", 0, acceptXML); err != nil {
			t.Fatalf("Do: %v", err)
		}
	}
	if got, passes := int(hits.Load()), r.store.Saves; got != passes {
		t.Fatalf("server saw %d requests for %d gate passes", got, passes)
	}
}
