package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/mattn/go-isatty"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/devbuild"
	"github.com/sigmashakeinc/ssg-go/internal/procreap"
	"github.com/sigmashakeinc/ssg-go/internal/server"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
	"github.com/spf13/cobra"
)

const (
	updateCheckIntervalMS = 24 * 60 * 60 * 1000
	updateNoticeTimeout   = 3 * time.Second
)

type updateCheckState struct {
	LastChecked   int64  `json:"last_checked"`
	LatestVersion string `json:"latest_version"`
	HintShownAt   int64  `json:"hint_shown_at,omitempty"`

	Notice *server.UpdateNotice `json:"notice,omitempty"`
}

func loadUpdateCheckState() *updateCheckState {
	raw, err := os.ReadFile(config.Path("update-check.json"))
	if err != nil {
		return nil
	}
	var s updateCheckState
	if json.Unmarshal(raw, &s) != nil {
		return nil
	}
	if s.LatestVersion == "" || s.LastChecked <= 0 {
		return nil
	}
	return &s
}

func saveUpdateCheckState(s updateCheckState) {
	p := config.Path("update-check.json")
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return
	}
	b = append(b, '\n')
	tmp := p + ".tmp"
	if os.WriteFile(tmp, b, 0o644) != nil {
		return
	}
	_ = os.Rename(tmp, p)
}

const updatePendingRestartFile = "update-pending-restart.json"

type updatePendingRestart struct {
	Version    string `json:"version"`
	ServePID   int    `json:"serve_pid"`
	Supervisor string `json:"supervisor,omitempty"`
}

func updateRecordPendingRestart(version string, servePID int, supervisor string) {
	p := config.Path(updatePendingRestartFile)
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	b, err := json.Marshal(updatePendingRestart{Version: version, ServePID: servePID, Supervisor: supervisor})
	if err != nil {
		return
	}
	tmp := p + ".tmp"
	if os.WriteFile(tmp, append(b, '\n'), 0o644) != nil {
		return
	}
	_ = os.Rename(tmp, p)
}

func updatePendingRestartHint(supervisor string) string {
	switch {
	case supervisor == "":
		return "Stop ssg serve, then restart it: ssg serve"
	case strings.HasPrefix(supervisor, "systemd --user "):
		return "Restart it: systemctl --user restart " + strings.TrimPrefix(supervisor, "systemd --user ")
	case supervisor == "launchd":
		return "Restart it: launchctl kickstart -k gui/$(id -u)/" + serveServiceDarwinLabel
	default:
		return "Restart it through its supervisor: " + supervisor
	}
}

func updateClearPendingRestart() {
	_ = os.Remove(config.Path(updatePendingRestartFile))
}

func updatePendingRestartIsStale(s updatePendingRestart) bool {
	h, ok := updateProbeServeHealth(updateApplyTargetPort)
	if !ok || h.pid != s.ServePID || h.version == "" {
		return false
	}
	return !updateIsNewerVersion(h.version, s.Version)
}

func loadUpdatePendingRestart() *updatePendingRestart {
	p := config.Path(updatePendingRestartFile)
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var s updatePendingRestart
	if json.Unmarshal(raw, &s) != nil || s.Version == "" || s.ServePID <= 0 {
		return nil
	}
	if !procAlive(s.ServePID) || updatePendingRestartIsStale(s) {
		_ = os.Remove(p)
		return nil
	}
	return &s
}

func noticeIsNewerVersion(current, latest string) bool {
	if devbuild.IsVersion(current) {
		return false
	}
	return updateIsNewerVersion(current, latest)
}

func noticeCoordinatorURL() string {
	return updateCDNLatestJSON
}

func fetchNoticeVersion() string {
	ver, _ := fetchNoticeManifest()
	return ver
}

func fetchNoticeManifest() (string, *server.UpdateNotice) {
	u := noticeCoordinatorURL()
	client := &http.Client{Timeout: updateNoticeTimeout}
	resp, err := client.Get(u) //nolint:noctx
	if err != nil {
		return "", nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", nil
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", nil
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(body, &obj) != nil {
		return "", nil
	}
	var ver string
	if json.Unmarshal(obj["version"], &ver) != nil || ver == "" {
		return "", nil
	}
	var raw server.UpdateNotice
	if json.Unmarshal(obj["notice"], &raw) != nil {
		return ver, nil
	}
	return ver, sanitizeUpdateNotice(&raw)
}

const (
	updateNoticeSeenFile = "update-notice-seen.json"
	updateNoticeMaxText  = 400
	updateNoticeMaxSeen  = 20
)

var updateNoticeIDRe = lazyRe(`^[A-Za-z0-9._-]{1,64}$`)

func updateNoticeClean(s string, limit int) string {
	var b strings.Builder
	n := 0
	for _, r := range strings.TrimSpace(s) {
		if n >= limit {
			break
		}
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) {
			r = ' '
		}
		b.WriteRune(r)
		n++
	}
	return strings.TrimSpace(b.String())
}

