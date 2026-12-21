package devkit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/allowrule"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/svcunit"
)

const sourceAdopted = "adopted"

type unitState int

const (
	unitNone unitState = iota
	unitManaged
	unitForeign
)

func defaultPortBusy(port int) bool {
	c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 300*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

func defaultHealthy(ctx context.Context, url string) bool {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}

func serviceDefaults(o *Options) {
	if o.Home == "" {
		o.Home, _ = os.UserHomeDir()
	}
	if o.Uid == 0 {
		o.Uid = os.Getuid()
	}
	if o.ServicesDir == "" {
		o.ServicesDir = config.Path("services")
	}
	if o.HealthWait <= 0 {
		o.HealthWait = 20 * time.Second
	}
	if o.PortBusy == nil {
		o.PortBusy = defaultPortBusy
	}
	if o.Healthy == nil {
		o.Healthy = defaultHealthy
	}
}

func (k *kit) unitName(t Tool) string {
	switch k.o.GOOS {
	case "linux":
		return svcunit.Name(t.ID) + ".service"
	case "darwin":
		return svcunit.Label(t.ID)
	}
	return svcunit.Name(t.ID)
}

func (k *kit) annotateService(t Tool, r *Result) {
	if t.Service != nil {
		r.Unit, r.Stop = k.unitName(t), svcunit.StopCmd(k.o.GOOS, k.o.Uid, t.ID)
	}
}

func (k *kit) serviceDest(t Tool) string {
	if t.Service.Kind == SvcBundle {
		return filepath.Join(k.o.ServicesDir, t.ID)
	}
	return filepath.Join(k.o.ServicesDir, t.ID, t.Bin+k.exeExt())
}

func (k *kit) servicePlaced(t Tool) bool {
	if t.Service.Kind == SvcBundle {
		return fileExists(filepath.Join(k.serviceDest(t), "server.js"))
	}
	return fileExists(k.serviceDest(t))
}

func (k *kit) serviceWorkDir(t Tool) string {
	return filepath.Join(k.o.ServicesDir, t.ID)
}

func (k *kit) bunArgs(t Tool, entry string) []string {
	dir := k.serviceDest(t)
	return []string{"--no-env-file", "--config=" + filepath.Join(dir, "bunfig.toml"), filepath.Join(dir, entry)}
}

func (k *kit) ensureBunfig(t Tool) error {
	p := filepath.Join(k.serviceDest(t), "bunfig.toml")
	if _, err := os.Lstat(p); err == nil {
		return nil
	}
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil
		}
		return err
	}
	return f.Close()
}

func (k *kit) serviceURL(t Tool) string {
	return fmt.Sprintf("http://127.0.0.1:%d%s", t.Service.Port, t.Service.Health)
}

func (k *kit) runArgv(ctx context.Context, argv []string) (string, error) {
	out, err := k.o.Runner.Run(ctx, "", nil, argv[0], argv[1:]...)
	return string(out), err
}

func fileUnitState(file string) unitState {
	b, err := os.ReadFile(file)
	switch {
	case err == nil && strings.Contains(string(b), svcunit.Marker):
		return unitManaged
	case err == nil || !errors.Is(err, os.ErrNotExist):
		return unitForeign
	}
	return unitNone
}

func (k *kit) unitState(ctx context.Context, t Tool, files []string) unitState {
	if file := svcunit.UnitFile(k.o.GOOS, k.o.Home, t.ID); file != "" {
		return fileUnitState(file)
	}
	out, err := k.runArgv(ctx, svcunit.WindowsRegQuery(svcunit.Name(t.ID)))
	if err != nil || !strings.Contains(out, svcunit.Name(t.ID)) || !strings.Contains(out, "REG_SZ") {
		return unitNone
	}
	if listed(files, k.serviceDest(t)) && runDataPointsAt(out, k.serviceDest(t)) {
		return unitManaged
	}
	return unitForeign
}

