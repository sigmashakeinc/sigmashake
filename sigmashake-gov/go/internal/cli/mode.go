package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/tomlupsert"
	"github.com/spf13/cobra"
)

type modeStateFile struct {
	Mode    string `json:"mode"`
	SetAt   int64  `json:"setAt"`
	RearmAt int64  `json:"rearmAt,omitempty"`
	SetBy   string `json:"setBy,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

var modeDurationRe = lazyRe(`(?i)^(\d+)\s*(s|m|h|d)?$`)

func modeParseDuration(input string) (int64, bool) {
	m := modeDurationRe().FindStringSubmatch(strings.TrimSpace(input))
	if m == nil {
		return 0, false
	}
	n, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil || n <= 0 {
		return 0, false
	}
	unit := strings.ToLower(m[2])
	if unit == "" {
		unit = "s"
	}
	switch unit {
	case "s":
		return n * 1_000, true
	case "m":
		return n * 60_000, true
	case "h":
		return n * 3_600_000, true
	case "d":
		return n * 86_400_000, true
	default:
		return 0, false
	}
}

func modeFmtRearm(ms int64) string {
	return time.UnixMilli(ms).Format("15:04")
}

func modeReadFull() modeStateFile {
	def := modeStateFile{Mode: "on", SetAt: 0}
	data, err := os.ReadFile(config.Path("mode-state.json"))
	if err != nil {
		return def
	}
	var raw struct {
		Mode    string  `json:"mode"`
		SetAt   float64 `json:"setAt"`
		RearmAt float64 `json:"rearmAt"`
		SetBy   string  `json:"setBy"`
		Reason  string  `json:"reason"`
	}
	if json.Unmarshal(data, &raw) != nil {
		return def
	}
	if !modeIsValid(raw.Mode) {
		return def
	}
	st := modeStateFile{Mode: raw.Mode, SetAt: int64(raw.SetAt)}
	if raw.RearmAt > 0 {
		st.RearmAt = int64(raw.RearmAt)
	}
	if modeIsValidSetBy(raw.SetBy) {
		st.SetBy = raw.SetBy
	}
	if raw.Reason != "" {
		st.Reason = raw.Reason
	}
	now := time.Now().UnixMilli()
	if st.RearmAt != 0 && now >= st.RearmAt {
		return modeStateFile{Mode: "on", SetAt: st.SetAt}
	}
	return st
}

func modeIsValid(v string) bool {
	switch v {
	case "on", "soft", "audit", "off":
		return true
	}
	return false
}

func modeIsValidSetBy(v string) bool {
	switch v {
	case "cli", "dashboard", "api", "rearm":
		return true
	}
	return false
}

func modeWriteState(state modeStateFile) error {
	p := config.Path("mode-state.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(p, string(b)+"\n")
}

func modeFlip(mode, forFlag, reason string, jsonOut bool) error {
	if err := modeRefuseLowering(mode, jsonOut); err != nil {
		return err
	}
	rearmAt, err := modeRearmFromFlag(mode, forFlag)
	if err != nil {
		return err
	}

	now := time.Now().UnixMilli()
	state := modeStateFile{
		Mode:  mode,
		SetAt: now,
		SetBy: "cli",
	}
	if rearmAt != 0 {
		state.RearmAt = rearmAt
	}
	if reason != "" {
		state.Reason = reason
	}
	if err := modeWriteState(state); err != nil {
		return fmt.Errorf("mode: %w", err)
	}

	if jsonOut {
		b, _ := json.MarshalIndent(state, "", "  ")
		fmt.Println(string(b))
		return nil
	}

	modePrintFlip(mode, rearmAt)
	return nil
}

func modeRearmFromFlag(mode, forFlag string) (int64, error) {
	if mode == "on" || forFlag == "" {
		return 0, nil
	}
	ms, ok := modeParseDuration(forFlag)
	if !ok {
		return 0, fmt.Errorf("ssg %s: invalid --for value '%s'.\nExamples: --for=30s, --for=15m, --for=1h, --for=2d.", mode, forFlag)
	}
	return time.Now().UnixMilli() + ms, nil
}

func modePrintFlip(mode string, rearmAt int64) {
	until := ""
	if rearmAt != 0 {
		until = " until " + modeFmtRearm(rearmAt)
	}
	switch mode {
	case "on":
		fmt.Println("SSG: ON - normal evaluation resumed.")
	case "soft":
		fmt.Printf("SSG: SOFT - blocks downgraded to prompts, prompts downgraded to logs%s.\n", until)
		fmt.Println("  Re-enable strict enforcement: ssg on")
	case "audit":
		fmt.Printf("SSG: AUDIT - rules logged, nothing blocked or prompted%s.\n", until)
		fmt.Println("  Re-enable enforcement: ssg on")
	case "off":
		fmt.Printf("SSG: OFF - evaluator short-circuiting to allow%s.\n", until)
		fmt.Println("  Re-enable enforcement: ssg on")
	}
}

func modeRefuseLowering(mode string, jsonOut bool) error {
	if mode == "on" {
		return nil
	}
	return requireHumanForLowering(jsonOut, "lower the SSG eval mode (mode "+mode+")")
}

func modeShow(jsonOut bool) error {
	state := modeReadFull()
	if jsonOut {
		b, _ := json.MarshalIndent(state, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	tail := ""
	if state.RearmAt != 0 && state.Mode != "on" {
		tail = " (rearms On at " + modeFmtRearm(state.RearmAt) + ")"
	}
	fmt.Printf("SSG: %s%s\n", strings.ToUpper(state.Mode), tail)
	return nil
}

func newModeCmd() *cobra.Command {
	var (
		forFlag string
		reason  string
		jsonOut bool
	)
	cmd := &cobra.Command{
		Use:   "mode [on|soft|audit|off]",
		Short: "Read or set the governance mode (on/soft/audit/off)",
		Long: "One-shot governance mode switches. Writes ~/.sigmashake/mode-state.json,\n" +
			"which the daemon's evaluator mtime-watches, so flips take effect on the\n" +
			"next tool call without a daemon restart. Bare `ssg mode` prints the\n" +
			"current effective mode.\n\n" +
			"  on    — normal evaluation (default).\n" +
			"  soft  — non-blocking: block→ask, ask→log.\n" +
			"  audit — keep matching, downgrade enforcement to logs.\n" +
			"  off   — short-circuit to allow before any rule runs.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if len(args) == 0 {
				return modeShow(jsonOut)
			}
			mode := strings.ToLower(args[0])
			if !modeIsValid(mode) {
				return fmt.Errorf("mode: unknown mode '%s'. Use one of: on, soft, audit, off", args[0])
			}
			return modeFlip(mode, forFlag, reason, jsonOut)
		},
	}
	modeAddFlags(cmd, &forFlag, &reason, &jsonOut)
	return cmd
}

func modeAddFlags(cmd *cobra.Command, forFlag, reason *string, jsonOut *bool) {
	f := cmd.Flags()
	f.StringVar(forFlag, "for", "", "Duration: 30s|15m|1h|2d — auto-rearm to On")
	f.StringVar(reason, "reason", "", "Attach a note to the state file")
	f.BoolVar(jsonOut, "json", false, "machine-readable JSON output")
}

func newOnCmd() *cobra.Command {
	var (
		forFlag string
		reason  string
		jsonOut bool
	)
	cmd := &cobra.Command{
		Use:   "on",
		Short: "Resume normal evaluation (mode → on)",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return modeFlip("on", forFlag, reason, jsonOut)
		},
	}
	modeAddFlags(cmd, &forFlag, &reason, &jsonOut)
	return cmd
}

func newSoftCmd() *cobra.Command {
	var (
		forFlag string
		reason  string
		jsonOut bool
	)
	cmd := &cobra.Command{
		Use:     "soft",
		Aliases: []string{"soft-mode"},
		Short:   "Non-blocking enforcement: block→ask, ask→log (mode → soft)",
		Args:    cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return modeFlip("soft", forFlag, reason, jsonOut)
		},
	}
	modeAddFlags(cmd, &forFlag, &reason, &jsonOut)
	return cmd
}

func newAuditModeCmd() *cobra.Command {
	var (
		forFlag string
		reason  string
		jsonOut bool
	)
	cmd := &cobra.Command{
		Use:     "audit-mode",
		Aliases: []string{"audit-only"},
		Short:   "Keep matching but downgrade enforcement to logs (mode → audit)",
		Args:    cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return modeFlip("audit", forFlag, reason, jsonOut)
		},
	}
	modeAddFlags(cmd, &forFlag, &reason, &jsonOut)
	return cmd
}

func newOffCmd() *cobra.Command {
	var (
		forFlag string
		reason  string
		jsonOut bool
	)
	cmd := &cobra.Command{
		Use:   "off",
		Short: "Short-circuit to allow before any rule runs (mode → off)",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return modeFlip("off", forFlag, reason, jsonOut)
		},
	}
	modeAddFlags(cmd, &forFlag, &reason, &jsonOut)
	return cmd
}

func bannerConfigPath() string {
	cwd, err := os.Getwd()
	if err == nil {
		if p := findConfigFile(cwd); p != "" {
			return p
		}
	}
	if cwd != "" {
		return filepath.Join(cwd, ".sigmashake", "config.toml")
	}
	return config.Path("config.toml")
}

func bannerReadEnabled(configPath string) bool {
	switch os.Getenv("SSG_SESSION_BANNER") {
	case "0":
		return false
	case "1":
		return true
	}
	enabled := true
	data, err := os.ReadFile(configPath)
	if err != nil {
		return enabled
	}
	lines := strings.Split(string(data), "\n")
	inHook := false
	for _, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			inHook = trimmed == "[hook]"
			continue
		}
		if !inHook {
			continue
		}
		if strings.HasPrefix(trimmed, "session_banner") {
			val := bannerParseTomlBool(trimmed)
			enabled = val != "false"
		}
	}
	return enabled
}

func bannerParseTomlBool(line string) string {
	idx := strings.Index(line, "=")
	if idx < 0 {
		return ""
	}
	v := strings.TrimSpace(line[idx+1:])
	v = strings.Trim(v, `"'`)
	return strings.ToLower(strings.TrimSpace(v))
}

