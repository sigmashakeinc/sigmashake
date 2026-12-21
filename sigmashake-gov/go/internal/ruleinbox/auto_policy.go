package ruleinbox

import "time"

const AutoGraceSeconds = 600

const (
	AutoReasonEligible         = "eligible"
	AutoReasonToggleOff        = "toggle-off"
	AutoReasonPaused           = "paused"
	AutoReasonNotInstall       = "not-install"
	AutoReasonReviewRequired   = "review-required"
	AutoReasonNotBulkSafe      = "not-bulk-safe"
	AutoReasonWouldRevert      = "would-revert"
	AutoReasonLoosensGuard     = "loosens-guard"
	AutoReasonDestructive      = "destructive"
	AutoReasonKernel           = "kernel"
	AutoReasonAsk              = "ask"
	AutoReasonKnowledgeOnly    = "knowledge-only"
	AutoReasonNoEvidence       = "no-evidence"
	AutoReasonLowEvidence      = "low-evidence"
	AutoReasonOnHold           = "on-hold"
	AutoReasonAlreadyAttempted = "already-attempted"
	AutoReasonAttemptLimit     = "attempt-limit"
	AutoReasonInGrace          = "in-grace"
)

type AutoInput struct {
	FirstSeen      time.Time
	Now            time.Time
	Grace          time.Duration
	Evidence       Evidence
	Bucket         string
	Enabled        bool
	Paused         bool
	BulkSafe       bool
	ReviewRequired bool
	WouldRevert    bool
	Loosens        bool
	Destructive    bool
	Kernel         bool
	Ask            bool
	KnowledgeOnly  bool
	Hold           bool
	Attempted      bool
	AttemptLimit   bool
}

type AutoVerdict struct {
	Eligible  bool
	Reason    string
	InstallAt time.Time
}

func DecideAuto(in AutoInput) AutoVerdict {
	if r := autoRefusal(in); r != "" {
		return AutoVerdict{Reason: r}
	}
	if in.FirstSeen.IsZero() {
		return AutoVerdict{Reason: AutoReasonInGrace}
	}
	at := in.FirstSeen.Add(in.Grace)
	if in.Now.Before(at) {
		return AutoVerdict{Reason: AutoReasonInGrace, InstallAt: at}
	}
	return AutoVerdict{Eligible: true, Reason: AutoReasonEligible, InstallAt: at}
}

type autoCheck struct {
	refuse func(in AutoInput) bool
	reason string
}

var autoChecks = []autoCheck{
	{func(in AutoInput) bool { return !in.Enabled }, AutoReasonToggleOff},
	{func(in AutoInput) bool { return in.Paused }, AutoReasonPaused},
	{func(in AutoInput) bool { return in.Bucket != BucketInstall }, AutoReasonNotInstall},
	{func(in AutoInput) bool { return in.KnowledgeOnly }, AutoReasonKnowledgeOnly},
	{func(in AutoInput) bool { return in.ReviewRequired }, AutoReasonReviewRequired},
	{func(in AutoInput) bool { return !in.BulkSafe }, AutoReasonNotBulkSafe},
	{func(in AutoInput) bool { return in.WouldRevert }, AutoReasonWouldRevert},
	{func(in AutoInput) bool { return in.Loosens }, AutoReasonLoosensGuard},
	{func(in AutoInput) bool { return in.Destructive }, AutoReasonDestructive},
	{func(in AutoInput) bool { return in.Kernel }, AutoReasonKernel},
	{func(in AutoInput) bool { return in.Ask }, AutoReasonAsk},
	{func(in AutoInput) bool { return in.Evidence.WouldFire == nil }, AutoReasonNoEvidence},
	{func(in AutoInput) bool { return in.Evidence.Low }, AutoReasonLowEvidence},
	{func(in AutoInput) bool { return in.Hold }, AutoReasonOnHold},
	{func(in AutoInput) bool { return in.Attempted }, AutoReasonAlreadyAttempted},
	{func(in AutoInput) bool { return in.AttemptLimit }, AutoReasonAttemptLimit},
}

func autoRefusal(in AutoInput) string {
	for _, c := range autoChecks {
		if c.refuse(in) {
			return c.reason
		}
	}
	return ""
}
