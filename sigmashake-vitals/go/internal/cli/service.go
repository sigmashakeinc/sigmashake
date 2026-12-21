package cli

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/sigmashakeinc/sigmashake-vitals/internal/datadir"
	"github.com/sigmashakeinc/sigmashake-vitals/internal/server"
)

type serviceEnv struct {
	Exe     string
	Home    string
	DataDir string
	UID     int
	User    string
	Port    int
}

func (e serviceEnv) dashboardPort() int {
	if e.Port != 0 {
		return e.Port
	}
	return server.DefaultPort
}

type serviceOpts struct {
	Start    bool
	Watchdog bool
}

type serviceFile struct {
	Path    string
	Content string
	Mode    os.FileMode
	UTF16LE bool
}

func (f serviceFile) data() []byte {
	if f.UTF16LE {
		return utf16LEWithBOM(f.Content)
	}
	return []byte(f.Content)
}

type serviceCmd struct {
	Argv     []string
	Tolerate bool
}

type servicePlan struct {
	OS      string
	Files   []serviceFile
	Removes []string
	Cmds    []serviceCmd
	Notes   []string
}

func pathJoin(goos string, parts ...string) string {
	sep := "/"
	if goos == "windows" {
		sep = `\`
	}
	return strings.Join(parts, sep)
}

func systemctlUser(verb ...string) []string {
	return append([]string{"systemctl", "--user"}, verb...)
}

func planInstall(goos string, env serviceEnv, o serviceOpts) (servicePlan, error) {
	if env.Exe == "" {
		return servicePlan{}, fmt.Errorf("the path of the binary is unknown")
	}
	if o.Watchdog && goos != "linux" {
		return servicePlan{}, fmt.Errorf("--watchdog works on Linux only (it uses systemd)")
	}
	switch goos {
	case "linux":
		return planInstallLinux(env, o)
	case "darwin":
		return planInstallDarwin(env, o), nil
	case "windows":
		return planInstallWindows(env, o)
	}
	return servicePlan{}, fmt.Errorf("install-service supports linux, darwin, and windows, not %s", goos)
}

func planInstallLinux(env serviceEnv, o serviceOpts) (servicePlan, error) {
	const goos = "linux"
	p := servicePlan{OS: goos}
	unitDir := pathJoin(goos, env.Home, ".config", "systemd", "user")
	unit := pathJoin(goos, unitDir, systemdUnitName)
	dropin := pathJoin(goos, unitDir, systemdUnitName+".d", systemdDropinName)
	unitText, err := systemdUnitText(env.Exe, env.DataDir, env.Port)
	if err != nil {
		return servicePlan{}, err
	}
	p.Files = append(p.Files, serviceFile{Path: unit, Content: unitText, Mode: 0o644})
	if o.Watchdog {
		p.Files = append(p.Files, serviceFile{Path: dropin, Content: systemdDropinText(), Mode: 0o644})
	} else {
		p.Removes = append(p.Removes, dropin)
	}
	p.Cmds = append(p.Cmds,
		serviceCmd{Argv: systemctlUser("daemon-reload")},
		serviceCmd{Argv: systemctlUser("enable", systemdUnitName)},
	)
	if o.Start {
		p.Cmds = append(p.Cmds, serviceCmd{Argv: systemctlUser("restart", systemdUnitName)})
	}
	return p, nil
}

func planInstallDarwin(env serviceEnv, o serviceOpts) servicePlan {
	const goos = "darwin"
	p := servicePlan{OS: goos}
	plist := pathJoin(goos, env.Home, "Library", "LaunchAgents", launchdLabel+".plist")
	logPath := pathJoin(goos, env.Home, "Library", "Logs", "sigmashake-vitals.log")
	target := fmt.Sprintf("gui/%d", env.UID)
	p.Files = append(p.Files, serviceFile{Path: plist, Content: launchdPlistText(env.Exe, logPath, env.Port), Mode: 0o644})
	if !o.Start {
		p.Notes = append(p.Notes, "The agent loads at the next login. To load it now: "+
			commandLine([]string{"launchctl", "bootstrap", target, plist}))
		return p
	}
	p.Cmds = append(p.Cmds,
		serviceCmd{Argv: []string{"launchctl", "bootout", target + "/" + launchdLabel}, Tolerate: true},
		serviceCmd{Argv: []string{"launchctl", "bootstrap", target, plist}},
	)
	return p
}

func planInstallWindows(env serviceEnv, o serviceOpts) (servicePlan, error) {
	const goos = "windows"
	if env.User == "" {
		return servicePlan{}, fmt.Errorf("the account name is unknown, so the logon trigger has no user")
	}
	p := servicePlan{OS: goos}
	xmlPath := pathJoin(goos, env.DataDir, schtasksXMLName)
	p.Files = append(p.Files, serviceFile{
		Path: xmlPath, Content: schtasksTaskXML(env.Exe, env.User), Mode: 0o644, UTF16LE: true,
	})
	p.Cmds = append(p.Cmds, serviceCmd{Argv: schtasksCreateArgs(xmlPath)})
	if env.Port != 0 {
		p.Notes = append(p.Notes, fmt.Sprintf("Task Scheduler does not pass SIGMASHAKE_VITALS_PORT to the daemon. "+
			"To use port %d, set it for your account: setx SIGMASHAKE_VITALS_PORT %d", env.Port, env.Port))
	}
	if o.Start {
		p.Cmds = append(p.Cmds, serviceCmd{Argv: schtasksRunArgs()})
	} else {
		p.Notes = append(p.Notes, "The task starts at the next logon. To start it now: "+commandLine(schtasksRunArgs()))
	}
	return p, nil
}

func planUninstall(goos string, env serviceEnv) (servicePlan, error) {
	p := servicePlan{OS: goos}
	switch goos {
	case "linux":
		unitDir := pathJoin(goos, env.Home, ".config", "systemd", "user")
		p.Cmds = append(p.Cmds, serviceCmd{Argv: systemctlUser("disable", "--now", systemdUnitName), Tolerate: true})
		p.Removes = append(p.Removes,
			pathJoin(goos, unitDir, systemdUnitName+".d", systemdDropinName),
			pathJoin(goos, unitDir, systemdUnitName),
		)
		p.Cmds = append(p.Cmds, serviceCmd{Argv: systemctlUser("daemon-reload")})
	case "darwin":
		target := fmt.Sprintf("gui/%d", env.UID)
		p.Cmds = append(p.Cmds, serviceCmd{Argv: []string{"launchctl", "bootout", target + "/" + launchdLabel}, Tolerate: true})
		p.Removes = append(p.Removes, pathJoin(goos, env.Home, "Library", "LaunchAgents", launchdLabel+".plist"))
	case "windows":
		p.Cmds = append(p.Cmds,
			serviceCmd{Argv: schtasksEndArgs(), Tolerate: true},
			serviceCmd{Argv: schtasksDeleteArgs(), Tolerate: true},
		)
		p.Removes = append(p.Removes, pathJoin(goos, env.DataDir, schtasksXMLName))
	default:
		return servicePlan{}, fmt.Errorf("uninstall-service supports linux, darwin, and windows, not %s", goos)
	}
	return p, nil
}

type serviceIO struct {
	Run    func(argv []string) ([]byte, error)
	Write  func(path string, data []byte, mode os.FileMode) error
	Remove func(path string) error
}

func realServiceIO() serviceIO {
	return serviceIO{
		Run: runHostCommand,
		Write: func(path string, data []byte, mode os.FileMode) error {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return err
			}
			return os.WriteFile(path, data, mode)
		},
		Remove: func(path string) error {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return err
			}
			return nil
		},
	}
}

func printPlan(w io.Writer, p servicePlan) {
	for _, f := range p.Files {
		enc := ""
		if f.UTF16LE {
			enc = ", UTF-16 LE with BOM"
		}
		fmt.Fprintf(w, "write %s (mode %04o%s)\n----\n%s----\n", f.Path, f.Mode, enc, f.Content)
	}
	for _, r := range p.Removes {
		fmt.Fprintf(w, "remove %s\n", r)
	}
	for _, c := range p.Cmds {
		fmt.Fprintf(w, "run %s\n", commandLine(c.Argv))
	}
	for _, n := range p.Notes {
		fmt.Fprintf(w, "note: %s\n", n)
	}
}

func applyPlan(w io.Writer, p servicePlan, sio serviceIO) error {
	for _, f := range p.Files {
		if err := sio.Write(f.Path, f.data(), f.Mode); err != nil {
			return fmt.Errorf("write %s: %w", f.Path, err)
		}
		fmt.Fprintf(w, "wrote %s\n", f.Path)
	}
	for _, r := range p.Removes {
		if err := sio.Remove(r); err != nil {
			return fmt.Errorf("remove %s: %w", r, err)
		}
		fmt.Fprintf(w, "removed %s\n", r)
	}
	for _, c := range p.Cmds {
		out, err := sio.Run(c.Argv)
		line := commandLine(c.Argv)
		if err != nil {
			msg := strings.TrimSpace(string(out))
			if c.Tolerate {
				fmt.Fprintf(w, "note: %s failed (%v). The plan goes on. %s\n", line, err, msg)
				continue
			}
			return fmt.Errorf("%s: %w: %s", line, err, msg)
		}
		fmt.Fprintf(w, "ran %s\n", line)
	}
	for _, n := range p.Notes {
		fmt.Fprintf(w, "note: %s\n", n)
	}
	return nil
}

func serviceDataDir(home string) string {
	dir, err := datadir.Path()
	if err != nil {
		return filepath.Join(home, ".config", "sigmashake-vitals")
	}
	return dir
}

var accountName = currentAccount

func currentAccount() string {
	return accountFrom(user.Current, os.Getenv)
}

func accountFrom(lookup func() (*user.User, error), getenv func(string) string) string {
	if u, err := lookup(); err == nil && u != nil && u.Username != "" {
		return u.Username
	}
	if v := getenv("USERNAME"); v != "" {
		return v
	}
	return getenv("USER")
}

func currentServiceEnv() (serviceEnv, error) {
	exe, err := os.Executable()
	if err != nil {
		return serviceEnv{}, fmt.Errorf("find the binary: %w", err)
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return serviceEnv{}, fmt.Errorf("find the home directory: %w", err)
	}
	return serviceEnv{
		Exe: exe, Home: home, DataDir: serviceDataDir(home), UID: os.Getuid(),
		User: accountName(), Port: server.PortFromEnv(),
	}, nil
}

type serviceFlags struct {
	osName   string
	dry      bool
	noStart  bool
	watchdog bool
}

func parseServiceFlags(name string, args []string, stderr io.Writer) (serviceFlags, bool) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	var f serviceFlags
	fs.BoolVar(&f.dry, "dry-run", false, "print the files and commands, and change nothing")
	fs.StringVar(&f.osName, "os", runtime.GOOS, "target OS: linux, darwin, or windows (only with --dry-run)")
	fs.BoolVar(&f.noStart, "no-start", false, "install the service, but do not start it now")
	fs.BoolVar(&f.watchdog, "watchdog", false, "Linux only: install the Type=notify watchdog drop-in")
	if err := fs.Parse(args); err != nil {
		return serviceFlags{}, false
	}
	return f, true
}

func buildServicePlan(f serviceFlags, uninstall bool, env serviceEnv) (servicePlan, error) {
	if uninstall {
		return planUninstall(f.osName, env)
	}
	return planInstall(f.osName, env, serviceOpts{Start: !f.noStart, Watchdog: f.watchdog})
}

func runService(args []string, uninstall bool, stdout, stderr io.Writer, sio serviceIO) int {
	name := "install-service"
	if uninstall {
		name = "uninstall-service"
	}
	f, ok := parseServiceFlags(name, args, stderr)
	if !ok {
		return 2
	}
	if f.osName != runtime.GOOS && !f.dry {
		fmt.Fprintf(stderr, "vitals %s: --os needs --dry-run (this host is %s)\n", name, runtime.GOOS)
		return 2
	}
	env, err := currentServiceEnv()
	if err != nil {
		fmt.Fprintf(stderr, "vitals %s: %v\n", name, err)
		return 1
	}
	plan, err := buildServicePlan(f, uninstall, env)
	if err != nil {
		fmt.Fprintf(stderr, "vitals %s: %v\n", name, err)
		return 2
	}
	if f.dry {
		fmt.Fprintf(stdout, "dry-run: %s for %s. Nothing changes.\n", name, plan.OS)
		printPlan(stdout, plan)
		return 0
	}
	if err := applyPlan(stdout, plan, sio); err != nil {
		fmt.Fprintf(stderr, "vitals %s: %v\n", name, err)
		return 1
	}
	if !uninstall {
		fmt.Fprintf(stdout, "dashboard: http://127.0.0.1:%d\n", env.dashboardPort())
	}
	return 0
}
