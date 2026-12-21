package debugframe

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/secretmask"
)

type Stage string

const (
	StageHookIngress Stage = "hook-ingress"
	StageParse       Stage = "parse"
	StageMatch       Stage = "match"
	StageFFICall     Stage = "ffi-call"
	StageDecide      Stage = "decide"
	StageAudit       Stage = "audit"
	StageRespond     Stage = "respond"
)

var Stages = []Stage{
	StageHookIngress, StageParse, StageMatch, StageFFICall,
	StageDecide, StageAudit, StageRespond,
}

type Result string

const (
	ResultOK    Result = "ok"
	ResultError Result = "error"
	ResultSkip  Result = "skip"
)

type FrameError struct {
	Type         string `json:"type"`
	Message      string `json:"message"`
	StackPreview string `json:"stack_preview,omitempty"`
}

type Frame struct {
	TraceID       string      `json:"trace_id"`
	FrameID       string      `json:"frame_id"`
	ParentFrameID string      `json:"parent_frame_id,omitempty"`
	Stage         Stage       `json:"stage"`
	TsStartNs     string      `json:"ts_start_ns"`
	TsEndNs       string      `json:"ts_end_ns"`
	Tool          string      `json:"tool"`
	RuleID        string      `json:"rule_id,omitempty"`
	FFIFn         string      `json:"ffi_fn,omitempty"`
	Result        Result      `json:"result"`
	Error         *FrameError `json:"error,omitempty"`
	SnapshotHash  string      `json:"snapshot_hash"`
	InputPreview  string      `json:"input_preview,omitempty"`
	PayloadURI    string      `json:"payload_uri,omitempty"`
}

func (f Frame) DurationNs() int64 {
	start, ok1 := new(big.Int).SetString(f.TsStartNs, 10)
	end, ok2 := new(big.Int).SetString(f.TsEndNs, 10)
	if !ok1 || !ok2 {
		return 0
	}
	d := new(big.Int).Sub(end, start)
	if !d.IsInt64() {
		return 0
	}
	return d.Int64()
}

func (f Frame) StartMs() int64 {
	start, ok := new(big.Int).SetString(f.TsStartNs, 10)
	if !ok {
		return 0
	}
	ms := new(big.Int).Div(start, big.NewInt(1_000_000))
	if !ms.IsInt64() {
		return 0
	}
	return ms.Int64()
}

const (
	RingMax    = 1024
	PreviewMax = 160
)

const EnabledEnv = "SSG_DEBUG_ENABLED"

var enabled atomic.Bool

func SetEnabled(v bool) { enabled.Store(v) }

func Enabled() bool { return enabled.Load() }

func EnabledFromEnv(get func(string) string) bool { return get(EnabledEnv) == "1" }

func CanonicalJSON(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return ""
	}
	return strings.TrimRight(buf.String(), "\n")
}

func FastHash(v any) string {
	s := CanonicalJSON(v)
	var h1 uint64 = 0xcbf29ce4
	var h2 uint64 = 0x84222325
	const prime uint64 = 0x100000001b3
	for _, c := range utf16.Encode([]rune(s)) {
		h1 = (h1 ^ uint64(c)) * prime
		h2 = (h2 ^ uint64(c)) * prime
	}
	return fmt.Sprintf("%016x%016x", h1, h2)
}

type hashableShape struct {
	Error   *hashableErr `json:"error"`
	FFIFn   *string      `json:"ffi_fn"`
	Preview *string      `json:"preview"`
	Result  Result       `json:"result"`
	RuleID  *string      `json:"rule_id"`
	Stage   Stage        `json:"stage"`
	Tool    string       `json:"tool"`
}

type hashableErr struct {
	Message string `json:"message"`
	Type    string `json:"type"`
}

func ComputeFrameHash(f Frame) string {
	shape := hashableShape{
		Result: f.Result,
		Stage:  f.Stage,
		Tool:   f.Tool,
	}
	if f.Error != nil {
		shape.Error = &hashableErr{Type: f.Error.Type, Message: f.Error.Message}
	}
	if f.FFIFn != "" {
		v := f.FFIFn
		shape.FFIFn = &v
	}
	if f.InputPreview != "" {
		v := f.InputPreview
		shape.Preview = &v
	}
	if f.RuleID != "" {
		v := f.RuleID
		shape.RuleID = &v
	}
	return FastHash(shape)
}

func MaskSecrets(s string) string {
	return secretmask.Mask(s)
}

func SanitizePreview(raw any) string {
	if raw == nil {
		return ""
	}
	var s string
	if str, ok := raw.(string); ok {
		s = str
	} else {
		b, err := json.Marshal(raw)
		if err != nil {
			return ""
		}
		s = string(b)
	}
	if s == "" {
		return ""
	}
	if utf8.RuneCountInString(s) > PreviewMax {
		runes := []rune(s)
		s = string(runes[:PreviewMax]) + "…"
	}
	return MaskSecrets(s)
}

const crockford32 = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

func encodeBase32(n uint64, length int) string {
	out := make([]byte, length)
	v := n
	for i := length - 1; i >= 0; i-- {
		out[i] = crockford32[v&31]
		v >>= 5
	}
	return string(out)
}

var lastNs atomic.Int64

func monotonicNs() int64 {
	for {
		prev := lastNs.Load()
		now := time.Now().UnixNano()
		if now <= prev {
			now = prev + 1
		}
		if lastNs.CompareAndSwap(prev, now) {
			return now
		}
	}
}

func randomBits(bits uint) uint64 {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return uint64(monotonicNs())
	}
	v := binary.BigEndian.Uint64(buf[:])
	if bits >= 64 {
		return v
	}
	return v & ((1 << bits) - 1)
}

func NewTraceID() string {
	ts := encodeBase32(uint64(time.Now().UnixMilli()), 10)
	seq := encodeBase32(uint64(monotonicNs())&((1<<30)-1), 6)
	rnd := encodeBase32(randomBits(50), 10)
	return ts + seq + rnd
}

func NewFrameID() string {
	seq := encodeBase32(uint64(monotonicNs())&((1<<30)-1), 6)
	rnd := encodeBase32(randomBits(50), 10)
	return seq + rnd
}

var (
	traceIDRe = sync.OnceValue(func() *regexp.Regexp {
		return regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{26}$`)
	})
	frameIDRe = sync.OnceValue(func() *regexp.Regexp {
		return regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{16}$`)
	})
)

func IsTraceID(s string) bool { return traceIDRe().MatchString(s) }

func IsFrameID(s string) bool { return frameIDRe().MatchString(s) }

type NewFrameArgs struct {
	TraceID       string
	FrameID       string
	ParentFrameID string
	Stage         Stage
	Tool          string
	TsStartNs     int64
	TsEndNs       int64
	RuleID        string
	FFIFn         string
	Result        Result
	Error         *FrameError
	InputPreview  string
	PayloadURI    string
}

func MakeFrame(a NewFrameArgs) Frame {
	f := Frame{
		TraceID:       a.TraceID,
		FrameID:       a.FrameID,
		ParentFrameID: a.ParentFrameID,
		Stage:         a.Stage,
		TsStartNs:     fmt.Sprintf("%d", a.TsStartNs),
		TsEndNs:       fmt.Sprintf("%d", a.TsEndNs),
		Tool:          a.Tool,
		RuleID:        a.RuleID,
		FFIFn:         a.FFIFn,
		Result:        a.Result,
		Error:         a.Error,
		InputPreview:  a.InputPreview,
		PayloadURI:    a.PayloadURI,
	}
	f.SnapshotHash = ComputeFrameHash(f)
	return f
}