func bannerWrite(configPath string, enabled bool) error {
	return tomlupsert.Upsert(configPath, "hook", "session_banner", strconv.FormatBool(enabled))
}

func newBannerCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "banner [on|off|status]",
		Short: "Toggle the SessionStart banner ([hook] session_banner)",
		Long: "Toggle the SessionStart banner (active-rule count + dashboard link) that\n" +
			"`ssg hook session-start` prints at the top of every session. Flips\n" +
			"[hook] session_banner in .sigmashake/config.toml — the same setting the\n" +
			"dashboard toggle and the SSG_SESSION_BANNER env var control.\n\n" +
			"  ssg banner            — show current state\n" +
			"  ssg banner status     — show current state\n" +
			"  ssg banner on         — enable the banner\n" +
			"  ssg banner off        — disable the banner",
		Args: cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			action := "status"
			if len(args) > 0 {
				action = strings.ToLower(args[0])
			}
			configPath := bannerConfigPath()

			switch action {
			case "status":
				bannerPrintStatus(configPath)
				return nil
			case "on", "off":
				return bannerSetEnabled(configPath, action == "on")
			default:
				return fmt.Errorf("ssg banner: unknown action '%s'. Use 'on', 'off', or 'status'.", action)
			}
		},
	}
	return cmd
}

