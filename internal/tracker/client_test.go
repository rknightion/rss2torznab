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

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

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
		{name: "feed 401", purpose: tracker.PurposePoll, status: 401, want: tracker.ClassAuthFailed, wantLatched: true},
		{name: "download 401 is refused", purpose: tracker.PurposeDownload, status: 401, want: tracker.ClassRefused},
		{name: "download 403 is refused", purpose: tracker.PurposeDownload, status: 403, want: tracker.ClassRefused},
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
		// Calls the configured qBittorrent and nothing else: it follows no redirect.
		mod + "internal/qbit": true,
		// Serves only: TestInterfaceOnlyServesHTTP in the package refuses every client-side name.
		mod + "internal/webui": true,
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || allowed[f[0]] {
			continue
		}
		for _, imp := range f[1:] {
			if imp == "net/http" || strings.HasPrefix(imp, "net/http/") {
				t.Errorf("%s imports %s; only the tracker, torznab, catalogue, qbit, telemetry, webui and the command may", f[0], imp)
			}
		}
	}
}

// A refused download never latches the gate: polling goes on. Several different refusals in a row
// back the gate off; the same one repeated does not, and a good download starts the count again.
func TestRefusedDownloads(t *testing.T) {
	status := http.StatusForbidden
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte("<?xml"))
	}))
	defer srv.Close()
	r := newRig(t, 0, time.Time{})
	get := func(p tracker.Purpose, path string, code int, want tracker.Class) {
		t.Helper()
		status = code
		resp, err := r.cl.Do(context.Background(), p, srv.URL+path, 0, acceptXML)
		if err != nil || resp.Class != want {
			t.Fatalf("%s: %s %v, want %s", path, resp.Class, err, want)
		}
	}
	for range 5 {
		get(tracker.PurposeDownload, "/a", 403, tracker.ClassRefused)
	}
	get(tracker.PurposePoll, "/feed", 200, tracker.ClassOK)
	get(tracker.PurposeDownload, "/b", 401, tracker.ClassRefused)
	get(tracker.PurposeDownload, "/good", 200, tracker.ClassOK)
	get(tracker.PurposeDownload, "/c", 403, tracker.ClassRefused)
	get(tracker.PurposeDownload, "/d", 403, tracker.ClassRefused)
	if st := r.gate.State(); st.AuthFailed || st.BlockedUntil.After(t0) {
		t.Fatalf("blocked too early: %+v", st)
	}
	get(tracker.PurposeDownload, "/e", 403, tracker.ClassRefused)
	if st := r.gate.State(); st.AuthFailed || !st.BlockedUntil.Equal(t0.Add(30*time.Minute)) {
		t.Fatalf("three different refusals: %+v, want a 30 minute block and no latch", st)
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

// The tracker URL carries the RSS key and the site must see a plain feed reader, so the spans of a
// tracker request record neither the URL nor the key, and no trace context reaches the site.
func TestSpansKeepTheURLAndTraceContextFromTheSite(t *testing.T) {
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	prevTP, prevProp := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() { otel.SetTracerProvider(prevTP); otel.SetTextMapPropagator(prevProp) })

	var headers http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers = r.Header.Clone()
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	r := newRig(t, time.Second, time.Time{})
	ctx, parent := tp.Tracer("test").Start(context.Background(), "parent")
	if _, err := r.cl.Do(ctx, tracker.PurposePoll, srv.URL+"/rss/1."+secret+"?passkey="+secret, 0, nil); err != nil {
		t.Fatal(err)
	}
	parent.End()

	for _, h := range []string{"Traceparent", "Tracestate", "Baggage"} {
		if v := headers.Get(h); v != "" {
			t.Errorf("site received %s: %q", h, v)
		}
	}
	names := map[string]sdktrace.ReadOnlySpan{}
	for _, s := range rec.Ended() {
		names[s.Name()] = s
		if strings.Contains(s.Status().Description, secret) {
			t.Errorf("span %q status carries the key", s.Name())
		}
		for _, a := range s.Attributes() {
			if strings.Contains(a.Value.String(), secret) || strings.Contains(a.Value.String(), "/rss/") {
				t.Errorf("span %q attribute %s = %q carries the URL", s.Name(), a.Key, a.Value.String())
			}
		}
	}
	for _, want := range []string{"rss2torznab.tracker.request", "rss2torznab.gate.acquire", "GET"} {
		if _, ok := names[want]; !ok {
			t.Errorf("no %q span; got %v", want, keys(names))
		}
	}
	if s, ok := names["GET"]; ok && s.Status().Code != codes.Error {
		t.Errorf("GET span status = %v, want Error for a 503", s.Status().Code)
	}
	if s, ok := names["rss2torznab.tracker.request"]; ok && s.Parent().SpanID() != parent.SpanContext().SpanID() {
		t.Error("tracker span is not a child of the caller's span")
	}
}

func keys(m map[string]sdktrace.ReadOnlySpan) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestWithGateContext(t *testing.T) {
	t.Run("cancelling gate context aborts gate wait without sending", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		// Seed a recent request so the next request has to wait at the gate.
		r := newRig(t, 10*time.Second, t0)
		gateCtx, cancelGate := context.WithCancel(context.Background())
		errc := make(chan error, 1)
		go func() {
			_, err := r.cl.Do(tracker.WithGateContext(context.Background(), gateCtx), tracker.PurposeDownload, srv.URL+"/torrent/download/1."+secret, 30*time.Second, nil)
			errc <- err
		}()
		r.clk.WaitForWaiters(t, 1)
		cancelGate()

		select {
		case err := <-errc:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("Do = %v, want context.Canceled", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("Do did not abort when gate context was cancelled")
		}
		if hits.Load() != 0 {
			t.Fatalf("hits = %d, want 0", hits.Load())
		}
	})

	t.Run("cancelling gate context after leaving the gate does not abort in-flight fetch", func(t *testing.T) {
		inflight, release := make(chan struct{}), make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(inflight)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			_, _ = w.Write([]byte("<?xml version=\"1.0\"?><rss/>"))
		}))
		defer srv.Close()

		r := newRig(t, 10*time.Second, time.Time{})
		gateCtx, cancelGate := context.WithCancel(context.Background())
		type result struct {
			resp tracker.Response
			err  error
		}
		out := make(chan result, 1)
		go func() {
			resp, err := r.cl.Do(tracker.WithGateContext(context.Background(), gateCtx), tracker.PurposeDownload, srv.URL+"/torrent/download/1."+secret, 30*time.Second, acceptXML)
			out <- result{resp, err}
		}()

		<-inflight
		cancelGate()
		// Even if the clock is not advanced and gateCtx is cancelled, the in-flight request completes.
		close(release)
		res := <-out
		if res.err != nil || res.resp.Class != tracker.ClassOK {
			t.Fatalf("Do = (%+v, %v), want ClassOK", res.resp, res.err)
		}
	})
}
