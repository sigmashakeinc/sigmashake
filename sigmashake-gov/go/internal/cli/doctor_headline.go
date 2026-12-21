package cli

type doctorHeadlineInput struct {
	HookWired     bool
	DaemonRunning bool
	FailClosed    bool
	PolicyInvalid bool
	LastKnownGood bool
}

type doctorHeadline struct {
	State    string
	Degraded bool
	Reason   string
}

func computeDoctorHeadline(in doctorHeadlineInput) doctorHeadline {
	if !in.HookWired {
		return doctorHeadline{
			State:  "UNGUARDED",
			Reason: "Hook missing — tool calls are NOT being governed",
		}
	}
	if in.PolicyInvalid && !in.LastKnownGood {
		return doctorHeadline{
			State:  "UNGUARDED",
			Reason: "Policy invalid and no last-known-good ruleset — fail closed",
		}
	}
	if in.PolicyInvalid && in.LastKnownGood {
		return doctorHeadline{
			State:    "ARMED",
			Degraded: true,
			Reason:   "Policy files invalid — enforcing last-known-good from DB",
		}
	}
	if !in.DaemonRunning {
		if in.FailClosed {
			return doctorHeadline{
				State:    "ARMED",
				Degraded: true,
				Reason:   "Daemon down — fail-closed (calls refused, not healthy)",
			}
		}
		return doctorHeadline{
			State:  "UNGUARDED",
			Reason: "Daemon down — FAIL-OPEN (tool calls pass ungoverned)",
		}
	}
	return doctorHeadline{
		State:  "ARMED",
		Reason: "Intercepts wired, daemon up, policy valid",
	}
}
