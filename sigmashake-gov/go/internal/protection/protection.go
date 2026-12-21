package protection

const (
	StateProtected = "protected"
	StateAttention = "attention"
	StateOffline   = "offline"

	ReasonDaemonOffline       = "daemon_offline"
	ReasonDashboardOffline    = "dashboard_offline"
	ReasonModeNotOn           = "mode_not_on"
	ReasonAdapterMissing      = "adapter_missing"
	ReasonAdapterUnhealthy    = "adapter_unhealthy"
	ReasonRulesMissing        = "rules_missing"
	ReasonPendingApprovals    = "pending_approvals"
	ReasonDaemonDegraded      = "daemon_degraded"
	ReasonSetupAttention      = "setup_attention"
	ReasonMaintenanceCritical = "maintenance_critical"
	ReasonMaintenanceWarning  = "maintenance_warning"
)

//goperf:ignore GP001 wire key order
type Signals struct {
	DaemonStatus        string `json:"daemon_status"`
	DashboardAlive      bool   `json:"dashboard_alive"`
	Mode                string `json:"mode"`
	ActiveAdapter       string `json:"active_adapter"`
	AdapterHealthy      bool   `json:"adapter_healthy"`
	RulesTotal          int    `json:"rules_total"`
	PendingApprovals    int    `json:"pending_approvals"`
	SetupOverall        string `json:"setup_overall"`
	MaintenanceCritical int    `json:"maintenance_critical"`
	MaintenanceWarning  int    `json:"maintenance_warning"`
}

type Report struct {
	State      string   `json:"state"`
	Label      string   `json:"label"`
	Title      string   `json:"title"`
	Detail     string   `json:"detail"`
	NextAction string   `json:"next_action"`
	Signals    Signals  `json:"signals"`
	Reasons    []string `json:"reasons"`
}

func Evaluate(signals Signals) Report {
	signals = normalizeSignals(signals)
	reasons := protectionReasons(signals)

	if hasReason(reasons, ReasonDaemonOffline) || hasReason(reasons, ReasonDashboardOffline) {
		return Report{
			State:      StateOffline,
			Label:      "Offline",
			Title:      "Protection offline",
			Detail:     "SSG cannot confirm local enforcement while the daemon or dashboard service is down.",
			NextAction: offlineNextAction(signals, reasons),
			Signals:    signals,
			Reasons:    reasons,
		}
	}

	if len(reasons) > 0 {
		return attentionReport(signals, reasons)
	}

	return Report{
		State:      StateProtected,
		Label:      "Protected",
		Title:      "SSG is enforcing",
		Detail:     "SSG is on and checking every AI-agent tool call for this project.",
		NextAction: "No action needed. SigmaShake will interrupt only when an action is risky.",
		Signals:    signals,
		Reasons:    []string{},
	}
}

func offlineNextAction(signals Signals, reasons []string) string {
	daemonOffline := hasReason(reasons, ReasonDaemonOffline)
	dashboardOffline := hasReason(reasons, ReasonDashboardOffline)
	if daemonOffline && !dashboardOffline && signals.DashboardAlive {
		return "The dashboard (ssg serve) is running, but it did not auto-start the daemon. " +
			"Run `ssg daemon` from a terminal, then refresh. If that keeps failing, run `ssg status` " +
			"and check the daemon log path it prints."
	}
	return "Start SigmaShake Desktop again, or run `ssg daemon` and `ssg serve`, then refresh."
}

func normalizeSignals(signals Signals) Signals {
	if signals.Mode == "" {
		signals.Mode = "on"
	}
	if signals.SetupOverall == "" {
		signals.SetupOverall = "ok"
	}
	if signals.DaemonStatus == "" {
		signals.DaemonStatus = "stopped"
	}
	return signals
}

func protectionReasons(signals Signals) []string {
	reasons := []string{}
	add := func(reason string) {
		if !hasReason(reasons, reason) {
			reasons = append(reasons, reason)
		}
	}

	for _, reason := range serviceReasons(signals) {
		add(reason)
	}
	for _, reason := range setupReasons(signals) {
		add(reason)
	}
	return reasons
}

