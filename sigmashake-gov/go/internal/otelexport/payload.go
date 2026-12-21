package otelexport

import (
	"sort"
	"strconv"
	"time"
)

type otlpExportRequest struct {
	ResourceMetrics []otlpResourceMetrics `json:"resourceMetrics"`
}

type otlpResourceMetrics struct {
	Resource     otlpResource       `json:"resource"`
	ScopeMetrics []otlpScopeMetrics `json:"scopeMetrics"`
}

type otlpResource struct {
	Attributes []otlpKeyValue `json:"attributes"`
}

type otlpScopeMetrics struct {
	Scope   otlpScope    `json:"scope"`
	Metrics []otlpMetric `json:"metrics"`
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
}

type otlpMetric struct {
	Name      string         `json:"name"`
	Gauge     *otlpGauge     `json:"gauge,omitempty"`
	Sum       *otlpSum       `json:"sum,omitempty"`
	Histogram *otlpHistogram `json:"histogram,omitempty"`
}

type otlpGauge struct {
	DataPoints []otlpNumberDataPoint `json:"dataPoints"`
}

type otlpSum struct {
	DataPoints             []otlpNumberDataPoint `json:"dataPoints"`
	AggregationTemporality string                `json:"aggregationTemporality"`
	IsMonotonic            bool                  `json:"isMonotonic"`
}

type otlpNumberDataPoint struct {
	Attributes   []otlpKeyValue `json:"attributes,omitempty"`
	TimeUnixNano string         `json:"timeUnixNano"`
	AsInt        string         `json:"asInt"`
}

type otlpHistogram struct {
	DataPoints             []otlpHistogramDataPoint `json:"dataPoints"`
	AggregationTemporality string                   `json:"aggregationTemporality"`
}

type otlpHistogramDataPoint struct {
	Attributes     []otlpKeyValue `json:"attributes,omitempty"`
	TimeUnixNano   string         `json:"timeUnixNano"`
	Count          string         `json:"count"`
	Sum            float64        `json:"sum"`
	BucketCounts   []string       `json:"bucketCounts"`
	ExplicitBounds []float64      `json:"explicitBounds"`
}

type otlpExportResponse struct {
	PartialSuccess *otlpPartialSuccess `json:"partialSuccess,omitempty"`
}

type otlpPartialSuccess struct {
	RejectedDataPoints string `json:"rejectedDataPoints,omitempty"`
	ErrorMessage       string `json:"errorMessage,omitempty"`
}

const aggregationTemporalityCumulative = "AGGREGATION_TEMPORALITY_CUMULATIVE"

const (
	metricEvalLatencyMs = "eval_latency_ms"
	metricRuleOutcomes  = "rule_outcomes"
)

func buildPayload(version, hostname string, m Metrics, now time.Time) otlpExportRequest {
	nowNano := strconv.FormatInt(now.UnixNano(), 10)

	dp := func(v int64) otlpNumberDataPoint {
		return otlpNumberDataPoint{TimeUnixNano: nowNano, AsInt: strconv.FormatInt(v, 10)}
	}
	sumMetric := func(name string, v int64) otlpMetric {
		return otlpMetric{
			Name: name,
			Sum: &otlpSum{
				DataPoints:             []otlpNumberDataPoint{dp(v)},
				AggregationTemporality: aggregationTemporalityCumulative,
				IsMonotonic:            true,
			},
		}
	}
	gaugeMetric := func(name string, v int64) otlpMetric {
		return otlpMetric{Name: name, Gauge: &otlpGauge{DataPoints: []otlpNumberDataPoint{dp(v)}}}
	}

	degraded := int64(0)
	if m.Degraded {
		degraded = 1
	}

	metrics := []otlpMetric{
		sumMetric("evals", m.Evals),
		sumMetric("blocked", m.Blocked),
		sumMetric("forced", m.Forced),
		gaugeMetric("degraded", degraded),
		gaugeMetric("uptime_ms", m.UptimeMs),
	}
	if hm := latencyHistogramMetric(metricEvalLatencyMs, m.LatencyBoundsMs, m.LatencyByDecision, nowNano); hm != nil {
		metrics = append(metrics, *hm)
	}
	if rm := ruleOutcomeMetric(metricRuleOutcomes, m.RuleOutcomes, nowNano); rm != nil {
		metrics = append(metrics, *rm)
	}

	attrs := []otlpKeyValue{strAttr("service.name", resourceServiceName)}
	if version != "" {
		attrs = append(attrs, strAttr("service.version", version))
	}
	if hostname != "" {
		attrs = append(attrs, strAttr("host.name", hostname))
	}
	attrs = append(attrs, boolAttr("ssg.native_engine", m.Native))

	return otlpExportRequest{
		ResourceMetrics: []otlpResourceMetrics{{
			Resource: otlpResource{Attributes: attrs},
			ScopeMetrics: []otlpScopeMetrics{{
				Scope:   otlpScope{Name: scopeName, Version: version},
				Metrics: metrics,
			}},
		}},
	}
}

