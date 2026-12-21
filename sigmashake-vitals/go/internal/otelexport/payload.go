package otelexport

import (
	"encoding/hex"
	"strconv"
	"time"
)

type otlpResource struct {
	Attributes []otlpKeyValue `json:"attributes"`
}

type otlpScope struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
}

type otlpKeyValue struct {
	Key   string       `json:"key"`
	Value otlpAnyValue `json:"value"`
}

type otlpAnyValue struct {
	StringValue *string `json:"stringValue,omitempty"`
	BoolValue   *bool   `json:"boolValue,omitempty"`
	IntValue    *string `json:"intValue,omitempty"`
}

func strAttr(key, val string) otlpKeyValue {
	return otlpKeyValue{Key: key, Value: otlpAnyValue{StringValue: &val}}
}

func intAttr(key string, val int64) otlpKeyValue {
	s := strconv.FormatInt(val, 10)
	return otlpKeyValue{Key: key, Value: otlpAnyValue{IntValue: &s}}
}

type otlpExportMetricsRequest struct {
	ResourceMetrics []otlpResourceMetrics `json:"resourceMetrics"`
}

type otlpResourceMetrics struct {
	Resource     otlpResource       `json:"resource"`
	ScopeMetrics []otlpScopeMetrics `json:"scopeMetrics"`
}

type otlpScopeMetrics struct {
	Scope   otlpScope    `json:"scope"`
	Metrics []otlpMetric `json:"metrics"`
}

type otlpMetric struct {
	Name  string     `json:"name"`
	Gauge *otlpGauge `json:"gauge,omitempty"`
	Sum   *otlpSum   `json:"sum,omitempty"`
}

type otlpGauge struct {
	DataPoints []otlpGaugeDataPoint `json:"dataPoints"`
}

type otlpGaugeDataPoint struct {
	TimeUnixNano string  `json:"timeUnixNano"`
	AsDouble     float64 `json:"asDouble"`
}

type otlpSum struct {
	DataPoints             []otlpSumDataPoint `json:"dataPoints"`
	AggregationTemporality string             `json:"aggregationTemporality"`
	IsMonotonic            bool               `json:"isMonotonic"`
}

type otlpSumDataPoint struct {
	StartTimeUnixNano string `json:"startTimeUnixNano"`
	TimeUnixNano      string `json:"timeUnixNano"`
	AsInt             string `json:"asInt"`
}

type otlpExportResponse struct {
	PartialSuccess *otlpMetricsPartialSuccess `json:"partialSuccess,omitempty"`
}

type otlpMetricsPartialSuccess struct {
	RejectedDataPoints string `json:"rejectedDataPoints,omitempty"`
	ErrorMessage       string `json:"errorMessage,omitempty"`
}

const aggregationTemporalityCumulative = "AGGREGATION_TEMPORALITY_CUMULATIVE"

func buildMetricsPayload(version, hostname string, startAt, now time.Time, samples, riskEvals, bandTrans uint64) otlpExportMetricsRequest {
	nowNano := strconv.FormatInt(now.UnixNano(), 10)
	startNano := nowNano
	if !startAt.IsZero() {
		startNano = strconv.FormatInt(startAt.UnixNano(), 10)
	}

	uptimeSeconds := 0.0
	if !startAt.IsZero() {
		uptimeSeconds = now.Sub(startAt).Seconds()
	}

	sumMetric := func(name string, v uint64) otlpMetric {
		return otlpMetric{
			Name: name,
			Sum: &otlpSum{
				DataPoints: []otlpSumDataPoint{{
					StartTimeUnixNano: startNano,
					TimeUnixNano:      nowNano,
					AsInt:             strconv.FormatUint(v, 10),
				}},
				AggregationTemporality: aggregationTemporalityCumulative,
				IsMonotonic:            true,
			},
		}
	}

	metrics := []otlpMetric{
		{
			Name: metricUptimeSeconds,
			Gauge: &otlpGauge{DataPoints: []otlpGaugeDataPoint{{
				TimeUnixNano: nowNano,
				AsDouble:     uptimeSeconds,
			}}},
		},
		sumMetric(metricSamplesTotal, samples),
		sumMetric(metricRiskEvalsTotal, riskEvals),
		sumMetric(metricBandTransTotal, bandTrans),
	}

	return otlpExportMetricsRequest{
		ResourceMetrics: []otlpResourceMetrics{{
			Resource: otlpResource{Attributes: resourceAttrs(version, hostname)},
			ScopeMetrics: []otlpScopeMetrics{{
				Scope:   otlpScope{Name: scopeName, Version: version},
				Metrics: metrics,
			}},
		}},
	}
}

type otlpExportTracesRequest struct {
	ResourceSpans []otlpResourceSpans `json:"resourceSpans"`
}

type otlpResourceSpans struct {
	Resource   otlpResource     `json:"resource"`
	ScopeSpans []otlpScopeSpans `json:"scopeSpans"`
}

type otlpScopeSpans struct {
	Scope otlpScope  `json:"scope"`
	Spans []otlpSpan `json:"spans"`
}

const spanKindInternal = 1

type otlpSpan struct {
	TraceID           string         `json:"traceId"`
	SpanID            string         `json:"spanId"`
	Name              string         `json:"name"`
	Kind              int            `json:"kind"`
	StartTimeUnixNano string         `json:"startTimeUnixNano"`
	EndTimeUnixNano   string         `json:"endTimeUnixNano"`
	Attributes        []otlpKeyValue `json:"attributes,omitempty"`
}

type otlpTracesExportResponse struct {
	PartialSuccess *otlpTracesPartialSuccess `json:"partialSuccess,omitempty"`
}

type otlpTracesPartialSuccess struct {
	RejectedSpans string `json:"rejectedSpans,omitempty"`
	ErrorMessage  string `json:"errorMessage,omitempty"`
}

func buildTracesPayload(version, hostname string, spans []span) otlpExportTracesRequest {
	otlpSpans := make([]otlpSpan, 0, len(spans))
	for _, s := range spans {
		otlpSpans = append(otlpSpans, otlpSpan{
			TraceID:           hex.EncodeToString(s.traceID[:]),
			SpanID:            hex.EncodeToString(s.spanID[:]),
			Name:              s.name,
			Kind:              spanKindInternal,
			StartTimeUnixNano: strconv.FormatInt(s.startNanos, 10),
			EndTimeUnixNano:   strconv.FormatInt(s.endNanos, 10),
			Attributes:        s.attrs,
		})
	}

	return otlpExportTracesRequest{
		ResourceSpans: []otlpResourceSpans{{
			Resource: otlpResource{Attributes: resourceAttrs(version, hostname)},
			ScopeSpans: []otlpScopeSpans{{
				Scope: otlpScope{Name: scopeName, Version: version},
				Spans: otlpSpans,
			}},
		}},
	}
}

func resourceAttrs(version, hostname string) []otlpKeyValue {
	attrs := []otlpKeyValue{strAttr("service.name", resourceServiceName)}
	if version != "" {
		attrs = append(attrs, strAttr("service.version", version))
	}
	if hostname != "" {
		attrs = append(attrs, strAttr("host.name", hostname))
	}
	return attrs
}