func sanitizeUpdateNotice(n *server.UpdateNotice) *server.UpdateNotice {
	if n == nil || !updateNoticeIDRe().MatchString(n.ID) {
		return nil
	}
	text := updateNoticeClean(n.Text, updateNoticeMaxText)
	if text == "" {
		return nil
	}
	out := &server.UpdateNotice{ID: n.ID, Text: text}
	if u := updateNoticeClean(n.URL, 200); strings.HasPrefix(u, "https://") && !strings.Contains(u, " ") {
		out.URL = u
	}
	return out
}

var freshNoticeVal atomic.Pointer[server.UpdateNotice]

func currentUpdateNotice() *server.UpdateNotice {
	if n := freshNoticeVal.Load(); n != nil {
		return n
	}
	if st := loadUpdateCheckState(); st != nil {
		if n := sanitizeUpdateNotice(st.Notice); n != nil {
			return n
		}
	}
	return server.BuiltinUpdateNotice()
}

func init() {
	server.UpdateNoticeProvider = currentUpdateNotice
}

type updateNoticeSeenDoc struct {
	IDs []string `json:"ids"`
}

func loadUpdateNoticeSeen() []string {
	raw, err := os.ReadFile(config.Path(updateNoticeSeenFile))
	if err != nil {
		return nil
	}
	var v updateNoticeSeenDoc
	if json.Unmarshal(raw, &v) != nil {
		return nil
	}
	return v.IDs
}

func updateNoticeSeen(id string) bool {
	for _, s := range loadUpdateNoticeSeen() {
		if s == id {
			return true
		}
	}
	return false
}

func updateMarkNoticeSeen(id string) {
	ids := append(loadUpdateNoticeSeen(), id)
	if len(ids) > updateNoticeMaxSeen {
		ids = ids[len(ids)-updateNoticeMaxSeen:]
	}
	p := config.Path(updateNoticeSeenFile)
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	b, err := json.Marshal(updateNoticeSeenDoc{IDs: ids})
	if err != nil {
		return
	}
	tmp := p + ".tmp"
	if os.WriteFile(tmp, append(b, '\n'), 0o644) != nil {
		return
	}
	_ = os.Rename(tmp, p)
}

func printOpenSourceNotice() {
	if updateIsDevBuild() || os.Getenv("SSG_MAS") == "1" {
		return
	}
	n := currentUpdateNotice()
	if updateNoticeSeen(n.ID) {
		return
	}
	fmt.Fprintf(os.Stderr, "\n[ssg] %s\n", n.Text)
	if n.URL != "" && !strings.Contains(n.Text, n.URL) {
		fmt.Fprintf(os.Stderr, "[ssg] More: %s\n", n.URL)
	}
	updateMarkNoticeSeen(n.ID)
}

var pendingNoticeVal atomic.Pointer[string]

func getPendingNotice() string {
	if p := pendingNoticeVal.Load(); p != nil {
		return *p
	}
	return ""
}

func setPendingNotice(v string) {
	pendingNoticeVal.Store(&v)
}

var pendingRestart *updatePendingRestart

var noticeSuppressedCmds = map[string]bool{
	"hook":         true,
	"eval":         true,
	"mcp-server":   true,
	"audit-worker": true,
	"probe":        true,
}

var updateNoticeStdoutIsTTY = func() bool {
	f, ok := any(os.Stdout).(*os.File)
	return ok && isatty.IsTerminal(f.Fd())
}

func shouldPrintUpdateNotice(command string) bool {
	if noticeSuppressedCmds[command] {
		return false
	}
	return updateNoticeStdoutIsTTY()
}

func noticeCommandTreeKey(cmd *cobra.Command) string {
	for p := cmd; p != nil; p = p.Parent() {
		if noticeSuppressedCmds[p.Name()] {
			return p.Name()
		}
	}
	if cmd == nil {
		return ""
	}
	return cmd.Name()
}

var updateDevBuildFlag = ""

func updateIsDevPlaceholderVersion(v string) bool {
	return v == "0.0.0-dev" || strings.HasPrefix(v, "0.0.0-dev+")
}

func updateIsDevBuild() bool {
	return updateDevBuildFlag == "1" ||
		updateIsDevPlaceholderVersion(Version) ||
		strings.HasSuffix(Version, "-dev") ||
		devbuild.IsVersion(Version)
}

func scheduleUpdateCheck() {
	if os.Getenv("SSG_NO_UPDATE_CHECK") != "" {
		return
	}
	if os.Getenv("SSG_MAS") == "1" {
		return
	}
	if updateIsDevBuild() {
		return
	}

	pendingRestart = loadUpdatePendingRestart()

	state := loadUpdateCheckState()
	now := time.Now().UnixMilli()

	if state != nil && noticeIsNewerVersion(Version, state.LatestVersion) {
		setPendingNotice(state.LatestVersion)
	}

	isStale := state == nil || (now-state.LastChecked) > updateCheckIntervalMS

	if isStale {
		go func() {
			if latest, notice := fetchNoticeManifest(); latest != "" {
				freshNoticeVal.Store(notice)
				saveUpdateCheckState(updateCheckState{
					LastChecked:   time.Now().UnixMilli(),
					LatestVersion: latest,
					Notice:        notice,
				})
				if noticeIsNewerVersion(Version, latest) {
					setPendingNotice(latest)
				}
			}
		}()
	}
}

