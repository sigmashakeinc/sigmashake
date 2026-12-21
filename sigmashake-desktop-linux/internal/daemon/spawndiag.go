package daemon

import (
	"debug/elf"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
)

type SpawnPreflight struct {
	Path            string
	Reason          string
	Detail          string
	HeadHex         string
	Size            int64
	MtimeMs         int64
	OK              bool
	LooksExecutable bool
}

type FormattedSpawnError struct {
	Summary string
	Detail  string
	Hint    string
}

type SpawnError struct {
	Formatted FormattedSpawnError
	Err       error
}

func (e *SpawnError) Error() string {
	if e.Formatted.Hint == "" {
		return e.Formatted.Summary
	}
	return e.Formatted.Summary + "\n" + e.Formatted.Hint
}

func (e *SpawnError) Unwrap() error { return e.Err }

var elfMachine = map[string]elf.Machine{
	"amd64":   elf.EM_X86_64,
	"arm64":   elf.EM_AARCH64,
	"386":     elf.EM_386,
	"arm":     elf.EM_ARM,
	"riscv64": elf.EM_RISCV,
}

var spawnGOARCH = runtime.GOARCH

const supportPage = "https://sigmashake.com/support"

func PreflightExecutable(path string) SpawnPreflight {
	info, err := os.Stat(path)
	if reason, detail, bad := statProblem(path, info, err); bad {
		var shown fs.FileInfo
		if reason == "empty" {
			shown = info
		}
		return preflightFailure(path, reason, detail, shown, "")
	}
	head, err := readHead(path)
	if err != nil {
		return preflightFailure(path, "head-read-failed", fmt.Sprintf("the code could not read the first bytes of %s: %v. Check the permissions of the file.", path, err), info, "")
	}
	p := SpawnPreflight{
		Path: path, Size: info.Size(), MtimeMs: info.ModTime().UnixMilli(),
		HeadHex: fmt.Sprintf("%x", head[:min(4, len(head))]),
	}
	isELF, looksExec := classifyHead(head)
	p.LooksExecutable = looksExec
	if isELF {
		if detail, bad := archProblem(path); bad {
			return preflightFailure(path, "wrong-architecture", detail, info, p.HeadHex)
		}
	}
	if info.Mode().Perm()&0o111 == 0 {
		return preflightFailure(path, "not-executable", path+" has no executable bit (missing +x).", info, p.HeadHex)
	}
	p.OK = true
	return p
}

func preflightFailure(path, reason, detail string, info fs.FileInfo, head string) SpawnPreflight {
	p := SpawnPreflight{Path: path, Reason: reason, Detail: detail, HeadHex: head}
	if info != nil {
		p.Size = info.Size()
		p.MtimeMs = info.ModTime().UnixMilli()
	}
	return p
}

func classifyHead(head []byte) (isELF, looksExecutable bool) {
	isELF = len(head) >= 4 && string(head[:4]) == elf.ELFMAG
	return isELF, isELF || (len(head) >= 2 && head[0] == '#' && head[1] == '!')
}

func statProblem(path string, info fs.FileInfo, err error) (reason, detail string, bad bool) {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "missing", fmt.Sprintf("the executable does not exist at %s. The bundle was never staged, or a cleanup tool removed the file after the install.", path), true
	case err != nil:
		return "stat-failed", fmt.Sprintf("stat of %s failed: %v", path, err), true
	case info.IsDir():
		return "is-directory", path + " is a directory, not an executable.", true
	case info.Size() == 0:
		return "empty", path + " has 0 bytes. A partial download or a failed copy can leave an empty file.", true
	}
	return "", "", false
}

func archProblem(path string) (string, bool) {
	want, known := elfMachine[spawnGOARCH]
	if !known {
		return "", false
	}
	got, ok := elfMachineOf(path)
	if !ok || got == want {
		return "", false
	}
	return fmt.Sprintf("%s is built for %v, but this host runs %s (%v). Install the ssg build for this CPU.", path, got, spawnGOARCH, want), true
}

