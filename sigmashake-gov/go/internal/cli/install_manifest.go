package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const manifestRelPath = ".sigmashake/install-manifest.json"

const manifestMaxLinesForLCS = 5000

type manifestSnapshot struct {
	path    string
	existed bool
	lines   []string
}

type manifestTouch struct {
	path    string
	source  string
	summary string
}

func snapshotForManifest(path string) manifestSnapshot {
	data, err := os.ReadFile(path)
	if err != nil {
		return manifestSnapshot{path: path, existed: false}
	}
	return manifestSnapshot{path: path, existed: true, lines: manifestSplitLines(string(data))}
}

func manifestSplitLines(content string) []string {
	if content == "" {
		return nil
	}
	lines := strings.Split(content, "\n")
	if n := len(lines); n > 0 && lines[n-1] == "" {
		lines = lines[:n-1]
	}
	return lines
}

func manifestDiff(before, after manifestSnapshot) entryDiff {
	path := after.path
	if !after.existed {
		path = before.path
	}
	switch {
	case !before.existed && !after.existed:
		return entryDiff{Kind: "create", Path: path, Unchanged: true}
	case !before.existed && after.existed:
		return entryDiff{Kind: "create", Path: path, Added: len(after.lines), Unchanged: len(after.lines) == 0}
	case before.existed && !after.existed:
		return entryDiff{Kind: "delete", Path: path, Removed: len(before.lines), Unchanged: false}
	}
	if manifestLinesEqual(before.lines, after.lines) {
		return entryDiff{Kind: "modify", Path: path, Unchanged: true}
	}
	added, removed := manifestLCSCounts(before.lines, after.lines)
	return entryDiff{Kind: "modify", Path: path, Added: added, Removed: removed, Unchanged: false}
}

func manifestLinesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func manifestLCSCounts(before, after []string) (added, removed int) {
	n, m := len(before), len(after)
	if n > manifestMaxLinesForLCS || m > manifestMaxLinesForLCS {
		return m, n
	}
	lcs := make([]int, (n+1)*(m+1))
	at := func(i, j int) int { return lcs[i*(m+1)+j] }
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if before[i] == after[j] {
				lcs[i*(m+1)+j] = at(i+1, j+1) + 1
			} else if at(i+1, j) >= at(i, j+1) {
				lcs[i*(m+1)+j] = at(i+1, j)
			} else {
				lcs[i*(m+1)+j] = at(i, j+1)
			}
		}
	}
	common := at(0, 0)
	return m - common, n - common
}

func readInstallManifest(projectDir string) installManifest {
	empty := installManifest{
		SchemaVersion: 1,
		ProjectRoot:   projectDir,
		InitializedAt: time.Now().UTC().Format(time.RFC3339),
		Entries:       []manifestEntry{},
	}
	data, err := os.ReadFile(filepath.Join(projectDir, manifestRelPath))
	if err != nil {
		return empty
	}
	var m installManifest
	if json.Unmarshal(data, &m) != nil || m.Entries == nil {
		return empty
	}
	if m.SchemaVersion == 0 {
		m.SchemaVersion = 1
	}
	if m.ProjectRoot == "" {
		m.ProjectRoot = projectDir
	}
	return m
}

func appendInstallManifest(projectDir, ssgVersion string, befores map[string]manifestSnapshot, touches []manifestTouch) {
	type pending struct {
		source  string
		summary string
		diff    entryDiff
	}
	var actionable []pending
	for _, t := range touches {
		before, ok := befores[t.path]
		if !ok {
			before = manifestSnapshot{path: t.path, existed: false}
		}
		after := snapshotForManifest(t.path)
		d := manifestDiff(before, after)
		if d.Unchanged {
			continue
		}
		actionable = append(actionable, pending{source: t.source, summary: t.summary, diff: d})
	}
	if len(actionable) == 0 {
		return
	}

	manifest := readInstallManifest(projectDir)
	now := time.Now().UTC().Format(time.RFC3339)
	for _, p := range actionable {
		manifest.Entries = append(manifest.Entries, manifestEntry{
			Timestamp:  now,
			SSGVersion: ssgVersion,
			Source:     p.source,
			Summary:    p.summary,
			Diff:       p.diff,
		})
	}

	dir := filepath.Join(projectDir, ".sigmashake")
	if mkErr := os.MkdirAll(dir, 0o755); mkErr != nil {
		return
	}
	b, mErr := json.MarshalIndent(manifest, "", "  ")
	if mErr != nil {
		return
	}
	_ = atomicWrite(filepath.Join(projectDir, manifestRelPath), string(b)+"\n")
}

func manifestCreatedPaths(m installManifest) []string {
	latest := latestPerPath(m.Entries)
	var out []string
	for _, e := range latest {
		if e.Diff.Kind == "create" {
			out = append(out, e.Diff.Path)
		}
	}
	return out
}

func manifestProjectScaffoldDir(projectRoot, p string) bool {
	scaffold := filepath.Join(projectRoot, ".sigmashake") + string(filepath.Separator)
	abs := p
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(projectRoot, p)
	}
	return strings.HasPrefix(filepath.Clean(abs)+string(filepath.Separator), scaffold)
}
