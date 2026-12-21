package headless

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/sigmashakeinc/ssg-desktop/internal/daemon"
)

const (
	VersionFlag = "--version"
	StatusFlag  = "--status"
	CLIFlag     = "--cli"
)

const ProductName = "sigmashake-desktop-linux"

type Command string

const (
	CommandVersion Command = "version"
	CommandStatus  Command = "status"
)

func CommandIn(args []string) (Command, bool) {
	for i, arg := range args {
		switch strings.ToLower(arg) {
		case VersionFlag:
			return CommandVersion, true
		case StatusFlag:
			return CommandStatus, true
		case CLIFlag:
			sub := "status"
			if i+1 < len(args) {
				sub = strings.ToLower(strings.TrimSpace(args[i+1]))
			}
			if sub == string(CommandVersion) {
				return CommandVersion, true
			}
			return CommandStatus, true
		}
	}
	return "", false
}

func Arch() string {
	if runtime.GOARCH == "amd64" {
		return "x64"
	}
	return runtime.GOARCH
}

type versionDoc struct {
	Command  string `json:"command"`
	OK       bool   `json:"ok"`
	Name     string `json:"name"`
	Version  string `json:"version"`
	Platform string `json:"platform"`
	Arch     string `json:"arch"`
}

type ssgBinary struct {
	Path   *string `json:"path"`
	Exists bool    `json:"exists"`
}

type wizardInfo struct {
	Path   string          `json:"path"`
	Exists bool            `json:"exists"`
	State  json.RawMessage `json:"state"`
}

type statusDoc struct {
	Command        string     `json:"command"`
	OK             bool       `json:"ok"`
	Version        string     `json:"version"`
	Platform       string     `json:"platform"`
	Arch           string     `json:"arch"`
	SigmashakeHome string     `json:"sigmashakeHome"`
	SsgBinary      ssgBinary  `json:"ssgBinary"`
	Wizard         wizardInfo `json:"wizard"`
}

func VersionDocument(version string) string {
	return indent(versionDoc{
		Command: "version", OK: true, Name: ProductName, Version: version,
		Platform: "linux", Arch: Arch(),
	})
}

type Deps struct {
	Home       string
	ResolveSsg func() (string, error)
}

func DefaultDeps() Deps {
	return Deps{Home: daemon.SigmashakeHome(), ResolveSsg: daemon.ResolveSsgBinary}
}

func StatusDocument(version string, d Deps) string {
	wizardPath := filepath.Join(d.Home, "wizard.json")
	wiz := wizardInfo{Path: wizardPath, State: json.RawMessage("null")}
	if raw, err := os.ReadFile(wizardPath); err == nil && json.Valid(raw) {
		wiz.Exists, wiz.State = true, json.RawMessage(raw)
	}
	var ssg ssgBinary
	if d.ResolveSsg != nil {
		if p, err := d.ResolveSsg(); err == nil && p != "" {
			ssg = ssgBinary{Path: &p, Exists: true}
		}
	}
	return indent(statusDoc{
		Command: "status", OK: true, Version: version, Platform: "linux", Arch: Arch(),
		SigmashakeHome: d.Home, SsgBinary: ssg, Wizard: wiz,
	})
}

func indent(v any) string {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return `{"ok":false}`
	}
	return string(raw)
}

func Run(args []string, version string, d Deps, out io.Writer) (handled bool, code int) {
	cmd, ok := CommandIn(args)
	if !ok {
		return false, 0
	}
	doc := VersionDocument(version)
	if cmd == CommandStatus {
		doc = StatusDocument(version, d)
	}
	_, _ = fmt.Fprintln(out, doc)
	return true, 0
}
