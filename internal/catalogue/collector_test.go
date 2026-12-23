package catalogue

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/rknightion/rss2torznab/internal/telemetry/semconv"
)

func TestCatalogueCollectorErrorTypeAndLastSuccessAfterLoad(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mode atomic.Int32
	srv := sonarr(t, fixture(t), &mode)
	st := openStore(t)
	if err := New(st, srv.URL, testKey).Refresh(ctx); err != nil {
		t.Fatal(err)
	}

	reader := sdkmetric.NewManualReader()
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
	c := New(st, srv.URL, testKey) // a restarted service
	if err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	mode.Store(1)
	if err := c.Refresh(ctx); err == nil {
		t.Fatal("refresh succeeded")
	}
	done := make(chan struct{})
	go func() { defer close(done); c.Run(ctx, time.Hour, time.Hour) }()
	defer func() { cancel(); <-done }()

	var errorType string
	var last float64
	for deadline := time.Now().Add(5 * time.Second); last == 0 && time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		var rm metricdata.ResourceMetrics
		if err := reader.Collect(ctx, &rm); err != nil {
			t.Fatal(err)
		}
		for _, s := range rm.ScopeMetrics {
			for _, m := range s.Metrics {
				switch d := m.Data.(type) {
				case metricdata.Sum[int64]:
					if m.Name == semconv.IoM7kniExporterCollectorErrorsName {
						v, _ := d.DataPoints[0].Attributes.Value("error.type")
						errorType = v.AsString()
					}
				case metricdata.Gauge[float64]:
					if m.Name == semconv.IoM7kniExporterCollectorLastSuccessTimestampName {
						last = d.DataPoints[0].Value
					}
				}
			}
		}
	}
	if errorType != "sonarr_error" {
		t.Errorf("error.type = %q, want sonarr_error", errorType)
	}
	if last != float64(c.RefreshedAt().Unix()) || last == 0 {
		t.Errorf("last success = %v, want the stored %d", last, c.RefreshedAt().Unix())
	}
}
