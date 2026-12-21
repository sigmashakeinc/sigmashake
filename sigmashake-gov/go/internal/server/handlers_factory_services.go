package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const (
	factoryChecksWait      = 1800 * time.Millisecond
	factoryBodyCapLarge    = 1 << 20
	factoryBodyCapSmall    = 64 << 10
	factoryVitalsFresh     = 10 * time.Second
	factoryEvalFresh       = 24 * time.Hour
	factorySocketDial      = 200 * time.Millisecond
	factorySweepFreshFor   = 5 * time.Minute
	factoryBundleCap       = 16 << 20
	factoryFactoryPluginID = "factory"
	factoryWorkspacePlugin = "workspace"
)

var (
	factoryVitalsURL       = "http://127.0.0.1:7914/api/vitals"
	factoryVitalsHealthURL = "http://127.0.0.1:7914/api/health"

	factoryExecutable = os.Executable
	factoryDialSocket = factoryDialSocketReal
)

type factoryProbeRow struct {
	id  string
	run func(context.Context) factoryServiceStatus
}

func factoryGuardRow(row factoryProbeRow) (out factoryServiceStatus) {
	defer func() {
		if rec := recover(); rec != nil {
			out = factoryServiceStatus{ID: row.id, Status: factoryCheckUnavailable, Detail: "panic"}
		}
	}()
	return row.run(context.Background())
}

func factoryRow(id, rawURL string, start time.Time, status, detail string) factoryServiceStatus {
	return factoryServiceStatus{
		ID: id, URL: factorySafeURL(rawURL), Status: status,
		LatencyMs: time.Since(start).Milliseconds(), Detail: factoryClampShort(detail),
	}
}

func factorySafeURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path}).String()
}

func factoryWord(s string) string {
	var b strings.Builder
	for _, c := range strings.ToLower(s) {
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.' {
			b.WriteRune(c)
			if b.Len() >= 32 {
				break
			}
		}
	}
	return b.String()
}

func factoryFetchDetail(err error) string {
	switch {
	case errors.Is(err, errFactoryTimeout):
		return "timeout"
	case errors.Is(err, errFactoryBadJSON):
		return "bad_json"
	case errors.Is(err, errFactoryTooLarge):
		return "body_too_large"
	case errors.Is(err, errFactoryURLRefused), errors.Is(err, errFactoryRedirect):
		return "url_refused"
	case errors.Is(err, errFactoryPanic):
		return "panic"
	}
	return "refused"
}

func factoryLocalGet(ctx context.Context, id, rawURL string, capBytes int64, out any, start time.Time) (row factoryServiceStatus, ok bool) {
	code, err := factoryFetchJSON(ctx, rawURL, capBytes, out)
	switch {
	case err != nil:
		return factoryRow(id, rawURL, start, factoryCheckUnavailable, factoryFetchDetail(err)), false
	case code < 200 || code > 299:
		return factoryRow(id, rawURL, start, factoryCheckUnavailable, "http_"+strconv.Itoa(code)), false
	}
	return factoryServiceStatus{}, true
}

func factoryCachedRow[T any](id, rawURL string, start time.Time, res factoryTTLResult[T],
	grade func(T) (string, string), onNone func(error) (string, string),
) factoryServiceStatus {
	if res.Source == factorySourceNone {
		status, detail := factoryCheckUnavailable, factoryFetchDetail(res.Err)
		switch {
		case res.Err == nil || errors.Is(res.Err, errFactoryPending):
			status, detail = factoryCheckUnknown, "probe pending"
		case onNone != nil:
			status, detail = onNone(res.Err)
		}
		return factoryRow(id, rawURL, start, status, detail)
	}
	status, detail := grade(res.Value)
	if res.Capped && status == factoryCheckOK {
		status = factoryCheckDegraded
	}
	if res.Source == factorySourceStale {
		detail = factoryJoinParts(detail, res.Note)
	}
	return factoryRow(id, rawURL, start, status, detail)
}

func factoryJoinParts(parts ...string) string {
	kept := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, "; ")
}

func factoryInProcReq(ctx context.Context, path string) *http.Request {
	req := &http.Request{Method: http.MethodGet, URL: &url.URL{Path: path}, Header: http.Header{}}
	return req.WithContext(ctx)
}