func latencyHistogramMetric(name string, boundsMs []float64, byDecision map[string]LatencyHistogram, nowNano string) *otlpMetric {
	if len(boundsMs) == 0 || len(byDecision) == 0 {
		return nil
	}
	decisions := make([]string, 0, len(byDecision))
	for decision := range byDecision {
		decisions = append(decisions, decision)
	}
	sort.Strings(decisions)

	dps := make([]otlpHistogramDataPoint, 0, len(decisions))
	for _, decision := range decisions {
		h := byDecision[decision]
		if len(h.Buckets) != len(boundsMs)+1 {
			continue
		}
		counts := make([]string, len(h.Buckets))
		for i, c := range h.Buckets {
			counts[i] = strconv.FormatInt(c, 10)
		}
		dps = append(dps, otlpHistogramDataPoint{
			Attributes:     []otlpKeyValue{strAttr("decision", decision)},
			TimeUnixNano:   nowNano,
			Count:          strconv.FormatInt(h.Count, 10),
			Sum:            h.SumMs,
			BucketCounts:   counts,
			ExplicitBounds: boundsMs,
		})
	}
	if len(dps) == 0 {
		return nil
	}
	return &otlpMetric{
		Name: name,
		Histogram: &otlpHistogram{
			DataPoints:             dps,
			AggregationTemporality: aggregationTemporalityCumulative,
		},
	}
}

func ruleOutcomeMetric(name string, outcomes map[string]map[string]int64, nowNano string) *otlpMetric {
	if len(outcomes) == 0 {
		return nil
	}
	ruleIDs := make([]string, 0, len(outcomes))
	for ruleID := range outcomes {
		ruleIDs = append(ruleIDs, ruleID)
	}
	sort.Strings(ruleIDs)

	dps := make([]otlpNumberDataPoint, 0, len(ruleIDs))
	for _, ruleID := range ruleIDs {
		byDecision := outcomes[ruleID]
		decisions := make([]string, 0, len(byDecision))
		for decision := range byDecision {
			decisions = append(decisions, decision)
		}
		sort.Strings(decisions)
		for _, decision := range decisions {
			dps = append(dps, otlpNumberDataPoint{
				Attributes:   []otlpKeyValue{strAttr("rule_id", ruleID), strAttr("decision", decision)},
				TimeUnixNano: nowNano,
				AsInt:        strconv.FormatInt(byDecision[decision], 10),
			})
		}
	}
	if len(dps) == 0 {
		return nil
	}
	return &otlpMetric{
		Name: name,
		Sum: &otlpSum{
			DataPoints:             dps,
			AggregationTemporality: aggregationTemporalityCumulative,
			IsMonotonic:            true,
		},
	}
}

func strAttr(key, val string) otlpKeyValue {
	return otlpKeyValue{Key: key, Value: otlpAnyValue{StringValue: &val}}
}

func boolAttr(key string, val bool) otlpKeyValue {
	return otlpKeyValue{Key: key, Value: otlpAnyValue{BoolValue: &val}}
}
