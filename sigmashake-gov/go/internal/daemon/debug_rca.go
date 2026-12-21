package daemon

import (
	"strconv"
	"strings"
	"sync"

	"github.com/sigmashakeinc/ssg-go/internal/debugframe"
)

const (
	rcaPackMaxBytes = 3 * 1024
	rcaPackMaxCount = 100
	rcaTimelineMax  = 16
)

type rcaHypothesis struct {
	Cause      string   `json:"cause"`
	Confidence float64  `json:"confidence"`
	Evidence   []string `json:"evidence"`
}

type rcaStateRef struct {
	URI  string `json:"uri"`
	Hash string `json:"hash"`
}

type rcaTimelineItem struct {
	Stage      string `json:"stage"`
	Tool       string `json:"tool"`
	RuleID     string `json:"rule_id,omitempty"`
	Result     string `json:"result"`
	DurationNs int64  `json:"duration_ns"`
	FrameID    string `json:"frame_id"`
}

type rcaPack struct {
	ID                   string            `json:"id"`
	TsMs                 int64             `json:"ts_ms"`
	Severity             string            `json:"severity"`
	Summary              string            `json:"summary"`
	TraceID              string            `json:"trace_id,omitempty"`
	Hypothesis           []rcaHypothesis   `json:"hypothesis"`
	Timeline             []rcaTimelineItem `json:"timeline"`
	SuggestedNextActions []string          `json:"suggested_next_actions"`
	StateSnapshot        []rcaStateRef     `json:"state_snapshot"`
	PackHash             string            `json:"pack_hash"`
	ByteSize             int               `json:"byte_size"`
}

const (
	rcaCritical = "critical"
	rcaHigh     = "high"
	rcaMedium   = "medium"
	rcaLow      = "low"
)

type rcaStore struct {
	mu      sync.Mutex
	packs   map[string]rcaPack
	ordered []string
}

func (s *rcaStore) put(p rcaPack) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.packs == nil {
		s.packs = make(map[string]rcaPack, rcaPackMaxCount)
	}
	s.packs[p.ID] = p
	s.ordered = append(s.ordered, p.ID)
	for len(s.ordered) > rcaPackMaxCount {
		delete(s.packs, s.ordered[0])
		s.ordered = s.ordered[1:]
	}
}

func (s *rcaStore) latest() (rcaPack, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.ordered) - 1; i >= 0; i-- {
		if p, ok := s.packs[s.ordered[i]]; ok {
			return p, true
		}
	}
	return rcaPack{}, false
}

func (s *rcaStore) byTraceID(traceID string) (rcaPack, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.ordered) - 1; i >= 0; i-- {
		if p, ok := s.packs[s.ordered[i]]; ok && p.TraceID == traceID {
			return p, true
		}
	}
	return rcaPack{}, false
}

func (s *rcaStore) byID(id string) (rcaPack, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.packs[id]
	return p, ok
}

func (s *rcaStore) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.packs)
}

func (s *rcaStore) clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.packs = nil
	s.ordered = nil
}

func rcaDeriveSeverity(frames []debugframe.Frame) string {
	errorCount := 0
	for _, f := range frames {
		if f.Result == debugframe.ResultError {
			errorCount++
		}
	}
	switch {
	case errorCount >= 3:
		return rcaCritical
	case errorCount >= 1:
		return rcaHigh
	}
	for _, f := range frames {
		if f.Stage == debugframe.StageDecide && strings.HasPrefix(f.RuleID, "native-") {
			return rcaMedium
		}
	}
	return rcaLow
}

func rcaCompactTimeline(frames []debugframe.Frame) []rcaTimelineItem {
	if len(frames) > rcaTimelineMax {
		frames = frames[len(frames)-rcaTimelineMax:]
	}
	out := make([]rcaTimelineItem, 0, len(frames))
	for _, f := range frames {
		out = append(out, rcaTimelineItem{
			Stage:      string(f.Stage),
			Tool:       f.Tool,
			RuleID:     f.RuleID,
			Result:     string(f.Result),
			DurationNs: f.DurationNs(),
			FrameID:    f.FrameID,
		})
	}
	return out
}

