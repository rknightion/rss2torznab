package tracker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	neturl "net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	otelsemconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/rknightion/rss2torznab/internal/ratelimit"
	"github.com/rknightion/rss2torznab/internal/telemetry/semconv"
)

// Body caps and default timeouts.
const (
	PollBodyCap     = 5 << 20
	DownloadBodyCap = 10 << 20

	DefaultPollTimeout  = 30 * time.Second
	DefaultFetchTimeout = 20 * time.Second

	// maxRefused is how many different downloads may be refused in a row before the gate backs off.
	maxRefused = 3
)

// Options configure a Client.
type Options struct {
	UserAgent    string
	FetchTimeout time.Duration // download timeout; DefaultFetchTimeout if zero
	PollTimeout  time.Duration // feed timeout; DefaultPollTimeout if zero
	Clock        ratelimit.Clock
	// HTTPClient replaces the default client in tests. It must not follow redirects.
	HTTPClient *http.Client
}

// Client is the only HTTP client for the site. Every request goes through the gate.
type Client struct {
	tracer   trace.Tracer
	reqs     metric.Int64Counter
	reqDur   metric.Float64Histogram
	gateWait metric.Float64Histogram
	gate     *ratelimit.Gate
	hc       *http.Client
	clk      ratelimit.Clock
	ua       string
	poll     time.Duration
	dl       time.Duration

	mu      sync.Mutex
	refused map[string]bool // URLs of the downloads refused since the last good one; in memory, never logged
}

// NewClient builds a Client. It sends no cookies and never follows a redirect.
func NewClient(g *ratelimit.Gate, o Options) *Client {
	c := &Client{gate: g, hc: o.HTTPClient, clk: o.Clock, ua: o.UserAgent, poll: o.PollTimeout, dl: o.FetchTimeout, refused: map[string]bool{}}
	m := otel.Meter("github.com/rknightion/rss2torznab/internal/tracker")
	c.tracer = otel.Tracer("github.com/rknightion/rss2torznab/internal/tracker")
	// Instrument creation only fails on an invalid name, which these are not.
	c.reqs, _ = m.Int64Counter(semconv.TrackerRequestsName, metric.WithUnit(semconv.TrackerRequestsUnit), metric.WithDescription(semconv.TrackerRequestsDescription))
	c.reqDur, _ = m.Float64Histogram(semconv.TrackerRequestDurationName, metric.WithUnit(semconv.TrackerRequestDurationUnit), metric.WithDescription(semconv.TrackerRequestDurationDescription),
		metric.WithExplicitBucketBoundaries(0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 20, 30))
	c.gateWait, _ = m.Float64Histogram(semconv.GateWaitDurationName, metric.WithUnit(semconv.GateWaitDurationUnit), metric.WithDescription(semconv.GateWaitDurationDescription),
		metric.WithExplicitBucketBoundaries(0, 0.5, 1, 2.5, 5, 10, 20, 30, 60, 120, 300))
	if c.hc == nil {
		// A private transport with keep-alives off: every request is a fresh connection. On a reused
		// HTTP/1.1 connection net/http silently resends an idempotent GET once when the server closes
		// without replying, and that second send would skip the gate. A client the caller supplies
		// (tests) keeps its own transport.
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.DisableKeepAlives = true
		c.hc = &http.Client{Transport: tr}
	}
	c.hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	c.hc.Jar = nil
	if c.clk == nil {
		c.clk = ratelimit.SystemClock{}
	}
	if c.poll == 0 {
		c.poll = DefaultPollTimeout
	}
	if c.dl == 0 {
		c.dl = DefaultFetchTimeout
	}
	return c
}

// ExpectedStart is when a request made now would leave the gate, ignoring blocks.
func (c *Client) ExpectedStart() time.Time { return c.gate.ExpectedStart() }

type gateCtxKey struct{}

// WithGateContext attaches a context whose cancellation stops waiting at the gate without
// cancelling an HTTP request that has already left the gate.
func WithGateContext(parent, gate context.Context) context.Context {
	if gate == nil {
		return parent
	}
	return context.WithValue(parent, gateCtxKey{}, gate)
}

