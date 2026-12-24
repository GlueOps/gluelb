package metrics

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	bridge "go.opentelemetry.io/contrib/bridges/prometheus"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
)

// Push sends the metrics to an OTLP/HTTP endpoint every interval until ctx ends. job and instance become the Prometheus
// labels of the same name. A failed push is logged and not repeated later: the next one has newer values of everything.
func Push(ctx context.Context, url string, headers map[string]string, job, instance string, every time.Duration, cs ...prometheus.Collector) error {
	exp, err := otlpmetrichttp.New(ctx, otlpmetrichttp.WithEndpointURL(url), otlpmetrichttp.WithHeaders(headers),
		otlpmetrichttp.WithCompression(otlpmetrichttp.GzipCompression),
		// Following a redirect turns the push into a GET, and a login page would then count as success.
		otlpmetrichttp.WithHTTPClient(&http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}))
	if err != nil {
		return err
	}
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		slog.Warn("could not push metrics", "err", fmt.Sprintf("%.500s", err)) // it contains the whole answer
	}))
	mp := metric.NewMeterProvider(
		metric.WithResource(resource.NewSchemaless(attribute.String("service.name", job), attribute.String("service.instance.id", instance))),
		metric.WithReader(metric.NewPeriodicReader(exp, metric.WithInterval(every), metric.WithTimeout(every/2),
			metric.WithProducer(bridge.NewMetricProducer(bridge.WithGatherer(registry(cs...)))))))
	context.AfterFunc(ctx, func() { mp.Shutdown(ctx) }) // without a last push: the process is already exiting
	return nil
}
