package anomalies

import (
	"strconv"
	"time"
)

const (
	SourceSSG           = "ssg"
	SourceNetworkDomain = "network-domain"
	SourceEgress        = "egress"
)

const (
	StatusOK          = "ok"
	StatusUnreachable = "unreachable"
	StatusNoData      = "no-data"
)

type Window struct {
	Name    string
	Seconds int64
	Bucket  int64
}

var (
	window24h = Window{Name: "24h", Seconds: 24 * 3600, Bucket: 300}
	window7d  = Window{Name: "7d", Seconds: 7 * 24 * 3600, Bucket: 3600}
)

func ParseWindow(s string) (Window, bool) {
	switch s {
	case "", "24h":
		return window24h, true
	case "7d":
		return window7d, true
	}
	return Window{}, false
}

func (w Window) Buckets(now time.Time) []int64 {
	n := w.Seconds / w.Bucket
	end := now.Unix() / w.Bucket * w.Bucket
	out := make([]int64, n)
	for i := int64(0); i < n; i++ {
		out[i] = end - (n-1-i)*w.Bucket
	}
	return out
}

type Point struct {
	T int64
	V *float64
}

func (p Point) MarshalJSON() ([]byte, error) {
	b := make([]byte, 0, 32)
	b = append(b, '[')
	b = strconv.AppendInt(b, p.T, 10)
	b = append(b, ',')
	if p.V == nil {
		b = append(b, "null"...)
	} else {
		b = strconv.AppendFloat(b, *p.V, 'f', -1, 64)
	}
	b = append(b, ']')
	return b, nil
}

type Series struct {
	Key    string  `json:"key"`
	Label  string  `json:"label"`
	Points []Point `json:"points"`
}

type Lane struct {
	Source       string   `json:"source"`
	Status       string   `json:"status"`
	HistorySince *int64   `json:"history_since"`
	Series       []Series `json:"series"`
}

type Response struct {
	GeneratedAt int64  `json:"generated_at"`
	WindowS     int64  `json:"window_s"`
	BucketS     int64  `json:"bucket_s"`
	Lanes       []Lane `json:"lanes"`
}

func val(v float64) *float64 { return &v }

func nullSeries(key, label string, buckets []int64) Series {
	pts := make([]Point, len(buckets))
	for i, b := range buckets {
		pts[i] = Point{T: b * 1000}
	}
	return Series{Key: key, Label: label, Points: pts}
}