// Do sends one GET through the gate and classifies the reply.
//
// It returns an error only when no classified reply exists: *ErrBlocked, *ErrAuthFailed or
// *ErrWaitTooLong (nothing was sent), the context's error, or a failure to persist the gate. Every
// reply, including timeouts and connection errors, comes back as a Response with its Class and a
// nil error; the caller switches on Class. Do applies the gate effect of each class itself, and no
// error or log line carries the URL.
//
// maxWait 0 waits as long as the gate needs. accept decides whether a 200 body is what the caller
// wanted; a rejected body is a block page. A nil accept accepts every 200.
func (c *Client) Do(ctx context.Context, p Purpose, url string, maxWait time.Duration, accept func([]byte) error) (_ Response, err error) {
	purpose := semconv.TrackerPurposeKey.String(p.String())
	ctx, span := c.tracer.Start(ctx, semconv.TrackerRequestSpan, trace.WithAttributes(purpose))
	defer func() {
		if err != nil {
			span.SetStatus(codes.Error, "no reply") // never err.Error(): an error may carry the URL
		}
		span.End()
	}()

	queued := time.Now()
	gctx, gspan := c.tracer.Start(ctx, semconv.GateAcquireSpan, trace.WithAttributes(purpose))
	if gateCtx, ok := ctx.Value(gateCtxKey{}).(context.Context); ok && gateCtx != nil {
		if err := gateCtx.Err(); err != nil {
			gspan.SetStatus(codes.Error, "refused")
			gspan.End()
			return Response{}, refusal(p, err)
		}
		var cancelGate context.CancelFunc
		gctx, cancelGate = context.WithCancel(gctx)
		stop := context.AfterFunc(gateCtx, cancelGate)
		err = c.gate.Acquire(gctx, maxWait)
		stop()
		cancelGate()
	} else {
		err = c.gate.Acquire(gctx, maxWait)
	}
	if err != nil {
		gspan.SetStatus(codes.Error, "refused")
	}
	gspan.End()
	if err != nil {
		return Response{}, refusal(p, err)
	}
	start := c.clk.Now()
	began := time.Now()
	c.gateWait.Record(ctx, began.Sub(queued).Seconds(), metric.WithAttributes(purpose))

	timeout, bodyCap := c.poll, int64(PollBodyCap)
	if p == PurposeDownload {
		timeout, bodyCap = c.dl, DownloadBodyCap
	}
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	resp, truncated, ok := c.fetch(rctx, url, bodyCap)
	if !ok {
		if ctx.Err() != nil { // the caller gave up; that says nothing about the site
			return Response{}, ctx.Err()
		}
		if resp.Status < 300 {
			resp.Class = ClassTransient // a 2xx whose body failed says nothing about the site
		} else {
			// The status line and headers arrived, so the status still counts.
			resp.Class = c.classify(p, resp, false, accept)
			c.applyGateEffect(ctx, p, url, resp)
		}
	} else {
		resp.Class = c.classify(p, resp, truncated, accept)
		c.applyGateEffect(ctx, p, url, resp)
	}
	took := time.Since(began)
	class := semconv.TrackerReplyClassKey.String(resp.Class.String())
	span.SetAttributes(class)
	if resp.Class != ClassOK {
		span.SetStatus(codes.Error, resp.Class.String())
	}
	attrs := metric.WithAttributes(purpose, class)
	c.reqs.Add(ctx, 1, attrs)
	c.reqDur.Record(ctx, took.Seconds(), attrs)
	slog.Default().LogAttrs(ctx, slog.LevelInfo, "tracker request",
		slog.String("purpose", p.String()),
		slog.Time("start", start),
		slog.String("class", resp.Class.String()),
		slog.Int("status", resp.Status),
		slog.Duration("duration", took))
	return resp, nil
}

// refusal turns a gate refusal into the tracker's error types. Anything else passes through; none
// of them carries a URL.
func refusal(p Purpose, err error) error {
	var be *ratelimit.BlockedError
	var wt *ratelimit.WaitTooLongError
	var af *ratelimit.AuthFailedError
	switch {
	case errors.As(err, &be):
		return &ErrBlocked{Until: be.Until, Reason: be.Reason}
	case errors.As(err, &wt):
		return &ErrWaitTooLong{ExpectedStart: wt.ExpectedStart}
	case errors.As(err, &af):
		return &ErrAuthFailed{}
	}
	return fmt.Errorf("tracker %s: %w", p, err)
}

// fetch sends the request. ok is false on any transport failure; its error text is dropped, because
// the standard library puts the URL in it. truncated means the body passed bodyCap.
func (c *Client) fetch(ctx context.Context, url string, bodyCap int64) (resp Response, truncated, ok bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return Response{}, false, false
	}
	req.Header.Set("User-Agent", c.ua)
	// The client span records neither the URL, which carries the RSS key, nor an error message,
	// which may quote it. No trace context is injected: the request must look like a feed reader's.
	_, span := c.tracer.Start(ctx, http.MethodGet, trace.WithSpanKind(trace.SpanKindClient), trace.WithAttributes(
		otelsemconv.HTTPRequestMethodGet, otelsemconv.ServerAddress(req.URL.Hostname()), otelsemconv.ServerPort(urlPort(req.URL))))
	defer span.End()
	res, err := c.hc.Do(req) // #nosec G107 G704 -- the URL is built by the adapter from config
	if err != nil {
		failSpan(span, errorType(err))
		return Response{}, false, false
	}
	defer func() { _ = res.Body.Close() }()
	span.SetAttributes(otelsemconv.HTTPResponseStatusCode(res.StatusCode))
	if res.StatusCode >= 400 {
		failSpan(span, otelsemconv.ErrorTypeKey.String(strconv.Itoa(res.StatusCode)))
	}
	resp = Response{Status: res.StatusCode, Header: res.Header}
	body, err := io.ReadAll(io.LimitReader(res.Body, bodyCap+1))
	if err != nil {
		failSpan(span, errorType(err))
		resp.Body = body
		return resp, false, false
	}
	if int64(len(body)) > bodyCap {
		body, truncated = body[:bodyCap], true
	}
	resp.Body = body
	return resp, truncated, true
}

