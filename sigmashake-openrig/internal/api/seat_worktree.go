package api

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"sigmashake-openrig/internal/spec"
)

const wtBaseRef = "origin/main"

type seatScope struct {
	Cwd    string
	Branch string
	Env    map[string]string
}

func seatBranch(rig, seatID string) string { return "seat-" + rig + "-" + seatID }

const openrigProject = "sigmashake-openrig"

const claudeDirProject = ".claude"

func seatProjects(projects []string) []string {
	out := append([]string{}, projects...)
	for _, extra := range []string{openrigProject, claudeDirProject} {
		if !slices.ContainsFunc(out, func(p string) bool { return strings.EqualFold(p, extra) }) {
			out = append(out, extra)
		}
	}
	return out
}

func charterProject(repo, agent string) string {
	if repo == "" || agent == "" {
		return ""
	}
	target, ok := linkTarget(filepath.Join(repo, ".claude", "agents", agent+".md"))
	if !ok {
		return ""
	}
	return topProject(repo, target)
}

func worktreeProjects(repo string, m spec.Member) []string {
	projects := seatProjects(m.Worktree.Projects())
	if p := charterProject(repo, m.Agent); p != "" && !slices.Contains(projects, p) {
		projects = append(projects, p)
	}
	return projects
}

func wtCreateArgs(branch string, projects []string, role string, withRole bool) []string {
	args := []string{"switch", "-c", branch, "-b", wtBaseRef, "--no-cd", "--project", strings.Join(projects, ",")}
	if withRole {
		args = append(args, "--seat", role)
	}
	return args
}

func wtRejectsSeatFlag(stdout, stderr string) bool {
	text := strings.ToLower(stdout + stderr)
	if !strings.Contains(text, "seat") {
		return false
	}
	for _, w := range []string{"not defined", "unknown flag", "unknown option", "unrecognized"} {
		if strings.Contains(text, w) {
			return true
		}
	}
	return false
}

func wtPath(stdout string) (string, error) {
	path := ""
	for _, l := range strings.Split(stdout, "\n") {
		if t := strings.TrimSpace(l); t != "" {
			path = t
		}
	}
	if !filepath.IsAbs(path) {
		return "", errors.New("wt printed no absolute worktree path")
	}
	for _, seg := range strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == "." || seg == ".." {
			return "", errors.New("wt printed a path with a dot segment")
		}
	}
	return path, nil
}

func (s *Server) makeWorktree(ctx context.Context, repo, rig string, m spec.Member) (string, string, error) {
	if s.d.Wt == nil {
		return "", "", errors.New("worktree seats need wt, and this daemon has none")
	}
	branch := seatBranch(rig, m.ID)
	projects := worktreeProjects(repo, m)
	out, errText, err := s.d.Wt(ctx, repo, wtCreateArgs(branch, projects, m.EffectiveRole(), true)...)
	if err != nil && wtRejectsSeatFlag(out, errText) {
		s.d.Logf("seat %s: wt rejects --seat, made the worktree without it", spec.Address(m.ID, rig))
		out, errText, err = s.d.Wt(ctx, repo, wtCreateArgs(branch, projects, m.EffectiveRole(), false)...)
	}
	if err != nil {
		if out2, _, err2 := s.d.Wt(ctx, repo, "switch", "--no-cd", branch); err2 == nil {
			out, err = out2, nil
		}
	}
	if err != nil {
		return "", "", fmt.Errorf("seat worktree failed: %w: %s", err, firstLine(errText))
	}
	path, perr := wtPath(out)
	return path, branch, perr
}

func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(l); t != "" {
			if len(t) > 160 {
				t = t[:160]
			}
			return t
		}
	}
	return ""
}

func defaultSeatTmpRoot(goos, home, tempDir string, isDir func(string) bool) string {
	if goos != "linux" || home == "" {
		return tempDir
	}
	if ssd := filepath.Join(home, "ssd", "tmp"); isDir(ssd) {
		return filepath.Join(ssd, "seats")
	}
	return filepath.Join(home, "tmp", "seats")
}

func (s *Server) seatTmpRoot() string {
	if s.d.SeatTmpRoot != "" {
		return s.d.SeatTmpRoot
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = ""
	}
	isDir := func(p string) bool { fi, err := os.Stat(p); return err == nil && fi.IsDir() }
	return defaultSeatTmpRoot(runtime.GOOS, home, os.TempDir(), isDir)
}

func (s *Server) seatWorktree(ctx context.Context, sp spec.RigSpec, m spec.Member) (seatScope, error) {
	repo := sp.Cwd
	if repo == "" {
		repo = s.d.DefaultCwd
	}
	path, branch, err := s.makeWorktree(ctx, repo, sp.Name, m)
	if err != nil {
		return seatScope{}, err
	}
	tmp := filepath.Join(s.seatTmpRoot(), "openrig-"+sp.Name+"-"+m.ID)
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return seatScope{}, fmt.Errorf("seat tmp dir failed: %w", err)
	}
	return seatScope{Cwd: path, Branch: branch, Env: map[string]string{
		"SSG_SEAT_ROLE": m.EffectiveRole(),
		"SSG_SEAT_ID":   spec.Address(m.ID, sp.Name),
		"TMPDIR":        tmp,
	}}, nil
}
