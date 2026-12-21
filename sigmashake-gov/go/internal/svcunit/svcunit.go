package svcunit

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
)

const (
	WindowsRunKey = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`
	Marker        = "managed-by: ssg devkit"
)

func Name(id string) string { return "sigmashake-" + id }

func Label(id string) string { return "com.sigmashake." + id }

type Spec struct {
	//goperf:ignore GP001 the exported input type shared across packages has a fixed field order
	GOOS      string
	ID        string
	Exe       string
	Args      []string
	Home      string
	Uid       int
	PathEnv   string
	Marker    string
	Repair    bool
	WorkDir   string
	SkipStart bool
}

type Plan struct {
	File             string
	Content          string
	Pre              [][]string
	Cmds             [][]string
	Alt              []string
	RegName, RegData string
}

func (p Plan) Show() string {
	parts := make([]string, 0, len(p.Cmds))
	if p.File != "" {
		parts = append(parts, "write "+p.File)
	}
	for _, c := range p.Cmds {
		parts = append(parts, QuoteJoin(c))
	}
	s := strings.Join(parts, "; ")
	if p.Alt != nil {
		s += " (if that fails: " + QuoteJoin(p.Alt) + ")"
	}
	return s
}

func QuoteJoin(argv []string) string {
	parts := make([]string, len(argv))
	for i, a := range argv {
		if a == "" || strings.ContainsAny(a, " \t\"'") {
			a = `"` + strings.ReplaceAll(a, `"`, `\"`) + `"`
		}
		parts[i] = a
	}
	return strings.Join(parts, " ")
}

func join(goos string, parts ...string) string {
	if goos == "windows" {
		return strings.Join(parts, `\`)
	}
	return strings.Join(parts, "/")
}

func UnitFile(goos, home, id string) string {
	switch goos {
	case "linux":
		return join(goos, home, ".config", "systemd", "user", Name(id)+".service")
	case "darwin":
		return join(goos, home, "Library", "LaunchAgents", Label(id)+".plist")
	}
	return ""
}

func PlanFor(s Spec) (Plan, error) {
	switch s.GOOS {
	case "linux":
		file := UnitFile(s.GOOS, s.Home, s.ID)
		cmds := [][]string{
			{"systemctl", "--user", "daemon-reload"},
			{"systemctl", "--user", "enable", "--now", Name(s.ID) + ".service"},
		}
		if s.Repair {
			cmds = append(cmds, []string{"systemctl", "--user", "restart", Name(s.ID) + ".service"})
		}
		return Plan{
			File:    file,
			Content: SystemdUnitIn(s.WorkDir, s.ID, s.Exe, s.Args, s.PathEnv, s.Marker),
			Cmds:    cmds,
		}, nil
	case "darwin":
		file := UnitFile(s.GOOS, s.Home, s.ID)
		domain := "gui/" + strconv.Itoa(s.Uid)
		log := join(s.GOOS, s.Home, "Library", "Logs", Name(s.ID)+".log")
		p := Plan{
			File:    file,
			Content: LaunchdPlistIn(s.WorkDir, s.ID, s.Exe, s.Args, s.Home, s.PathEnv, log, s.Marker),
			Cmds:    [][]string{{"launchctl", "bootstrap", domain, file}},
			Alt:     []string{"launchctl", "kickstart", domain + "/" + Label(s.ID)},
		}
		if s.Repair {
			p.Pre = [][]string{{"launchctl", "bootout", domain + "/" + Label(s.ID)}}
			p.Alt = []string{"launchctl", "kickstart", "-k", domain + "/" + Label(s.ID)}
		}
		return p, nil
	case "windows":
		data := WindowsRunData(s.Exe, s.Args)
		cmds := [][]string{WindowsRegAdd(Name(s.ID), data)}
		if !s.SkipStart {
			cmds = append(cmds, WindowsStartIn(s.WorkDir, s.Exe, s.Args))
		}
		return Plan{Cmds: cmds, RegName: Name(s.ID), RegData: data}, nil
	}
	return Plan{}, fmt.Errorf("services are not supported on %s", s.GOOS)
}

func StopCmd(goos string, uid int, id string) string {
	switch goos {
	case "linux":
		return "systemctl --user disable --now " + Name(id) + ".service"
	case "darwin":
		return "launchctl bootout gui/" + strconv.Itoa(uid) + "/" + Label(id)
	case "windows":
		return "reg delete " + WindowsRunKey + " /v " + Name(id) + " /f"
	}
	return ""
}

func SystemdQuote(s string) string {
	s = strings.ReplaceAll(s, "%", "%%")
	if s == "" || strings.ContainsAny(s, " \t\"'\\") {
		s = strings.ReplaceAll(s, `\`, `\\`)
		s = strings.ReplaceAll(s, `"`, `\"`)
		return `"` + s + `"`
	}
	return s
}