type factoryProbeWriter struct {
	hdr  http.Header
	code int
	n    int
	keep bool
	cap  int
	over bool
	buf  bytes.Buffer
}

func (w *factoryProbeWriter) Header() http.Header {
	if w.hdr == nil {
		w.hdr = http.Header{}
	}
	return w.hdr
}

func (w *factoryProbeWriter) WriteHeader(code int) {
	if w.code == 0 {
		w.code = code
	}
}

func (w *factoryProbeWriter) Write(b []byte) (int, error) {
	if w.code == 0 {
		w.code = http.StatusOK
	}
	w.n += len(b)
	if w.keep {
		if w.buf.Len()+len(b) > w.cap {
			w.over = true
		} else {
			w.buf.Write(b)
		}
	}
	return len(b), nil
}

type factoryVitalsBody struct {
	ForkBand  string `json:"fork_band"`
	SampledAt string `json:"sampled_at"`
}

type factoryVitalsHealth struct {
	Status string `json:"status"`
}

func factoryGradeVitals(v factoryVitalsBody, h factoryVitalsHealth) (status, detail string) {
	band, health := factoryWord(v.ForkBand), factoryWord(h.Status)
	if band == "" {
		return factoryCheckUnavailable, "missing_band"
	}
	sampleDetail := factoryVitalsSampleDetail(v.SampledAt)
	switch {
	case band == "storm":
		return factoryCheckFail, "band=storm"
	case health == "wedged":
		return factoryCheckFail, "health=wedged"
	case band != "ok":
		return factoryCheckDegraded, factoryJoinParts("band="+band, sampleDetail)
	case sampleDetail != "":
		return factoryCheckDegraded, sampleDetail
	case health != "ok":
		if health == "" {
			health = "missing"
		}
		return factoryCheckDegraded, "health=" + health
	}
	return factoryCheckOK, ""
}

func factoryVitalsSampleDetail(sampledAt string) string {
	sampled, err := time.Parse(time.RFC3339Nano, sampledAt)
	if err != nil {
		return "sample time unknown"
	}
	age := factoryMarkerNow().Sub(sampled)
	if age > factoryVitalsFresh {
		return "sample " + factoryAgeText(age) + " old"
	}
	if age < -factoryVitalsFresh {
		return "sample time is in the future"
	}
	return ""
}

func (r *Router) factorySvcVitals(ctx context.Context) factoryServiceStatus {
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, factoryProbeTimeout)
	defer cancel()
	var (
		v          factoryVitalsBody
		h          factoryVitalsHealth
		vErr, hErr error
		vCode      int
		hCode      int
		wg         sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		vCode, vErr = factoryFetchJSON(ctx, factoryVitalsURL, factoryBodyCapLarge, &v)
	}()
	go func() {
		defer wg.Done()
		hCode, hErr = factoryFetchJSON(ctx, factoryVitalsHealthURL, factoryBodyCapSmall, &h)
	}()
	wg.Wait()
	for _, f := range []struct {
		err  error
		code int
		pre  string
	}{{vErr, vCode, ""}, {hErr, hCode, "health "}} {
		switch {
		case f.err != nil:
			return factoryRow("vitals", factoryVitalsURL, start, factoryCheckUnavailable, f.pre+factoryFetchDetail(f.err))
		case f.code < 200 || f.code > 299:
			return factoryRow("vitals", factoryVitalsURL, start, factoryCheckUnavailable, f.pre+"http_"+strconv.Itoa(f.code))
		}
	}
	status, detail := factoryGradeVitals(v, h)
	return factoryRow("vitals", factoryVitalsURL, start, status, detail)
}

const (
	factoryBundleSame    = "same"
	factoryBundleDiffers = "differs"
	factoryBundleMissing = "missing"
)

func factoryBundleState(files [][2]string, embedded interface{ ReadFile(string) ([]byte, error) },
	hash func(func(string) ([]byte, bool)) (string, bool), distDir string,
) string {
	eGet := func(dest string) ([]byte, bool) {
		for _, p := range files {
			if p[1] == dest {
				b, err := embedded.ReadFile(p[0])
				return b, err == nil
			}
		}
		return nil, false
	}
	dGet := func(dest string) ([]byte, bool) {
		b, err := factoryReadCapped(filepath.Join(distDir, dest), factoryBundleCap)
		return b, err == nil
	}
	eh, eok := hash(eGet)
	dh, dok := hash(dGet)
	switch {
	case !dok:
		return factoryBundleMissing
	case eok && eh == dh:
		return factoryBundleSame
	}
	return factoryBundleDiffers
}