func rcaBuildHypotheses(frames []debugframe.Frame) []rcaHypothesis {
	out := make([]rcaHypothesis, 0, 2)

	for i := len(frames) - 1; i >= 0; i-- {
		f := frames[i]
		if f.Result == debugframe.ResultError && f.Error != nil {
			out = append(out, rcaHypothesis{
				Cause:      f.Error.Type + " at " + string(f.Stage) + ": " + f.Error.Message,
				Confidence: 0.75,
				Evidence: []string{
					"frame " + f.FrameID,
					"stage=" + string(f.Stage),
					"tool=" + f.Tool,
				},
			})
			break
		}
	}

	for i := len(frames) - 1; i >= 0; i-- {
		f := frames[i]
		if f.Stage != debugframe.StageDecide {
			continue
		}
		if strings.HasPrefix(f.RuleID, "native-") {
			out = append(out, rcaHypothesis{
				Cause:      "Native guard fired: " + f.RuleID,
				Confidence: 0.9,
				Evidence:   []string{"rule=" + f.RuleID, "tool=" + f.Tool},
			})
		}
		break
	}

	if len(out) == 0 {
		out = append(out, rcaHypothesis{
			Cause:      "No structured error; review timeline for anomalies.",
			Confidence: 0.2,
			Evidence:   []string{},
		})
	}
	return out
}

func rcaSummarize(frames []debugframe.Frame) string {
	if len(frames) == 0 {
		return "Empty trace"
	}
	for _, f := range frames {
		if f.Result == debugframe.ResultError && f.Error != nil {
			return f.Error.Type + " in " + string(f.Stage) + " for " + f.Tool + ": " + f.Error.Message
		}
	}
	for _, f := range frames {
		if f.Stage == debugframe.StageDecide && f.RuleID != "" {
			return f.Tool + " → " + string(f.Result) + " via rule " + f.RuleID
		}
	}
	return "Trace " + frames[0].TraceID + " (" + strconv.Itoa(len(frames)) + " frames)"
}

type rcaComposeArgs struct {
	TraceID   string
	ExtraRefs []rcaStateRef
}

func (s *rcaStore) composeRcaPack(
	frames []debugframe.Frame, args rcaComposeArgs, nowMs int64,
) (rcaPack, bool) {
	if len(frames) == 0 {
		return rcaPack{}, false
	}

	timeline := rcaCompactTimeline(frames)
	refs := append([]rcaStateRef{
		{URI: "ssg://frames/" + args.TraceID, Hash: debugframe.FastHash(frames)},
		{URI: "ssg://daemon/state", Hash: ""},
	}, args.ExtraRefs...)

	p := rcaPack{
		ID:         debugframe.NewTraceID(),
		TsMs:       nowMs,
		Severity:   rcaDeriveSeverity(frames),
		Summary:    rcaSummarize(frames),
		TraceID:    args.TraceID,
		Hypothesis: rcaBuildHypotheses(frames),
		Timeline:   timeline,
		SuggestedNextActions: []string{
			"./ssg debug snapshot ssg://frames/" + args.TraceID,
			"./ssg debug snapshot ssg://daemon/state",
		},
		StateSnapshot: refs,
	}

	p.PackHash = rcaPackHash(p)
	encoded := debugframe.CanonicalJSON(p)
	for len(encoded) > rcaPackMaxBytes && len(p.Timeline) > 0 {
		p.Timeline = p.Timeline[1:]
		p.PackHash = rcaPackHash(p)
		encoded = debugframe.CanonicalJSON(p)
	}
	p.ByteSize = len(encoded)

	s.put(p)
	return p, true
}

func rcaPackHash(p rcaPack) string {
	p.PackHash = ""
	p.ByteSize = 0
	return debugframe.FastHash(p)
}