func runDataPointsAt(regOut, dest string) bool {
	norm := func(s string) string { return strings.ToLower(strings.ReplaceAll(s, `\`, "/")) }
	return strings.Contains(norm(regOut), norm(dest))
}

func (k *kit) detectService(ctx context.Context, t Tool, st state) Detection {
	dest := k.serviceDest(t)
	placed := k.servicePlaced(t) && listed(st.Files, dest)
	d := Detection{Found: placed, Source: sourceDevkit}
	if placed {
		d.Path = dest
	}
	unit := k.unitState(ctx, t, st.Files)
	adopt := func(why string) Detection {
		return Detection{Found: true, Usable: true, Source: sourceAdopted, Note: why}
	}
	switch {
	case unit == unitManaged:
		d.Found = true
		d.Usable = placed && k.o.Healthy(ctx, k.serviceURL(t))
		return d
	case unit == unitForeign:
		return adopt("a unit named " + k.unitName(t) + " already exists")
	case k.o.PortBusy(t.Service.Port):
		return adopt("port " + strconv.Itoa(t.Service.Port) + " is in use")
	case k.o.Healthy(ctx, k.serviceURL(t)):
		return adopt(k.serviceURL(t) + " answers")
	}
	return d
}

func (k *kit) serviceDetectedResult(t Tool, s Step) Result {
	d := s.Detected
	r := Result{ID: t.ID, Name: t.Name, Path: d.Path, Source: d.Source, Note: d.Note}
	switch {
	case d.Usable && d.Source == sourceAdopted:
		r.Status = StatusAdopted
	case d.Usable:
		r.Status = StatusOK
	default:
		r.Status, r.Source = StatusSkipped, ""
		r.NextStep = installStep(t.ID)
	}
	k.annotateService(t, &r)
	return r
}

func (k *kit) findBun() string {
	p := filepath.Join(k.o.BinDir, IDBun+k.exeExt())
	if !fileExists(p) {
		var ok bool
		if p, ok = k.lookBin(IDBun); !ok {
			return ""
		}
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return ""
	}
	return abs
}

func (k *kit) installService(ctx context.Context, t Tool) Result {
	st := k.loadState()
	if k.o.Guard != nil {
		return k.refreshService(ctx, t, st)
	}
	if d := k.detectService(ctx, t, st); d.Usable {
		return k.serviceDetectedResult(t, Step{Detected: d})
	}
	bun, res := k.prepareService(ctx, t, st)
	if res != nil {
		return *res
	}
	exe, args := k.serviceCmd(t, bun)
	repair := k.unitState(ctx, t, st.Files) == unitManaged
	if err := k.registerService(ctx, t, exe, args, bun, repair); err != nil {
		return failed(err, NextStepInstall)
	}
	if !k.waitHealthy(ctx, k.serviceURL(t)) {
		return failed(fmt.Errorf("%s did not answer %s within %s", t.ID, k.serviceURL(t), k.o.HealthWait), NextStepInstall)
	}
	note, err := k.placeCLI(t, bun)
	if err != nil {
		return failed(err, NextStepInstall)
	}
	return Result{Status: StatusInstalled, Source: sourceDevkit, Path: k.serviceDest(t), Note: note}
}

func (k *kit) restartArgv(t Tool) []string {
	if k.o.GOOS == "darwin" {
		return []string{"launchctl", "kickstart", "-k", "gui/" + strconv.Itoa(k.o.Uid) + "/" + svcunit.Label(t.ID)}
	}
	return []string{"systemctl", "--user", "restart", svcunit.Name(t.ID) + ".service"}
}

func (k *kit) ownedCLI(t Tool, st state) string {
	if t.Service.Kind != SvcGo || t.Service.CLI == "" {
		return ""
	}
	p := filepath.Join(k.o.BinDir, t.Service.CLI+k.exeExt())
	if fileExists(p) && listed(st.Files, p) {
		return p
	}
	return ""
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func sameFile(a, b string) bool {
	x, err := fileSHA256(a)
	if err != nil {
		return false
	}
	y, err := fileSHA256(b)
	return err == nil && x == y
}

func (k *kit) refreshStage(ctx context.Context, t Tool) (exe string, cleanup func(), res *Result) {
	name, res := k.releaseName(t)
	if res != nil {
		return "", nil, res
	}
	src, sums, want, res := k.fetchRelease(ctx, t.ID, name)
	if res != nil {
		return "", nil, res
	}
	defer os.Remove(src)
	asset := ReleaseAsset{Version: k.o.SSGVersion, Name: name, Path: src, SHA256: want, Checksums: sums}
	if err := k.o.ReleaseVerifier.VerifyRelease(ctx, asset); err != nil {
		r := failed(errors.New("release verification failed: "+err.Error()), "")
		return "", nil, &r
	}
	stage, err := k.stage()
	if err != nil {
		r := failed(err, NextStepInstall)
		return "", nil, &r
	}
	if err := extractArchive(src, name, stage, k.o.MaxBytes); err != nil {
		_ = os.RemoveAll(stage)
		r := failed(err, NextStepInstall)
		return "", nil, &r
	}
	exe = findFile(stage, t.Bin+k.exeExt())
	if exe == "" {
		_ = os.RemoveAll(stage)
		r := failed(fmt.Errorf("%s is not in the archive", t.Bin+k.exeExt()), NextStepInstall)
		return "", nil, &r
	}
	return exe, func() { _ = os.RemoveAll(stage) }, nil
}

func (k *kit) refreshInstalled(ctx context.Context, t Tool, st state) bool {
	if t.Service.Kind == SvcBundle || !k.servicePlaced(t) || !listed(st.Files, k.serviceDest(t)) {
		return false
	}
	return k.unitState(ctx, t, st.Files) == unitManaged
}

func (k *kit) refreshCurrent(ctx context.Context, t Tool, st state, exe, dest, cli string) bool {
	prev := st.Tools[t.ID].Status
	if prev == StatusFailed || prev == StatusDeferred {
		return false
	}
	return sameFile(exe, dest) && (cli == "" || sameFile(exe, cli)) && k.o.Healthy(ctx, k.serviceURL(t))
}

func (k *kit) refreshCopy(exe, dest, cli string) error {
	if err := copyExecutable(exe, dest); err != nil {
		return err
	}
	if cli == "" {
		return nil
	}
	return copyExecutable(exe, cli)
}

func (k *kit) refreshSwap(ctx context.Context, t Tool, exe, dest, cli string) Result {
	if !k.o.Guard(ctx, t.ID) {
		return Result{Status: StatusDeferred, Source: sourceDevkit, Path: dest, NextStep: "the guard reported " + t.ID + " busy, so nothing was swapped or stopped; the refresh runs again later"}
	}
	if err := k.refreshCopy(exe, dest, cli); err != nil {
		return failed(err, NextStepInstall)
	}
	if _, err := k.runArgv(ctx, k.restartArgv(t)); err != nil {
		return failed(fmt.Errorf("restart %s: %w", t.ID, err), NextStepInstall)
	}
	return k.refreshAwait(ctx, t, dest)
}

func (k *kit) refreshAwait(ctx context.Context, t Tool, dest string) Result {
	if !k.waitHealthy(ctx, k.serviceURL(t)) {
		return failed(fmt.Errorf("%s did not answer %s within %s", t.ID, k.serviceURL(t), k.o.HealthWait), NextStepInstall)
	}
	return Result{Status: StatusInstalled, Source: sourceDevkit, Path: dest, Note: "refreshed"}
}

func (k *kit) refreshService(ctx context.Context, t Tool, st state) Result {
	if k.o.GOOS != "linux" && k.o.GOOS != "darwin" {
		return Result{Status: StatusUnavailable, Note: "refresh is not supported on " + k.o.GOOS}
	}
	if !k.refreshInstalled(ctx, t, st) {
		return Result{Status: StatusSkipped, Note: "not installed: a refresh never installs a service", NextStep: installStep(t.ID)}
	}
	exe, cleanup, res := k.refreshStage(ctx, t)
	if res != nil {
		return *res
	}
	defer cleanup()
	dest, cli := k.serviceDest(t), k.ownedCLI(t, st)
	if k.refreshCurrent(ctx, t, st, exe, dest, cli) {
		return Result{Status: StatusOK, Source: sourceDevkit, Path: dest, Note: "already current"}
	}
	return k.refreshSwap(ctx, t, exe, dest, cli)
}

func (k *kit) prepareService(ctx context.Context, t Tool, st state) (string, *Result) {
	bun := ""
	if t.Service.Kind == SvcBundle {
		if bun = k.findBun(); bun == "" {
			return "", &Result{Status: StatusUnavailable, Note: "needs Bun to run", NextStep: installStep(IDBun)}
		}
	}
	if !k.servicePlaced(t) || !listed(st.Files, k.serviceDest(t)) {
		if res := k.placeService(ctx, t); res != nil {
			return "", res
		}
	}
	if t.Service.Kind == SvcBundle {
		if err := k.ensureBunfig(t); err != nil {
			r := failed(err, NextStepInstall)
			return "", &r
		}
	}
	return bun, nil
}

func (k *kit) serviceCmd(t Tool, bun string) (string, []string) {
	if t.Service.Kind == SvcBundle {
		return bun, k.bunArgs(t, "server.js")
	}
	return k.serviceDest(t), t.Service.Args
}

func (k *kit) placeService(ctx context.Context, t Tool) *Result {
	name, res := k.releaseName(t)
	if res != nil {
		return res
	}
	src, sums, want, res := k.fetchRelease(ctx, t.ID, name)
	if res != nil {
		return res
	}
	defer os.Remove(src)
	asset := ReleaseAsset{Version: k.o.SSGVersion, Name: name, Path: src, SHA256: want, Checksums: sums}
	if err := k.o.ReleaseVerifier.VerifyRelease(ctx, asset); err != nil {
		r := failed(errors.New("release verification failed: "+err.Error()), "")
		return &r
	}
	stage, err := k.stage()
	if err == nil {
		defer os.RemoveAll(stage)
		if err = extractArchive(src, name, stage, k.o.MaxBytes); err == nil {
			err = k.placeServiceFiles(t, stage)
		}
	}
	if err != nil {
		r := failed(err, NextStepInstall)
		return &r
	}
	return nil
}

func checkBundleDir(dir, bin string) error {
	for _, f := range []string{"server.js", "cli.js"} {
		if !fileExists(filepath.Join(dir, f)) {
			return fmt.Errorf("%s is not in the %s bundle", f, bin)
		}
	}
	return checkTreeLinks(dir)
}

func (k *kit) placeServiceExe(t Tool, stage, dest string) error {
	name := t.Bin + k.exeExt()
	src := findFile(stage, name)
	if src == "" {
		return fmt.Errorf("%s is not in the archive", name)
	}
	return copyExecutable(src, dest)
}

func (k *kit) placeServiceFiles(t Tool, stage string) error {
	dest := k.serviceDest(t)
	if err := k.guardWrite(dest); err != nil {
		return err
	}
	dir := filepath.Join(stage, t.Bin)
	bundle := t.Service.Kind == SvcBundle
	if bundle {
		if err := checkBundleDir(dir, t.Bin); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(k.o.ServicesDir, 0o755); err != nil {
		return err
	}
	var err error
	if bundle {
		err = swapDir(dir, dest)
	} else {
		err = k.placeServiceExe(t, stage, dest)
	}
	if err != nil {
		return err
	}
	k.markWrote(dest)
	return nil
}

func (k *kit) servicePathEnv(bun string) string {
	dirs := []string{k.o.BinDir}
	if bun != "" {
		dirs = append(dirs, filepath.Dir(bun))
	}
	dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin")
	return strings.Join(dirs, ":")
}

func (k *kit) registerService(ctx context.Context, t Tool, exe string, args []string, bun string, repair bool) error {
	running := k.o.GOOS == "windows" && repair && (k.o.PortBusy(t.Service.Port) || k.o.Healthy(ctx, k.serviceURL(t)))
	plan, err := svcunit.PlanFor(svcunit.Spec{
		GOOS: k.o.GOOS, ID: t.ID, Exe: exe, Args: args, Home: k.o.Home, Uid: k.o.Uid,
		PathEnv: k.servicePathEnv(bun), Marker: svcunit.Marker, Repair: repair,
		WorkDir: k.serviceWorkDir(t), SkipStart: running,
	})
	if err != nil {
		return err
	}
	if plan.File != "" {
		file := filepath.FromSlash(plan.File)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			return err
		}
		if err := allowrule.WriteFileAtomic(file, []byte(plan.Content), 0o644); err != nil {
			return err
		}
	}
	return svcunit.RunCmds(ctx, k.runArgv, plan, false)
}

func (k *kit) waitHealthy(ctx context.Context, url string) bool {
	return svcunit.WaitHealthy(ctx, k.o.Healthy, url, k.o.HealthWait)
}

func (k *kit) placeCLI(t Tool, bun string) (string, error) {
	name := t.Service.CLI
	if name == "" {
		return "", nil
	}
	asBinary := t.Service.Kind == SvcGo
	file := name + k.shimExt()
	if asBinary {
		file = name + k.exeExt()
	}
	dst := filepath.Join(k.o.BinDir, file)
	if p, ok := k.lookBin(name); ok && filepath.Clean(p) != filepath.Clean(dst) {
		return "kept the existing " + name + " at " + p, nil
	}
	var err error
	switch {
	case asBinary:
		err = k.copyCLI(dst, k.serviceDest(t))
	case t.Service.Kind == SvcBundle:
		err = k.writeShim(name, append([]string{bun}, k.bunArgs(t, "cli.js")...)...)
	default:
		err = k.writeShim(name, k.serviceDest(t))
	}
	var fe *foreignFileError
	if errors.As(err, &fe) {
		return "kept the existing " + fe.path, nil
	}
	return "", err
}

func (k *kit) copyCLI(dst, src string) error {
	if err := k.guardWrite(dst); err != nil {
		return err
	}
	if err := copyExecutable(src, dst); err != nil {
		return err
	}
	k.markWrote(dst)
	return nil
}
