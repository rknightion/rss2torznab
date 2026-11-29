// Package telemetry sets up OpenTelemetry metrics and the redacting log handler.
package telemetry

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"

	"github.com/rknightion/rss2torznab/internal/config"
)

// ExportInterval is how often metrics are pushed.
const ExportInterval = 60 * time.Second

// Setup installs the global meter provider. With no endpoint configured it installs nothing and
// every instrument stays a no-op. The returned function flushes and shuts the provider down.
func Setup(ctx context.Context, c config.OTLP, version string) (func(context.Context) error, error) {
	if c.Endpoint == "" {
		return func(context.Context) error { return nil }, nil
	}
	opts := []otlpmetrichttp.Option{otlpmetrichttp.WithEndpointURL(strings.TrimSuffix(c.Endpoint, "/") + "/v1/metrics")}
	if c.InstanceID != "" {
		auth := base64.StdEncoding.EncodeToString([]byte(c.InstanceID + ":" + c.Token))
		opts = append(opts, otlpmetrichttp.WithHeaders(map[string]string{"Authorization": "Basic " + auth}))
	}
	exp, err := otlpmetrichttp.New(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("otlp exporter: %w", err)
	}
	res, err := resource.Merge(resource.Default(), resource.NewSchemaless(
		attribute.String("service.name", "rss2torznab"),
		attribute.String("service.version", version),
	))
	if err != nil {
		return nil, fmt.Errorf("otel resource: %w", err)
	}
	mp := sdkmetric.NewMeterProvider(
		sdkmetric.WithReader(sdkmetric.NewPeriodicReader(exp, sdkmetric.WithInterval(ExportInterval))),
		sdkmetric.WithResource(res),
	)
	otel.SetMeterProvider(mp)
	return mp.Shutdown, nil
}

// Meter returns the meter for a package.
func Meter(pkg string) metric.Meter { return otel.Meter("github.com/rknightion/rss2torznab/" + pkg) }
