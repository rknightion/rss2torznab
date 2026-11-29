// Package telemetry sets up OpenTelemetry metrics and traces, and the log handlers.
package telemetry

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/runtime"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"

	"github.com/rknightion/rss2torznab/internal/config"
)

// ExportInterval is how often metrics are pushed.
const ExportInterval = 60 * time.Second

const scopePrefix = "github.com/rknightion/rss2torznab/"

// Setup installs the global meter and tracer providers and the W3C trace-context propagator, and
// starts the Go runtime metrics. With no endpoint configured it installs nothing and every
// instrument and span stays a no-op. The returned function flushes and shuts both providers down.
func Setup(ctx context.Context, c config.OTLP, version string) (func(context.Context) error, error) {
	if c.Endpoint == "" {
		return func(context.Context) error { return nil }, nil
	}
	base := strings.TrimSuffix(c.Endpoint, "/")
	var headers map[string]string
	if c.InstanceID != "" {
		auth := base64.StdEncoding.EncodeToString([]byte(c.InstanceID + ":" + c.Token))
		headers = map[string]string{"Authorization": "Basic " + auth}
	}
	res, err := resource.Merge(resource.Default(), resource.NewSchemaless(
		attribute.String("service.name", "rss2torznab"),
		attribute.String("service.version", version),
	))
	if err != nil {
		return nil, fmt.Errorf("otel resource: %w", err)
	}

	mexp, err := otlpmetrichttp.New(ctx, otlpmetrichttp.WithEndpointURL(base+"/v1/metrics"), otlpmetrichttp.WithHeaders(headers))
	if err != nil {
		return nil, fmt.Errorf("otlp metric exporter: %w", err)
	}
	texp, err := otlptracehttp.New(ctx, otlptracehttp.WithEndpointURL(base+"/v1/traces"), otlptracehttp.WithHeaders(headers))
	if err != nil {
		return nil, fmt.Errorf("otlp trace exporter: %w", err)
	}
	mp := sdkmetric.NewMeterProvider(
		sdkmetric.WithReader(sdkmetric.NewPeriodicReader(mexp, sdkmetric.WithInterval(ExportInterval))),
		sdkmetric.WithResource(res),
	)
	tp := sdktrace.NewTracerProvider(sdktrace.WithBatcher(texp), sdktrace.WithResource(res))
	otel.SetMeterProvider(mp)
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	if err := runtime.Start(runtime.WithMeterProvider(mp)); err != nil {
		return nil, fmt.Errorf("runtime metrics: %w", err)
	}
	// Traces first, so the spans of the last moments are exported before the final metric push.
	return func(ctx context.Context) error {
		return errors.Join(tp.Shutdown(ctx), mp.Shutdown(ctx))
	}, nil
}

// Meter returns the meter for a package.
func Meter(pkg string) metric.Meter { return otel.Meter(scopePrefix + pkg) }

// Tracer returns the tracer for a package.
func Tracer(pkg string) trace.Tracer { return otel.Tracer(scopePrefix + pkg) }