func factoryBundleDetail(state string) string {
	if state == factoryBundleMissing {
		return "bundle not on disk"
	}
	return "bundle on disk differs from the embedded bundle"
}

type factoryWorkspaceProbe struct {
	Status      int
	Projects    int
	Bundle      string
	BodyOK      bool
	Placeholder bool
}

func (r *Router) factoryBuildWorkspace(ctx context.Context) (factoryWorkspaceProbe, error) {
	w := &factoryProbeWriter{keep: true, cap: 4 << 20}
	r.handleJSONWorkspaceProjects(w, factoryInProcReq(ctx, "/api/json/workspace/projects"))
	p := factoryWorkspaceProbe{Status: w.code}
	var body struct {
		Projects []json.RawMessage `json:"projects"`
	}
	if !w.over && json.Unmarshal(w.buf.Bytes(), &body) == nil {
		p.BodyOK, p.Projects = true, len(body.Projects)
	}
	p.Placeholder = workspacePluginIsPlaceholder(workspacePluginEmbeddedIndex())
	p.Bundle = factoryBundleState(workspacePluginBundleFiles, workspacePluginEmbedFS,
		workspacePluginBundleHash, filepath.Join(pluginsRoot(), factoryWorkspacePlugin, "dist"))
	return p, nil
}

func factoryGradeWorkspace(p factoryWorkspaceProbe) (status, detail string) {
	switch {
	case p.Status != http.StatusOK:
		return factoryCheckFail, "projects handler status " + strconv.Itoa(p.Status)
	case !p.BodyOK:
		return factoryCheckFail, "projects body is not valid"
	case p.Projects == 0:
		return factoryCheckFail, "0 projects"
	case p.Placeholder:
		return factoryCheckDegraded, "embedded bundle is the placeholder; projects=" + strconv.Itoa(p.Projects)
	case p.Bundle != factoryBundleSame:
		return factoryCheckDegraded, factoryBundleDetail(p.Bundle) + "; projects=" + strconv.Itoa(p.Projects)
	}
	return factoryCheckOK, "projects=" + strconv.Itoa(p.Projects)
}

func (r *Router) factorySvcWorkspace(ctx context.Context) factoryServiceStatus {
	start := time.Now()
	c := factoryTTLFor(r, "svc-workspace", time.Minute, 3*time.Minute, 0, r.factoryBuildWorkspace)
	return factoryCachedRow("workspace", "", start, c.Get(ctx, factoryChecksWait), factoryGradeWorkspace, nil)
}

func (r *Router) factoryTerminalHub() (n int, ok bool) {
	defer func() {
		if recover() != nil {
			n, ok = 0, false
		}
	}()
	return len(r.listTerminalSessionsJSON()), true
}

func (r *Router) factorySvcTerminal(ctx context.Context) factoryServiceStatus {
	start := time.Now()
	n, hubOK := r.factoryTerminalHub()
	if !hubOK {
		return factoryRow("terminal", "", start, factoryCheckFail, "terminal hub panic")
	}
	if _, loadErr := pluginsLoadOne(pluginsRoot(), terminalPluginID); loadErr != "" {
		return factoryRow("terminal", "", start, factoryCheckFail, "terminal plugin load error")
	}
	c := factoryTTLFor(r, "svc-terminal-bundle", 30*time.Second, 90*time.Second, 0,
		func(context.Context) (string, error) {
			return factoryBundleState(terminalPluginBundleFiles, terminalPluginEmbedFS,
				terminalPluginBundleHash, filepath.Join(pluginsRoot(), terminalPluginID, "dist")), nil
		})
	return factoryCachedRow("terminal", "", start, c.Get(ctx, factoryChecksWait),
		func(state string) (string, string) {
			if state != factoryBundleSame {
				return factoryCheckDegraded, factoryBundleDetail(state)
			}
			return factoryCheckOK, "sessions=" + strconv.Itoa(n)
		}, nil)
}

