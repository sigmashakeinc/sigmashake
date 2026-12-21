package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const (
	binSourcePath   = "path"
	binSourceDevkit = "devkit"
	binCodeOK       = "ok"
	binCodeMissing  = "missing"
	binCodeTooOld   = "too_old"
	binCodeSkew     = "version_skew"
	binCodeFailed   = "failed"
	binFixInstall   = "ssg devkit install"
	binClassifyMax  = 4096
)

type binTry struct {
	Path   string `json:"path"`
	Source string `json:"source"`
	Code   string `json:"code"`
}

type binCheck struct {
	Path    string   `json:"path"`
	Source  string   `json:"source"`
	Code    string   `json:"code"`
	Message string   `json:"message,omitempty"`
	Fix     string   `json:"fix,omitempty"`
	Tried   []binTry `json:"tried,omitempty"`
}

type binRunner func(ctx context.Context, path string, args []string) (stdout, stderr []byte, exit int, err error)

var devkitBinDirFn = func() string {
	if testing.Testing() {
		return ""
	}
	return config.Path("devkit", "bin")
}

var devkitServiceDirFn = func(name string) string {
	if testing.Testing() {
		return ""
	}
	return config.Path("services", name)
}

var binLegacyFn = binLegacyPick

func binExeName(goos, name string) string {
	if goos == "windows" && !strings.HasSuffix(strings.ToLower(name), ".exe") {
		return name + ".exe"
	}
	return name
}

func binIsRegular(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

func binLegacyPick(name string) string {
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	exe := binExeName(runtime.GOOS, name)
	for _, dir := range []string{filepath.Join(home, ".local", "bin"), filepath.Join(home, "go", "bin")} {
		if p := filepath.Join(dir, exe); binIsRegular(p) {
			return p
		}
	}
	return ""
}

func binCandidatesWith(goos, legacy, devkitBin, name string, trustLegacy bool, serviceDirs ...string) []binTry {
	var out []binTry
	seen := map[string]bool{}
	add := func(p, source string, trust bool) {
		if p == "" {
			return
		}
		key := filepath.Clean(p)
		if seen[key] {
			return
		}
		if !trust && !binIsRegular(p) {
			return
		}
		seen[key] = true
		out = append(out, binTry{Path: p, Source: source})
	}
	add(legacy, binSourcePath, trustLegacy)
	if devkitBin != "" {
		add(filepath.Join(devkitBin, binExeName(goos, name)), binSourceDevkit, false)
	}
	for _, dir := range serviceDirs {
		if dir != "" {
			add(filepath.Join(dir, binExeName(goos, name)), binSourceDevkit, false)
		}
	}
	return out
}

func binCandidates(goos, legacy, devkitBin, name string, serviceDirs ...string) []binTry {
	return binCandidatesWith(goos, legacy, devkitBin, name, false, serviceDirs...)
}

func binServiceDir(name string) string {
	if devkitServiceDirFn == nil {
		return ""
	}
	return devkitServiceDirFn(name)
}

func binClassify(out []byte) string {
	if len(out) > binClassifyMax {
		out = out[:binClassifyMax]
	}
	low := strings.ToLower(string(out))
	for _, m := range []string{"unknown command", "unknown flag", "unknown shorthand flag", "flag provided but not defined"} {
		if strings.Contains(low, m) {
			return binCodeTooOld
		}
	}
	if strings.Contains(low, "incompatible") {
		return binCodeSkew
	}
	return binCodeFailed
}

func binMessage(code, name, path string) string {
	at := ""
	if path != "" {
		at = " at " + path
	}
	switch code {
	case binCodeMissing:
		return name + " is not installed"
	case binCodeTooOld:
		return name + at + " is too old for this ssg"
	case binCodeSkew:
		return name + at + " does not match the running " + name + " daemon"
	}
	return ""
}

func binFix(code string) string {
	switch code {
	case binCodeMissing, binCodeTooOld, binCodeSkew:
		return binFixInstall
	}
	return ""
}

func binRead(ctx context.Context, name string, args []string, run binRunner) ([]byte, binCheck, error) {
	devkitBin := ""
	if devkitBinDirFn != nil {
		devkitBin = devkitBinDirFn()
	}
	legacy := ""
	if binLegacyFn != nil {
		legacy = binLegacyFn(name)
	}
	return binReadCands(ctx, binCandidates(runtime.GOOS, legacy, devkitBin, name, binServiceDir(name)), name, args, run)
}

func binReadCands(ctx context.Context, cands []binTry, name string, args []string, run binRunner) ([]byte, binCheck, error) {
	if len(cands) == 0 {
		return nil, binCheck{
			Code:    binCodeMissing,
			Message: binMessage(binCodeMissing, name, ""),
			Fix:     binFix(binCodeMissing),
		}, exec.ErrNotFound
	}
	tried := make([]binTry, 0, len(cands))
	var first binCheck
	var firstErr error
	for i, c := range cands {
		stdout, stderr, exit, err := run(ctx, c.Path, args)
		if err == nil && exit == 0 {
			c.Code = binCodeOK
			tried = append(tried, c)
			return stdout, binCheck{Path: c.Path, Source: c.Source, Code: binCodeOK, Tried: tried}, nil
		}
		code := binClassify(bytes.Join([][]byte{stderr, stdout}, []byte("\n")))
		c.Code = code
		tried = append(tried, c)
		if i == 0 {
			if err == nil {
				err = fmt.Errorf("%s exited %d", name, exit)
			}
			firstErr = err
			first = binCheck{
				Path:    c.Path,
				Source:  c.Source,
				Code:    code,
				Message: binMessage(code, name, c.Path),
				Fix:     binFix(code),
			}
		}
		if ctx.Err() != nil {
			break
		}
	}
	first.Tried = tried
	return nil, first, firstErr
}

func scionBinRunner(run scionExecFunc) binRunner {
	return func(ctx context.Context, path string, args []string) ([]byte, []byte, int, error) {
		out, err := run(ctx, path, args)
		if err == nil {
			return out, nil, 0, nil
		}
		var xe *scionExitError
		if errors.As(err, &xe) {
			return xe.stdout, xe.stderr, xe.ee.ExitCode(), err
		}
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return nil, nil, ee.ExitCode(), err
		}
		return nil, nil, -1, err
	}
}

func ScionLandIdle(ctx context.Context) (idle bool, reason string) {
	ctx, cancel := context.WithTimeout(ctx, scionStatusTimeout)
	defer cancel()
	out, bc, err := binRead(ctx, "scion", scionStatusArgs, scionBinRunner(scionRunExec))
	if err != nil {
		if bc.Message != "" {
			return false, bc.Message
		}
		return false, scionExecReason(ctx, err)
	}
	var st struct {
		Active *[]json.RawMessage `json:"active"`
		Queue  *struct {
			Depth *float64 `json:"depth"`
		} `json:"queue"`
	}
	if json.Unmarshal(bytes.TrimSpace(out), &st) != nil {
		return false, "invalid json"
	}
	if st.Active == nil || st.Queue == nil || st.Queue.Depth == nil {
		return false, "unexpected status"
	}
	if len(*st.Active) > 0 {
		return false, "scion has active runs"
	}
	if *st.Queue.Depth != 0 {
		return false, "scion queue is not empty"
	}
	return true, ""
}