func SystemdUnit(id, exe string, args []string, pathEnv, marker string) string {
	return SystemdUnitIn("", id, exe, args, pathEnv, marker)
}

func SystemdUnitIn(workDir, id, exe string, args []string, pathEnv, marker string) string {
	words := []string{SystemdQuote(exe)}
	for _, a := range args {
		words = append(words, SystemdQuote(a))
	}
	head := ""
	if marker != "" {
		head = "# " + marker + "\n"
	}
	wd := ""
	if workDir != "" {
		wd = "WorkingDirectory=" + strings.ReplaceAll(workDir, "%", "%%") + "\n"
	}
	return head + "[Unit]\n" +
		"Description=SigmaShake " + id + " service\n" +
		"After=network.target\n\n" +
		"[Service]\n" +
		"ExecStart=" + strings.Join(words, " ") + "\n" +
		wd +
		"Environment=" + SystemdQuote("PATH="+pathEnv) + "\n" +
		"Restart=always\n" +
		"RestartSec=10\n\n" +
		"[Install]\n" +
		"WantedBy=default.target\n"
}

func XMLEsc(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func LaunchdPlist(id, exe string, args []string, home, pathEnv, logPath, marker string) string {
	return LaunchdPlistIn("", id, exe, args, home, pathEnv, logPath, marker)
}

func LaunchdPlistIn(workDir, id, exe string, args []string, home, pathEnv, logPath, marker string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
`)
	if marker != "" {
		b.WriteString("<!-- " + XMLEsc(marker) + " -->\n")
	}
	b.WriteString(`<plist version="1.0">
<dict>
  <key>Label</key>
  <string>` + XMLEsc(Label(id)) + `</string>
  <key>ProgramArguments</key>
  <array>
    <string>` + XMLEsc(exe) + `</string>
`)
	for _, a := range args {
		b.WriteString("    <string>" + XMLEsc(a) + "</string>\n")
	}
	b.WriteString("  </array>\n")
	if workDir != "" {
		b.WriteString("  <key>WorkingDirectory</key>\n  <string>" + XMLEsc(workDir) + "</string>\n")
	}
	b.WriteString(`  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>ThrottleInterval</key>
  <integer>10</integer>
  <key>ProcessType</key>
  <string>Standard</string>
  <key>StandardOutPath</key>
  <string>` + XMLEsc(logPath) + `</string>
  <key>StandardErrorPath</key>
  <string>` + XMLEsc(logPath) + `</string>
  <key>EnvironmentVariables</key>
  <dict>
    <key>HOME</key>
    <string>` + XMLEsc(home) + `</string>
    <key>PATH</key>
    <string>` + XMLEsc(pathEnv) + `</string>
  </dict>
</dict>
</plist>
`)
	return b.String()
}

func winArgs(args []string) string {
	q := make([]string, len(args))
	for i, a := range args {
		if strings.ContainsAny(a, " \t") {
			a = `"` + a + `"`
		}
		q[i] = a
	}
	return strings.Join(q, " ")
}

func WindowsRunData(exe string, args []string) string {
	return `"` + exe + `" ` + winArgs(args)
}

func WindowsRegAdd(name, data string) []string {
	return []string{"reg", "add", WindowsRunKey, "/v", name, "/t", "REG_SZ", "/d", data, "/f"}
}

func WindowsRegQuery(name string) []string {
	return []string{"reg", "query", WindowsRunKey, "/v", name}
}

func WindowsStart(exe string, args []string) []string { return WindowsStartIn("", exe, args) }

func WindowsStartIn(workDir, exe string, args []string) []string {
	q := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	script := "Start-Process -WindowStyle Hidden -FilePath " + q(exe) + " -ArgumentList " + q(winArgs(args))
	if workDir != "" {
		script += " -WorkingDirectory " + q(workDir)
	}
	return []string{"powershell", "-NoProfile", "-Command", script}
}
