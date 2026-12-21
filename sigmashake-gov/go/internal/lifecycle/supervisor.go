package lifecycle

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

const ServeSystemdUnitName = "sigmashake-ssg-serve.service"

const ExitRestart = 75

const WaitPIDEnv = "SSG_DAEMON_WAIT_PID"

func DetectSupervisor(pid int) string {
	if runtime.GOOS == "linux" && SystemdUnitActiveForPID(pid) {
		return "systemd --user " + ServeSystemdUnitName
	}
	ppid, comm := ProcessParentComm(pid)
	switch {
	case strings.Contains(comm, "SigmaShakeDesktop"):
		if runtime.GOOS == "darwin" {
			return "SigmaShake Desktop (macOS DaemonSupervisor)"
		}
		return "SigmaShake Desktop (Linux DaemonSupervisor)"
	case strings.Contains(comm, "systemd"):
		return "systemd --user " + ServeSystemdUnitName
	case ppid == 1:
		return ""
	}
	return ""
}

func SystemdUnitActiveForPID(pid int) bool {
	active, err := exec.Command("systemctl", "--user", "is-active", ServeSystemdUnitName).Output()
	if err != nil || strings.TrimSpace(string(active)) != "active" {
		return false
	}
	mainPIDRaw, err := exec.Command("systemctl", "--user", "show", "-p", "MainPID", "--value", ServeSystemdUnitName).Output()
	if err != nil {
		return false
	}
	mainPID, err := strconv.Atoi(strings.TrimSpace(string(mainPIDRaw)))
	if err != nil {
		return false
	}
	return mainPID == pid
}

func ProcessParentComm(pid int) (ppid int, comm string) {
	switch runtime.GOOS {
	case "linux":
		return processParentCommLinux(pid)
	case "darwin":
		out, err := exec.Command("ps", "-o", "ppid=", "-p", strconv.Itoa(pid)).Output()
		if err != nil {
			return 0, ""
		}
		ppid, _ = strconv.Atoi(strings.TrimSpace(string(out)))
		if ppid <= 0 {
			return 0, ""
		}
		commOut, err := exec.Command("ps", "-o", "comm=", "-p", strconv.Itoa(ppid)).Output()
		if err == nil {
			comm = strings.TrimSpace(string(commOut))
		}
		return ppid, comm
	default:
		return 0, ""
	}
}

func processParentCommLinux(pid int) (ppid int, comm string) {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, ""
	}
	closeParen := strings.LastIndexByte(string(raw), ')')
	if closeParen < 0 || closeParen+2 >= len(raw) {
		return 0, ""
	}
	fields := strings.Fields(string(raw[closeParen+2:]))
	if len(fields) < 2 {
		return 0, ""
	}
	ppid, _ = strconv.Atoi(fields[1])
	if ppid <= 0 {
		return 0, ""
	}
	commRaw, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", ppid))
	if err == nil {
		comm = strings.TrimSpace(string(commRaw))
	}
	return ppid, comm
}

type RestartAction string

const (
	RestartExit      RestartAction = "exit"
	RestartSuccessor RestartAction = "successor"
)

type RestartInput struct {
	GOOS          string
	PID           int
	Exe           string
	Namespace     string
	Supervisor    string
	EnvSupervisor string
	ServePID      int
	ParentPID     int
}

type RestartPlan struct {
	Action         RestartAction
	Supervisor     string
	Exe            string
	Args           []string
	Env            []string
	ExitAfterSpawn bool
}

func PlanRestart(in RestartInput) RestartPlan {
	label := in.Supervisor
	if label == "" && in.EnvSupervisor != "" {
		label = in.EnvSupervisor
	}
	if label == "" && in.ServePID > 0 && in.ServePID == in.ParentPID {
		label = "ssg serve"
	}
	if label != "" {
		return RestartPlan{Action: RestartExit, Supervisor: label}
	}
	args := []string{"daemon"}
	if in.Namespace != "" {
		args = append(args, "--ns="+in.Namespace)
	}
	plan := RestartPlan{Action: RestartSuccessor, Exe: in.Exe}
	if in.GOOS == "windows" {
		plan.Args = args
		plan.Env = []string{WaitPIDEnv + "=" + strconv.Itoa(in.PID)}
		plan.ExitAfterSpawn = true
		return plan
	}
	plan.Args = append(args, "--handoff")
	return plan
}

var detectSupervisorFn = DetectSupervisor

func CurrentRestartInput() RestartInput {
	pid := os.Getpid()
	servePID, _ := strconv.Atoi(strings.TrimSpace(os.Getenv("SSG_SERVE_PID")))
	return RestartInput{
		GOOS:          runtime.GOOS,
		PID:           pid,
		Exe:           config.SSGBinary(),
		Namespace:     config.WorkspaceHash(),
		Supervisor:    detectSupervisorFn(pid),
		EnvSupervisor: strings.TrimSpace(os.Getenv("SSG_SUPERVISOR")),
		ServePID:      servePID,
		ParentPID:     os.Getppid(),
	}
}

var SpawnFn = spawnDetached

func StartSuccessor(plan RestartPlan) error {
	if plan.Action != RestartSuccessor || plan.Exe == "" {
		return errors.New("lifecycle: the restart plan has no successor")
	}
	return SpawnFn(plan.Exe, plan.Args, plan.Env)
}

func spawnDetached(exe string, args, env []string) error {
	cmd := exec.Command(exe, args...)
	winhide.Hide(cmd)
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	if logF, err := os.OpenFile(config.DaemonLogPath(), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600); err == nil {
		cmd.Stdout = logF
		cmd.Stderr = logF
		defer logF.Close()
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