func serviceReasons(signals Signals) []string {
	var out []string
	switch signals.DaemonStatus {
	case "running":
	case "degraded":
		out = append(out, ReasonDaemonDegraded)
	default:
		out = append(out, ReasonDaemonOffline)
	}
	if !signals.DashboardAlive {
		out = append(out, ReasonDashboardOffline)
	}
	if signals.Mode != "on" {
		out = append(out, ReasonModeNotOn)
	}
	return out
}

func setupReasons(signals Signals) []string {
	var out []string
	if signals.ActiveAdapter == "" {
		out = append(out, ReasonAdapterMissing)
	} else if !signals.AdapterHealthy {
		out = append(out, ReasonAdapterUnhealthy)
	}
	if signals.RulesTotal == 0 {
		out = append(out, ReasonRulesMissing)
	}
	if signals.PendingApprovals > 0 {
		out = append(out, ReasonPendingApprovals)
	}
	if signals.SetupOverall != "ok" {
		out = append(out, ReasonSetupAttention)
	}
	if signals.MaintenanceCritical > 0 {
		out = append(out, ReasonMaintenanceCritical)
	}
	if signals.MaintenanceWarning > 0 {
		out = append(out, ReasonMaintenanceWarning)
	}
	return out
}

func attentionReport(signals Signals, reasons []string) Report {
	title := "Protection needs review"
	detail := "Core enforcement is present, but one or more setup checks need attention."
	next := "Review the failed check below and follow its copy-paste fix."

	switch firstActionReason(reasons) {
	case ReasonModeNotOn:
		title = "Turn protection back on"
		detail = "SSG is installed, but the current mode weakens or disables enforcement."
		next = "Run `ssg on`, then refresh."
	case ReasonAdapterMissing:
		title = "Connect your AI agent"
		detail = "SSG is running, but no active AI-agent adapter is selected for this project."
		next = "Run `ssg init --client=<your-agent>` or use Quick Setup."
	case ReasonAdapterUnhealthy:
		title = "Repair your AI-agent connection"
		detail = "An AI-agent adapter is selected, but SSG cannot confirm that its guardrail hook is healthy."
		next = "Re-run `ssg init --client=" + signals.ActiveAdapter + "` or choose a healthy adapter in Agents."
	case ReasonRulesMissing:
		title = "Install a safety baseline"
		detail = "The agent is connected, but there are no local or global rules to enforce yet."
		next = "Install the Balanced Protection preset from Rules or Hub."
	case ReasonPendingApprovals:
		title = "Review paused AI actions"
		detail = "Your AI agents are paused waiting for your decision."
		next = "Open Approvals and approve or deny each paused action."
	case ReasonDaemonDegraded:
		title = "Daemon needs review"
		detail = "The daemon is online but reporting trouble."
		next = "Open Monitor and review daemon health."
	case ReasonMaintenanceCritical, ReasonMaintenanceWarning:
		title = "Maintenance needs review"
		detail = "SSG found a maintenance item that may reduce protection quality."
		next = "Open Maintenance and resolve the highest-severity card."
	}

	return Report{
		State:      StateAttention,
		Label:      "Needs attention",
		Title:      title,
		Detail:     detail,
		NextAction: next,
		Signals:    signals,
		Reasons:    reasons,
	}
}

func firstActionReason(reasons []string) string {
	priority := []string{
		ReasonModeNotOn,
		ReasonAdapterMissing,
		ReasonAdapterUnhealthy,
		ReasonRulesMissing,
		ReasonPendingApprovals,
		ReasonDaemonDegraded,
		ReasonMaintenanceCritical,
		ReasonMaintenanceWarning,
		ReasonSetupAttention,
	}
	for _, want := range priority {
		if hasReason(reasons, want) {
			return want
		}
	}
	return ""
}

func hasReason(reasons []string, want string) bool {
	for _, reason := range reasons {
		if reason == want {
			return true
		}
	}
	return false
}
