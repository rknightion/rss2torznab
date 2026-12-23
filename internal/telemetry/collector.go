package telemetry

import (
	"context"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	otelsemconv "go.opentelemetry.io/otel/semconv/v1.43.0"

	"github.com/rknightion/rss2torznab/internal/telemetry/semconv"
)

// Collector reports on one collector with the names every exporter shares. A collector here is one
// feed's poller, or the Sonarr catalogue refresh.
type Collector struct {
	name     attribute.KeyValue
	duration metric.Float64Histogram
	errs     metric.Int64Counter
	last     metric.Float64ObservableGauge
}

// NewCollector builds the instruments for the collector called name. They come from the global
// meter provider, a no-op until Setup installs one.
func NewCollector(name string) *Collector {
	m := Meter("internal/telemetry")
	c := &Collector{name: semconv.IoM7kniExporterCollectorNameKey.String(name)}
	// Instrument creation only fails on an invalid name, which these are not.
	c.duration, _ = m.Float64Histogram(semconv.IoM7kniExporterCollectorDurationName, metric.WithUnit(semconv.IoM7kniExporterCollectorDurationUnit), metric.WithDescription(semconv.IoM7kniExporterCollectorDurationDescription),
		metric.WithExplicitBucketBoundaries(0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 120, 300))
	c.errs, _ = m.Int64Counter(semconv.IoM7kniExporterCollectorErrorsName, metric.WithUnit(semconv.IoM7kniExporterCollectorErrorsUnit), metric.WithDescription(semconv.IoM7kniExporterCollectorErrorsDescription))
	c.last, _ = m.Float64ObservableGauge(semconv.IoM7kniExporterCollectorLastSuccessTimestampName, metric.WithUnit(semconv.IoM7kniExporterCollectorLastSuccessTimestampUnit), metric.WithDescription(semconv.IoM7kniExporterCollectorLastSuccessTimestampDescription))
	return c
}

// Done records one collection. errorType is empty when it succeeded; otherwise it names the failure,
// which also counts as one error.
func (c *Collector) Done(ctx context.Context, took time.Duration, errorType string) {
	attrs := []attribute.KeyValue{c.name}
	if errorType != "" {
		attrs = append(attrs, otelsemconv.ErrorTypeKey.String(errorType))
		c.Error(ctx, errorType)
	}
	c.duration.Record(ctx, took.Seconds(), metric.WithAttributes(attrs...))
}

// Error counts an error met while collecting, whether or not the whole collection failed.
func (c *Collector) Error(ctx context.Context, errorType string) {
	c.errs.Add(ctx, 1, metric.WithAttributes(c.name, otelsemconv.ErrorTypeKey.String(errorType)))
}

// ReportLastSuccess reports the time last returns as the last success, and nothing while it is zero.
// The returned function stops the reporting.
func (c *Collector) ReportLastSuccess(last func() time.Time) (stop func()) {
	reg, err := Meter("internal/telemetry").RegisterCallback(func(_ context.Context, o metric.Observer) error {
		if t := last(); !t.IsZero() {
			o.ObserveFloat64(c.last, float64(t.UnixNano())/1e9, metric.WithAttributes(c.name))
		}
		return nil
	}, c.last)
	if err != nil {
		return func() {}
	}
	return func() { _ = reg.Unregister() }
}