func failSpan(span trace.Span, errType attribute.KeyValue) {
	span.SetAttributes(errType)
	span.SetStatus(codes.Error, errType.Value.AsString())
}

// errorType names a transport error without its message: "timeout" for a deadline, else the type of
// the error beneath *url.Error.
func errorType(err error) attribute.KeyValue {
	if errors.Is(err, context.DeadlineExceeded) {
		return otelsemconv.ErrorTypeKey.String("timeout")
	}
	var ue *neturl.Error
	if errors.As(err, &ue) && ue.Err != nil {
		err = ue.Err
	}
	return otelsemconv.ErrorType(err)
}

// urlPort is the URL's port, or the scheme's default.
func urlPort(u *neturl.URL) int {
	if p, err := strconv.Atoi(u.Port()); err == nil {
		return p
	}
	if u.Scheme == "http" {
		return 80
	}
	return 443
}

var challengeMarkers = [][]byte{[]byte("cf-chl"), []byte("Attention Required"), []byte("error code: 1020"), []byte("challenge-platform")}

func fromCloudflare(h http.Header) bool {
	return strings.EqualFold(strings.TrimSpace(h.Get("Server")), "cloudflare")
}

func isChallenge(r Response) bool {
	if !fromCloudflare(r.Header) {
		return false
	}
	if r.Header.Get("Cf-Mitigated") != "" {
		return true
	}
	for _, m := range challengeMarkers {
		if bytes.Contains(r.Body, m) {
			return true
		}
	}
	return false
}

// classify applies the design's classification table.
func (c *Client) classify(p Purpose, r Response, truncated bool, accept func([]byte) error) Class {
	s := r.Status
	switch {
	case s >= 300 && s < 400:
		return ClassBlockPage
	case (s == 403 || s == 429 || s == 503) && isChallenge(r):
		return ClassChallenge
	case s == http.StatusUnauthorized:
		if p == PurposeDownload {
			return ClassRefused
		}
		return ClassAuthFailed
	case s == http.StatusForbidden:
		if fromCloudflare(r.Header) {
			return ClassError // Cloudflare's own refusal without a challenge marker: back off, do not latch
		}
		if p == PurposeDownload {
			return ClassRefused // one torrent may be withheld while the key is fine; only the feed proves a bad key
		}
		return ClassAuthFailed
	case s == http.StatusNotFound || s == http.StatusGone:
		if p == PurposeDownload {
			return ClassGone
		}
		return ClassAuthFailed // a feed that stops existing means a revoked key or a deleted feed
	case s == http.StatusTooManyRequests:
		return ClassRateLimited
	case s >= 400 && s < 500:
		return ClassError
	case s >= 500:
		return ClassTransient
	case s == http.StatusOK:
		if truncated || (accept != nil && accept(r.Body) != nil) {
			return ClassBlockPage
		}
		return ClassOK
	}
	return ClassBlockPage // 1xx and other 2xx are not a reply we know how to use
}

// retryAfter reads a Retry-After header as seconds or an HTTP date; zero if absent or unusable.
func (c *Client) retryAfter(h http.Header) time.Duration {
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return 0
	}
	if n, err := strconv.ParseInt(v, 10, 64); err == nil {
		if n <= 0 {
			return 0
		}
		return time.Duration(min(n, int64(ratelimit.MaxRetryAfter/time.Second))) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		return t.Sub(c.clk.Now())
	}
	return 0
}

func (c *Client) applyGateEffect(ctx context.Context, p Purpose, url string, r Response) {
	switch r.Class {
	case ClassOK:
		if p == PurposeDownload {
			c.mu.Lock()
			clear(c.refused)
			c.mu.Unlock()
		}
		c.gate.Success(ctx)
	case ClassBlockPage, ClassChallenge, ClassError:
		c.gate.Fail(ctx, r.Class.String())
	case ClassRateLimited:
		c.gate.RateLimited(ctx, c.retryAfter(r.Header))
	case ClassAuthFailed:
		slog.Default().ErrorContext(ctx, "tracker rejected the credentials; all requests stop until the config changes", "status", r.Status)
		c.gate.AuthFail(ctx)
	case ClassRefused:
		// Refusals of several different torrents are the site pushing back on downloads: back off as
		// for a block page. A bad key is latched by the next poll.
		c.mu.Lock()
		c.refused[url] = true
		many := len(c.refused) >= maxRefused
		if many {
			clear(c.refused)
		}
		c.mu.Unlock()
		if many {
			c.gate.Fail(ctx, r.Class.String())
		}
	case ClassGone, ClassTransient:
		// no gate effect
	}
}