var updateAutoSpawnFn = defaultUpdateAutoSpawn

func defaultUpdateAutoSpawn(exe string, args []string, env []string) error {
	cmd := exec.Command(exe, args...)
	cmd.Env = env
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	winhide.Hide(cmd)
	serveDetach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	pid := cmd.Process.Pid
	_ = cmd.Process.Release()
	procreap.Watch(pid)
	return nil
}

func updateAutoEnvWithScheduler() []string {
	src := os.Environ()
	out := make([]string, 0, len(src)+2)
	for _, kv := range src {
		if strings.HasPrefix(kv, "SSG_UPDATE_INVOKED_BY=") || strings.HasPrefix(kv, "SSG_AUTO_UPDATE_OK=") {
			continue
		}
		out = append(out, kv)
	}
	out = append(out, "SSG_UPDATE_INVOKED_BY=scheduler", "SSG_AUTO_UPDATE_OK=1")
	return out
}

func maybeSpawnAutoUpdate(command string) {
	if getPendingNotice() == "" {
		return
	}
	if updateStandaloneSigningBlocked() {
		return
	}
	if updateAutoSpawnEnvSuppressed(command) {
		return
	}
	if !config.UpdateAutoEnabled() {
		return
	}
	if !config.AutoUpdateOK() && os.Getenv("SSG_AUTO_UPDATE_OK") != "1" {
		return
	}
	if config.AutoUpdateHold() {
		return
	}
	_ = updateAutoSpawnFn(updateExecPath(), []string{"update", "--auto"}, updateAutoEnvWithScheduler())
}

func updateAutoSpawnEnvSuppressed(command string) bool {
	return server.ReexecHandoffPending() ||
		os.Getenv("SSG_NO_UPDATE_CHECK") != "" ||
		os.Getenv("SSG_MAS") == "1" ||
		os.Getenv("SSG_UPDATE_INVOKED_BY") == "scheduler" ||
		noticeSuppressedCmds[command]
}

func printUpdateNotice(command string) {
	notice := getPendingNotice()
	if !shouldPrintUpdateNotice(command) {
		return
	}
	printOpenSourceNotice()
	if notice == "" && pendingRestart == nil {
		return
	}
	if pr := pendingRestart; pr != nil {
		printNoticeBox(
			fmt.Sprintf("  ssg %s is installed, but the dashboard (pid %d) runs an old build  ", pr.Version, pr.ServePID),
			"  "+updatePendingRestartHint(pr.Supervisor)+"  ",
		)
	}
	if notice == "" {
		return
	}
	if updateStandaloneSigningBlocked() {
		printSigningBlockedHint(notice)
		return
	}
	latest := notice
	channel := updateReadChannel()
	channelLabel := ""
	if channel == "unstable" {
		channelLabel = " (unstable)"
	}

	printNoticeBox(
		fmt.Sprintf("  ssg %s%s is available  (you have %s)  ", latest, channelLabel, Version),
		"  Run: ssg update  ",
	)
}

func updateSigningBlockedHintDue(state *updateCheckState, nowMS int64) bool {
	if state == nil || state.HintShownAt <= 0 {
		return true
	}
	return nowMS-state.HintShownAt > updateCheckIntervalMS
}

func printSigningBlockedHint(latest string) {
	state := loadUpdateCheckState()
	now := time.Now().UnixMilli()
	if !updateSigningBlockedHintDue(state, now) {
		return
	}
	fmt.Fprintf(os.Stderr,
		"[ssg] ssg %s is available, but this build cannot verify updates. Reinstall to update: %s\n",
		latest, updateSigningReinstallHint)
	if state != nil {
		state.HintShownAt = now
		saveUpdateCheckState(*state)
	}
}

func printNoticeBox(line1, line2 string) {
	inner := len(line1)
	if len(line2) > inner {
		inner = len(line2)
	}
	pad := func(s string) string {
		if len(s) >= inner {
			return s
		}
		var b strings.Builder
		b.Grow(inner)
		b.WriteString(s)
		for b.Len() < inner {
			b.WriteByte(' ')
		}
		return b.String()
	}

	tl, tr, bl, br, h, v := "╭", "╮", "╰", "╯", "─", "│"

	if os.Getenv("TERM") == "" && os.Getenv("WT_SESSION") == "" {
		tl, tr, bl, br, h, v = "+", "+", "+", "+", "-", "|"
	}

	var barBuilder strings.Builder
	barBuilder.Grow(inner * len(h))
	for i := 0; i < inner; i++ {
		barBuilder.WriteString(h)
	}
	bar := barBuilder.String()

	fmt.Fprintf(os.Stderr, "\n%s%s%s\n%s%s%s\n%s%s%s\n%s%s%s\n",
		tl, bar, tr,
		v, pad(line1), v,
		v, pad(line2), v,
		bl, bar, br,
	)
}