func factoryDialSocketReal(path string, timeout time.Duration) (config.SocketState, string) {
	return config.ProbeDialClass(path, timeout)
}

func (r *Router) factoryRecentEvalEvidence() string {
	if r.store == nil {
		return ""
	}
	last := r.store.LastEvalMs()
	if last <= 0 {
		return ""
	}
	age := factoryMarkerNow().Sub(time.UnixMilli(last))
	if age > factoryEvalFresh {
		return ""
	}
	return "last eval " + factoryAgeText(age) + " ago"
}

func (r *Router) factorySvcDaemon(context.Context) factoryServiceStatus {
	start := time.Now()
	view := r.healthSnap.read(r)
	ver := strings.TrimSpace(r.version)
	if ver == "" {
		ver = "unknown"
	}
	if !view.healthy {
		return factoryRow("daemon", "", start, factoryCheckFail, "rules database not answering; ssg "+ver)
	}
	if view.rules == 0 {
		return factoryRow("daemon", "", start, factoryCheckDegraded, "no enabled rules; ssg "+ver)
	}
	evidence := r.factoryRecentEvalEvidence()
	if evidence == "" {
		state, _ := factoryDialSocket(config.DaemonSocketPath(), factorySocketDial)
		switch state {
		case config.SocketLive:
			evidence = "eval socket answers"
		case config.SocketUnclear:
			return factoryRow("daemon", "", start, factoryCheckDegraded,
				"no eval in 24 h and the eval socket is not reachable (not shown to be a daemon of this user); rules="+strconv.Itoa(view.rules))
		}
	}
	if evidence == "" {
		return factoryRow("daemon", "", start, factoryCheckDegraded,
			"no eval in 24 h and the eval socket does not answer; rules="+strconv.Itoa(view.rules))
	}
	return factoryRow("daemon", "", start, factoryCheckOK,
		"ssg "+ver+"; rules="+strconv.Itoa(view.rules)+"; "+evidence)
}

type factoryPluginsProbe struct {
	Loaded        int
	OtherErrIDs   []string
	FactoryLoaded bool
	FactoryErr    bool
	AssetStatus   int
	AssetBytes    int
}

func (r *Router) factoryBuildPlugins(ctx context.Context) (factoryPluginsProbe, error) {
	loaded, errs := pluginsScan()
	p := factoryPluginsProbe{Loaded: len(loaded)}
	for _, l := range loaded {
		if l.manifest.ID == factoryFactoryPluginID {
			p.FactoryLoaded = true
		}
	}
	for _, e := range errs {
		if e.ID == factoryFactoryPluginID {
			p.FactoryErr = true
		} else {
			p.OtherErrIDs = append(p.OtherErrIDs, factoryWord(e.ID))
		}
	}
	if !p.FactoryLoaded {
		return p, nil
	}
	req := factoryInProcReq(ctx, "/plugins/"+factoryFactoryPluginID+"/app.js")
	req.SetPathValue("id", factoryFactoryPluginID)
	req.SetPathValue("path", "app.js")
	w := &factoryProbeWriter{}
	r.handlePluginAssetOrShell(w, req)
	p.AssetStatus, p.AssetBytes = w.code, w.n
	return p, nil
}

func factoryGradePlugins(p factoryPluginsProbe) (status, detail string) {
	switch {
	case p.FactoryErr:
		return factoryCheckFail, "factory plugin load error"
	case !p.FactoryLoaded:
		return factoryCheckFail, "factory plugin not loaded"
	case p.AssetStatus != http.StatusOK:
		return factoryCheckFail, "factory asset status " + strconv.Itoa(p.AssetStatus)
	case len(p.OtherErrIDs) > 0:
		return factoryCheckDegraded, factorySlugPart("load errors", p.OtherErrIDs)
	case p.AssetBytes == 0:
		return factoryCheckDegraded, "factory asset is empty"
	}
	return factoryCheckOK, "plugins=" + strconv.Itoa(p.Loaded)
}

func (r *Router) factorySvcPlugins(ctx context.Context) factoryServiceStatus {
	start := time.Now()
	c := factoryTTLFor(r, "svc-plugins", time.Minute, 3*time.Minute, 0, r.factoryBuildPlugins)
	return factoryCachedRow("plugins", "", start, c.Get(ctx, factoryChecksWait), factoryGradePlugins, nil)
}