func readHead(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, 20)
	n, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, err
	}
	return buf[:n], nil
}

func elfMachineOf(path string) (elf.Machine, bool) {
	f, err := elf.Open(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	return f.Machine, true
}

func FormatSpawnError(label, path string, args []string, cwd string, err error, pf *SpawnPreflight) FormattedSpawnError {
	errText := "unknown error"
	if err != nil {
		errText = err.Error()
	}
	hint := spawnHint(path, err, pf)
	if cwd == "" {
		cwd = "<inherited>"
	}
	lines := []string{
		"spawn-error label=" + label,
		"  path=" + path,
		"  args=[" + strings.Join(args, " ") + "]",
		"  cwd=" + cwd,
		"  message=" + errText,
	}
	if pl := preflightLine(pf); pl != "" {
		lines = append(lines, pl)
	}
	if hint != "" {
		lines = append(lines, "  hint="+hint)
	}
	cause := errText
	if pf != nil && !pf.OK {
		cause = pf.Reason
	}
	summary := fmt.Sprintf("failed to spawn %s: %s (%s)", label, cause, path)
	return FormattedSpawnError{Summary: summary, Detail: strings.Join(lines, "\n"), Hint: hint}
}

func spawnHint(path string, err error, pf *SpawnPreflight) string {
	hint := hintFor(path, err)
	if pf != nil && !pf.OK {
		hint = pf.Detail
	}
	if hint != "" && spawnInFlatpak() {
		hint += " This copy runs in a Flatpak sandbox. Run 'flatpak update com.sigmashake.Desktop', or reinstall it. If it still fails, contact support at " + supportPage + "."
	}
	return hint
}

func preflightLine(pf *SpawnPreflight) string {
	switch {
	case pf == nil:
		return ""
	case pf.OK:
		return fmt.Sprintf("  preflight=ok size=%d mtimeMs=%d headBytesHex=%s looksExecutable=%t", pf.Size, pf.MtimeMs, pf.HeadHex, pf.LooksExecutable)
	default:
		return fmt.Sprintf("  preflight=fail reason=%s detail=%s", pf.Reason, pf.Detail)
	}
}

func hintFor(path string, err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, syscall.ENOEXEC):
		return path + " is not a program that this host can run (exec format error). The file can be for another CPU, or it can be cut short. Reinstall SigmaShake Desktop."
	case errors.Is(err, syscall.ENOENT), errors.Is(err, fs.ErrNotExist):
		return path + " was not on disk when the spawn ran, or its dynamic loader is missing. Reinstall, or check that a cleanup tool did not remove it."
	case errors.Is(err, syscall.EPERM):
		return "The system refused to run " + path + ". A security policy (seccomp, SELinux, AppArmor) or a container limit can cause this."
	case errors.Is(err, syscall.EACCES), errors.Is(err, fs.ErrPermission):
		return "This account cannot run " + path + ". Check three causes: the file has no executable bit (chmod +x), the folder is on a noexec mount, or SELinux or AppArmor blocks the program. Reinstall under your user account."
	case errors.Is(err, syscall.ETXTBSY):
		return path + " is open for writing by another program (text file busy). Wait until that program ends, then retry."
	case errors.Is(err, syscall.E2BIG):
		return "The environment of the shell is too large to start " + path + ". Remove very large environment variables, then retry."
	}
	return ""
}

var spawnInFlatpak = func() bool {
	_, err := os.Stat("/.flatpak-info")
	return err == nil
}

func spawnFailure(label string, cmd *exec.Cmd, err error) error {
	var args []string
	if len(cmd.Args) > 1 {
		args = cmd.Args[1:]
	}
	pf := PreflightExecutable(cmd.Path)
	f := FormatSpawnError(label, cmd.Path, args, cmd.Dir, err, &pf)
	logLine("spawn failed\n" + f.Detail)
	return &SpawnError{Formatted: f, Err: err}
}