func bannerPrintStatus(configPath string) {
	enabled := bannerReadEnabled(configPath)
	state := "off"
	if enabled {
		state = "on"
	}
	fmt.Printf("SessionStart banner: %s\n", state)
	if envPin := os.Getenv("SSG_SESSION_BANNER"); envPin == "0" || envPin == "1" {
		fmt.Printf("  (pinned by SSG_SESSION_BANNER=%s — env overrides config.toml)\n", envPin)
	}
	fmt.Printf("  Config: %s → [hook] session_banner\n", ".sigmashake/config.toml")
	fmt.Println("  Toggle: ssg banner on | ssg banner off")
}

func bannerSetEnabled(configPath string, enabled bool) error {
	if err := bannerWrite(configPath, enabled); err != nil {
		return fmt.Errorf("ssg banner: failed to write config — %w", err)
	}
	word := "disabled"
	if enabled {
		word = "enabled"
	}
	fmt.Printf("SessionStart banner %s (takes effect next session).\n", word)
	opposite := "1"
	if enabled {
		opposite = "0"
	}
	if os.Getenv("SSG_SESSION_BANNER") == opposite {
		fmt.Printf("  ⚠ SSG_SESSION_BANNER=%s is set and overrides config.toml; unset it for this change to take effect.\n", opposite)
	}
	return nil
}