func factoryHookwExePresent() bool {
	if env := os.Getenv("SSG_HOOKW_BIN"); env != "" {
		if fi, err := os.Stat(env); err == nil && !fi.IsDir() {
			return true
		}
	}
	if self, err := factoryExecutable(); err == nil {
		if fi, err := os.Stat(filepath.Join(filepath.Dir(self), "ssg-hookw.exe")); err == nil && !fi.IsDir() {
			return true
		}
	}
	return false
}

func (r *Router) factorySvcHookw(ctx context.Context) factoryServiceStatus {
	start := time.Now()
	if factoryGOOS != "windows" {
		if status, detail, ok := r.factoryPeerHookw(ctx); ok {
			return factoryRow("hookw", "", start, status, detail)
		}
		return factoryRow("hookw", "", start, factoryCheckUnknown, "n/a: ssg-hookw.exe is the Windows windowless hook wrapper")
	}
	if !factoryHookwExePresent() {
		return factoryRow("hookw", "", start, factoryCheckFail, "ssg-hookw.exe not found")
	}
	if age, ok := factoryHookwStampAge(factoryMarkerNow()); ok {
		return factoryRow("hookw", "", start, factoryCheckOK, "eval via ssg-hookw.exe "+factoryAgeText(age)+" ago")
	}
	return factoryRow("hookw", "", start, factoryCheckUnknown, "present, not exercised")
}

type factoryAutostartProbe struct {
	Res         autostartResult
	OwnUnit     string
	OwnEnabled  bool
	UnitEnabled string
	UnitNote    string
}

func factoryOwnUserUnit() (unit string, enabled bool) {
	if factoryGOOS != "linux" {
		return "", false
	}
	raw, err := factoryReadCapped(factoryProcSelfCgroup, 8<<10)
	if err != nil {
		return "", false
	}
	unit = factoryCgroupUserUnit(string(raw))
	if unit == "" {
		return "", false
	}
	dir := factorySystemdUserDir
	if dir == "" {
		dir = filepath.Join(autostartHome(), ".config", "systemd", "user")
	}
	if factoryLinuxUnitState(dir, unit) == "masked" {
		return unit, false
	}
	return unit, factoryUnitHasWants(dir, unit)
}

func factoryCgroupUserUnit(cgroup string) (unit string) {
	for _, line := range strings.Split(cgroup, "\n") {
		i := strings.LastIndex(line, ":")
		if i < 0 || !strings.Contains(line[i+1:], "/user@") {
			continue
		}
		path := line[i+1:]
		seg := path[strings.LastIndex(path, "/")+1:]
		if strings.HasSuffix(seg, ".service") && !strings.HasPrefix(seg, "user@") {
			unit = seg
		}
	}
	return unit
}

func factoryUnitHasWants(dir, unit string) bool {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".wants") {
			if _, err := os.Stat(filepath.Join(dir, e.Name(), unit)); err == nil {
				return true
			}
		}
	}
	return false
}

func factoryBuildAutostart(ctx context.Context) (factoryAutostartProbe, error) {
	p := factoryAutostartProbe{Res: autostartStatusCtx(ctx)}
	p.OwnUnit, p.OwnEnabled = factoryOwnUserUnit()
	if factoryGOOS == "linux" {
		dir := factorySystemdUserDir
		if dir == "" {
			dir = filepath.Join(autostartHome(), ".config", "systemd", "user")
		}
		p.UnitEnabled, p.UnitNote = factoryLinuxAutostartUnits(dir)
	}
	return p, nil
}

func factoryGradeAutostart(p factoryAutostartProbe) (status, detail string) {
	res := p.Res
	switch {
	case res.timedOut:
		return factoryCheckDegraded, "autostart status timed out"
	case res.Enabled && res.failed:
		return factoryCheckFail, "autostart unit is in a failed state"
	case p.OwnEnabled:
		return factoryCheckOK, "running in the enabled user unit " + factoryWord(p.OwnUnit)
	case res.Enabled:
		return factoryGradeAutostartEnabled(res)
	case p.UnitEnabled != "":
		return factoryCheckDegraded, "systemd user unit " + factoryWord(p.UnitEnabled) + " is enabled but ssg does not run in it"
	}
	if p.UnitNote != "" {
		return factoryCheckUnknown, "autostart not enabled: " + p.UnitNote
	}
	return factoryCheckUnknown, "autostart not enabled"
}

