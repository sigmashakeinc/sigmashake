package main

import (
	"log"
	"os"
	"path/filepath"

	"github.com/sigmashakeinc/sigmashake-vitals/internal/cli"
	"github.com/sigmashakeinc/sigmashake-vitals/internal/daemon"
	"github.com/sigmashakeinc/sigmashake-vitals/internal/gate"
	"github.com/sigmashakeinc/sigmashake-vitals/internal/vmodel"
)

func init() {
	cli.RegisterGateFactory(func(repoRoot string) daemon.GateReader {
		if repoRoot != "" {
			return gate.New(repoRoot)
		}
		root, found := resolveRepoRoot()
		return gateForRoot(root, found)
	})
}

func main() {
	os.Exit(cli.Execute(os.Args[1:]))
}

func gateForRoot(repoRoot string, found bool) daemon.GateReader {
	if found {
		return gate.New(repoRoot)
	}
	log.Print("vitals: no monorepo checkout found; repo-dependent features off: build-gate integration (gate light and gate events)")
	return offGates{}
}

type offGates struct{}

func (offGates) Read() []vmodel.Gate { return nil }

func (offGates) Present() bool { return false }

func (offGates) Note() string {
	return "Build-gate integration is off: no monorepo checkout was found on this host."
}

func resolveRepoRoot() (string, bool) {
	if exe, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			if root, ok := findRepoRoot(filepath.Dir(real)); ok {
				return root, true
			}
		}
	}
	if wd, err := os.Getwd(); err == nil {
		return findRepoRoot(wd)
	}
	return "", false
}

func findRepoRoot(start string) (string, bool) {
	dir := start
	for i := 0; i < 10; i++ {
		candidate := filepath.Join(dir, "scripts", "build-gate.sh")
		if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
			return dir, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", false
}
