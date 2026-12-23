package poller

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/rknightion/rss2torznab/internal/store"
	"github.com/rknightion/rss2torznab/internal/telemetry/semconv"
	"github.com/rknightion/rss2torznab/internal/tracker"
)

func collected(t *testing.T, r *sdkmetric.ManualReader) map[string]metricdata.Aggregation {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := r.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	out := map[string]metricdata.Aggregation{}
	for _, s := range rm.ScopeMetrics {
		for _, m := range s.Metrics {
			out[m.Name] = m.Data
		}
	}
	return out
}

func manualReader() *sdkmetric.ManualReader {
	r := sdkmetric.NewManualReader()
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(r)))
	return r
}

func lastSuccess(t *testing.T, got map[string]metricdata.Aggregation) (float64, bool) {
	t.Helper()
	g, ok := got[semconv.IoM7kniExporterCollectorLastSuccessTimestampName].(metricdata.Gauge[float64])
	if !ok || len(g.DataPoints) == 0 {
		return 0, false
	}
	if v, _ := g.DataPoints[0].Attributes.Value(semconv.IoM7kniExporterCollectorNameKey); v.AsString() != "latest" {
		t.Errorf("collector name = %q, want latest", v.AsString())
	}
	return g.DataPoints[0].Value, true
}

func TestCollectorReportsAFailedPollAndNoLastSuccessUntilOneSucceeds(t *testing.T) {
	r := manualReader()
	h := newHarness(t, nil, reply{class: tracker.ClassTransient}, reply{body: feedXML(1, 2), class: tracker.ClassOK})
	stop, _ := h.run()
	defer stop()
	h.waitIdle()
	if v, ok := lastSuccess(t, collected(t, r)); ok {
		t.Fatalf("last success %v reported before any poll", v)
	}
	h.clk.Advance(6 * time.Minute)
	h.waitCalls(1)
	h.waitIdle()
	got := collected(t, r)
	if v, ok := lastSuccess(t, got); ok {
		t.Fatalf("last success %v reported after a failed poll", v)
	}
	errs, ok := got[semconv.IoM7kniExporterCollectorErrorsName].(metricdata.Sum[int64])
	if !ok || len(errs.DataPoints) != 1 || errs.DataPoints[0].Value != 1 {
		t.Fatalf("errors = %+v, want one", got[semconv.IoM7kniExporterCollectorErrorsName])
	}
	if v, _ := errs.DataPoints[0].Attributes.Value("error.type"); v.AsString() != "transient" {
		t.Errorf("error.type = %q, want transient", v.AsString())
	}

	h.clk.Advance(h.state().NextPollAt.Sub(h.clk.Now()))
	h.waitCalls(2)
	h.waitIdle()
	got = collected(t, r)
	if v, ok := lastSuccess(t, got); !ok || v != float64(h.state().LastSuccessAt.Unix()) {
		t.Errorf("last success = %v, %v, want %d", v, ok, h.state().LastSuccessAt.Unix())
	}
	dur, ok := got[semconv.IoM7kniExporterCollectorDurationName].(metricdata.Histogram[float64])
	if !ok || len(dur.DataPoints) != 2 {
		t.Fatalf("duration = %+v, want a failed and a successful series", got[semconv.IoM7kniExporterCollectorDurationName])
	}
	failed := 0
	for _, p := range dur.DataPoints {
		if _, ok := p.Attributes.Value("error.type"); ok {
			failed++
		}
	}
	if failed != 1 {
		t.Errorf("%d duration series carry error.type, want 1", failed)
	}
}

// The feed state an older version stored is what an upgraded service starts from.
func TestLastSuccessSurvivesARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.db")
	old, err := store.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	at := t0.Add(-3 * time.Hour)
	if err := old.SaveFeedState(context.Background(), store.FeedState{Feed: "latest", LastSuccessAt: at, LastAttemptAt: at}); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	r := manualReader()
	h := newHarness(t, st, reply{class: tracker.ClassTransient})
	stop, _ := h.run()
	defer stop()
	h.waitIdle()
	if v, ok := lastSuccess(t, collected(t, r)); !ok || v != float64(at.Unix()) {
		t.Errorf("last success = %v, %v, want the stored %d", v, ok, at.Unix())
	}
}