func factoryGradeAutostartEnabled(res autostartResult) (status, detail string) {
	switch {
	case res.Drift:
		if res.envDrift {
			return factoryCheckDegraded, "autostart drift: the unit environment is stale"
		}
		return factoryCheckDegraded, "autostart drift: the referenced binary is missing"
	case !res.Running:
		return factoryCheckDegraded, "autostart is enabled but not running"
	}
	return factoryCheckOK, "autostart is enabled and running"
}

func factorySvcAutostartCache(r *Router, build func(context.Context) (factoryAutostartProbe, error)) *factoryTTL[factoryAutostartProbe] {
	return factoryTTLFor(r, "svc-autostart", time.Minute, 5*time.Minute, 0, build)
}

func (r *Router) factorySvcAutostart(ctx context.Context) factoryServiceStatus {
	start := time.Now()
	c := factorySvcAutostartCache(r, factoryBuildAutostart)
	return factoryCachedRow("autostart", "", start, c.Get(ctx, factoryChecksWait), factoryGradeAutostart,
		func(err error) (string, string) {
			if errors.Is(err, errFactoryTimeout) {
				return factoryCheckDegraded, "autostart status timed out"
			}
			return factoryCheckUnavailable, factoryFetchDetail(err)
		})
}

var factoryLayoutMemo factoryFileMemo[string]

const (
	factoryLayoutAbsent     = "absent"
	factoryLayoutValid      = "valid"
	factoryLayoutInvalid    = "invalid"
	factoryLayoutUnreadable = "unreadable"
)

func factoryLayoutVerdict() string {
	path, err := factoryLayoutPath()
	if err != nil {
		return factoryLayoutUnreadable
	}
	v, err := factoryLayoutMemo.load(path, func() (string, error) {
		body, err := factoryReadCapped(path, factoryLayoutMaxBytes)
		switch {
		case errors.Is(err, errFactoryTooLarge):
			return factoryLayoutInvalid, nil
		case err != nil:
			return "", err
		case factoryValidateLayout(body) != nil:
			return factoryLayoutInvalid, nil
		}
		return factoryLayoutValid, nil
	})
	switch {
	case os.IsNotExist(err):
		return factoryLayoutAbsent
	case err != nil:
		return factoryLayoutUnreadable
	}
	return v
}

func (r *Router) factorySvcFactory(context.Context) factoryServiceStatus {
	start := time.Now()
	layout := factoryLayoutVerdict()
	res, at := r.factoryPipelineCoalescer().last()
	stages, _ := res["stages"].([]factoryPipelineStage)
	panics, timeouts := 0, 0
	for _, s := range stages {
		switch {
		case strings.HasPrefix(s.Detail, "panic:"):
			panics++
		case s.Detail == "sweep_timeout":
			timeouts++
		}
	}
	age := factoryMarkerNow().Sub(at)
	switch {
	case layout == factoryLayoutInvalid:
		return factoryRow("factory", "", start, factoryCheckFail, "layout file is not valid")
	case res == nil:
		return factoryRow("factory", "", start, factoryCheckUnknown, "no pipeline sweep since start")
	case panics > 0:
		return factoryRow("factory", "", start, factoryCheckFail, fmt.Sprintf("pipeline sweep panic in %d stage(s)", panics))
	case timeouts > 0:
		return factoryRow("factory", "", start, factoryCheckDegraded, fmt.Sprintf("sweep_timeout in %d stage(s)", timeouts))
	case age > factorySweepFreshFor:
		return factoryRow("factory", "", start, factoryCheckDegraded, "last pipeline sweep "+factoryAgeText(age)+" ago")
	case layout == factoryLayoutUnreadable:
		return factoryRow("factory", "", start, factoryCheckDegraded, "layout file is unreadable")
	}
	return factoryRow("factory", "", start, factoryCheckOK, "last pipeline sweep "+factoryAgeText(age)+" ago; layout "+layout)
}
