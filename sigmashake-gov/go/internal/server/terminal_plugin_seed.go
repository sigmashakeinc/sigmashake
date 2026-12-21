package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"
)

const terminalPluginID = "terminal"

const terminalPluginVersion = "1.0.1"

var terminalPluginManifest = map[string]any{
	"id":          terminalPluginID,
	"version":     terminalPluginVersion,
	"name":        "Terminal",
	"description": "GHOSTMUX persistent terminal — tmux-style multi-session PTY with coding-agent launcher.",
	"entry":       "index.html",
	"nav": []map[string]any{
		{
			"label":   "Terminal",
			"path":    "/plugins/terminal/",
			"section": "tools",
			"order":   30,
		},
	},
}

func terminalPluginInstallRecord() map[string]any {
	return map[string]any{
		"id":                  terminalPluginID,
		"version":             terminalPluginVersion,
		"installed_at":        time.Now().UTC().Format(time.RFC3339),
		"source_pack_id":      nil,
		"source_repo":         nil,
		"content_hash":        "",
		"signing_fingerprint": "",
		"enabled":             true,
		"category":            "developer",
		"author_github":       nil,
		"homepage_url":        nil,
		"repo_url":            nil,
	}
}

var terminalPluginManifestGateFields = []string{"version", "name", "entry"}

func terminalPluginConvergeManifest(manifestPath string) bool {
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return false
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		fmt.Fprintf(os.Stderr, "ssg: terminal plugin seed: plugin.json is not valid JSON, leaving it as-is: %v\n", err)
		return false
	}
	changed := false
	for _, key := range terminalPluginManifestGateFields {
		want := terminalPluginManifest[key]
		if got, ok := doc[key]; !ok || got != want {
			doc[key] = want
			changed = true
		}
	}
	if !changed {
		return false
	}
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "ssg: terminal plugin seed: marshal converged plugin.json: %v\n", err)
		return false
	}
	if werr := pluginSeedWriteTop(manifestPath, append(b, '\n'), 0o644); werr != nil {
		fmt.Fprintf(os.Stderr, "ssg: terminal plugin seed: write converged plugin.json: %v\n", werr)
		return false
	}
	return true
}

var terminalPluginBundleFiles = [][2]string{
	{"terminal_plugin_dist/index.html", "index.html"},
	{"terminal_plugin_dist/app.js", "app.js"},
	{"terminal_plugin_dist/app.css", "app.css"},
}

func terminalPluginEmbeddedIndex() []byte {
	b, err := terminalPluginEmbedFS.ReadFile("terminal_plugin_dist/index.html")
	if err != nil {
		return nil
	}
	return b
}

func terminalPluginIsPlaceholder(indexHTML []byte) bool {
	sentinel := []byte(terminalPluginBundleSentinel)
	return len(indexHTML) < 200 || bytes.Contains(indexHTML[:min(len(indexHTML), len(sentinel)+4)], sentinel)
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

const terminalPluginBundleMetaFile = ".bundle-meta.json"

type terminalPluginBundleMeta struct {
	ContentHash string `json:"content_hash"`
	BuildStamp  int64  `json:"build_stamp"`
	UpdatedAt   string `json:"updated_at"`
}

type terminalPluginSeedDecision int

const (
	terminalPluginDecisionNoop terminalPluginSeedDecision = iota
	terminalPluginDecisionSeeded
	terminalPluginDecisionReplacedPlaceholder
	terminalPluginDecisionReplacedNewer
	terminalPluginDecisionSkippedNewerOnDisk
)

func (d terminalPluginSeedDecision) label() string {
	switch d {
	case terminalPluginDecisionNoop:
		return "no-op-identical"
	case terminalPluginDecisionSeeded:
		return "seeded"
	case terminalPluginDecisionReplacedPlaceholder:
		return "replaced-placeholder"
	case terminalPluginDecisionReplacedNewer:
		return "replaced-newer"
	case terminalPluginDecisionSkippedNewerOnDisk:
		return "skipped-newer-on-disk"
	default:
		return "unknown"
	}
}

var terminalPluginProcessStart = time.Now()

var terminalPluginBuildStampFn = terminalPluginDefaultBuildStamp

func terminalPluginDefaultBuildStamp() int64 {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return 0
	}
	var vcsTime, vcsModified string
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.time":
			vcsTime = s.Value
		case "vcs.modified":
			vcsModified = s.Value
		}
	}
	if vcsTime == "" {
		return 0
	}
	if vcsModified == "true" {
		return terminalPluginProcessStart.Unix()
	}
	t, err := time.Parse(time.RFC3339, vcsTime)
	if err != nil {
		return 0
	}
	return t.Unix()
}

func terminalPluginBundleHash(get func(destName string) ([]byte, bool)) (string, bool) {
	h := sha256.New()
	any := false
	for _, pair := range terminalPluginBundleFiles {
		destName := pair[1]
		data, ok := get(destName)
		if !ok {
			continue
		}
		any = true
		h.Write([]byte(destName))
		h.Write([]byte{0})
		h.Write(data)
		h.Write([]byte{0})
	}
	if !any {
		return "", false
	}
	return hex.EncodeToString(h.Sum(nil)), true
}

func terminalPluginReadBundleMeta(distDir string) *terminalPluginBundleMeta {
	raw, err := os.ReadFile(filepath.Join(distDir, terminalPluginBundleMetaFile))
	if err != nil {
		return nil
	}
	var m terminalPluginBundleMeta
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil
	}
	return &m
}

func terminalPluginWriteBundleMeta(distDir, contentHash string, buildStamp int64) {
	m := terminalPluginBundleMeta{
		ContentHash: contentHash,
		BuildStamp:  buildStamp,
		UpdatedAt:   time.Now().UTC().Format(time.RFC3339),
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "ssg: terminal plugin seed: marshal bundle meta: %v\n", err)
		return
	}
	if werr := pluginSeedWriteDist(filepath.Join(distDir, terminalPluginBundleMetaFile), append(b, '\n'), 0o644); werr != nil {
		fmt.Fprintf(os.Stderr, "ssg: terminal plugin seed: write bundle meta: %v\n", werr)
	}
}

func seedTerminalPlugin(root string) {
	fmt.Fprintf(os.Stderr, "ssg: terminal plugin seed: root=%s\n", root)

	dir := filepath.Join(root, terminalPluginID)
	distDir := filepath.Join(dir, "dist")

	if !pluginSeedPrepareDirs("terminal", dir) {
		return
	}

	seedTerminalPluginManifest(dir)
	seedTerminalPluginInstallRecord(dir)

	embeddedIndex := terminalPluginEmbeddedIndex()
	if embeddedIndex == nil {
		fmt.Fprintf(os.Stderr, "ssg: terminal plugin seed: embedded index.html unreadable — skipping bundle seed\n")
		return
	}

	onDiskRead := seedTerminalPluginDiskReader(distDir)

	embeddedHash, _ := terminalPluginBundleHash(seedTerminalPluginEmbeddedRead)
	embeddedStamp := terminalPluginBuildStampFn()

	onDiskIndex, onDiskIndexErr := os.ReadFile(filepath.Join(distDir, "index.html"))

	allIdentical := onDiskIndexErr == nil && seedTerminalPluginBundleIdentical(onDiskRead)

	decision, reason, diskStamp := seedTerminalPluginDecide(distDir, onDiskIndex, onDiskIndexErr, allIdentical, embeddedStamp, onDiskRead)

	if decision == terminalPluginDecisionNoop {
		fmt.Fprintf(os.Stderr, "ssg: terminal plugin seed: no-op-identical (root=%s, reason=%s)\n", root, reason)
		return
	}
	if decision == terminalPluginDecisionSkippedNewerOnDisk {
		fmt.Fprintf(os.Stderr, "ssg: terminal plugin seed: skipped-newer-on-disk (root=%s, reason=%s, embedded_stamp=%d, disk_stamp=%d)\n",
			root, reason, embeddedStamp, diskStamp)
		return
	}

	bundleWrote := seedTerminalPluginWriteBundle(distDir)
	terminalPluginWriteBundleMeta(distDir, embeddedHash, embeddedStamp)
	fmt.Fprintf(os.Stderr, "ssg: terminal plugin seed: ok (root=%s, bundle=wrote %d/%d files, decision=%s, reason=%s)\n",
		root, bundleWrote, len(terminalPluginBundleFiles), decision.label(), reason)
}

func seedTerminalPluginManifest(dir string) {
	manifestPath := filepath.Join(dir, "plugin.json")
	if _, err := os.Stat(manifestPath); os.IsNotExist(err) {
		b, _ := json.MarshalIndent(terminalPluginManifest, "", "  ")
		if werr := pluginSeedWriteTop(manifestPath, append(b, '\n'), 0o644); werr != nil {
			fmt.Fprintf(os.Stderr, "ssg: terminal plugin seed: write plugin.json: %v\n", werr)
		}
	} else if terminalPluginConvergeManifest(manifestPath) {
		fmt.Fprintf(os.Stderr, "ssg: terminal plugin seed: converged stale plugin.json to version=%s\n", terminalPluginVersion)
	}
}

func seedTerminalPluginInstallRecord(dir string) {
	installPath := filepath.Join(dir, ".installed.json")
	if _, err := os.Stat(installPath); os.IsNotExist(err) {
		b, _ := json.MarshalIndent(terminalPluginInstallRecord(), "", "  ")
		if werr := pluginSeedWriteTop(installPath, append(b, '\n'), 0o644); werr != nil {
			fmt.Fprintf(os.Stderr, "ssg: terminal plugin seed: write .installed.json: %v\n", werr)
		}
	}
}

func seedTerminalPluginEmbeddedRead(destName string) ([]byte, bool) {
	for _, pair := range terminalPluginBundleFiles {
		if pair[1] != destName {
			continue
		}
		data, err := terminalPluginEmbedFS.ReadFile(pair[0])
		if err != nil {
			return nil, false
		}
		return data, true
	}
	return nil, false
}

func seedTerminalPluginDiskReader(distDir string) func(string) ([]byte, bool) {
	return func(destName string) ([]byte, bool) {
		data, err := os.ReadFile(filepath.Join(distDir, destName))
		if err != nil {
			return nil, false
		}
		return data, true
	}
}

func seedTerminalPluginBundleIdentical(onDiskRead func(string) ([]byte, bool)) bool {
	for _, pair := range terminalPluginBundleFiles {
		embedData, ok := seedTerminalPluginEmbeddedRead(pair[1])
		if !ok {
			continue
		}
		onDisk, ok := onDiskRead(pair[1])
		if !ok || !bytes.Equal(onDisk, embedData) {
			return false
		}
	}
	return true
}

func seedTerminalPluginDecide(distDir string, onDiskIndex []byte, onDiskIndexErr error, allIdentical bool, embeddedStamp int64, onDiskRead func(string) ([]byte, bool)) (terminalPluginSeedDecision, string, int64) {
	switch {
	case onDiskIndexErr != nil:
		return terminalPluginDecisionSeeded, "no-dist-on-disk", 0
	case allIdentical:
		return terminalPluginDecisionNoop, "identical-content", 0
	case terminalPluginIsPlaceholder(onDiskIndex):
		return terminalPluginDecisionReplacedPlaceholder, "on-disk-is-placeholder-sentinel", 0
	}
	meta := terminalPluginReadBundleMeta(distDir)
	onDiskHash, _ := terminalPluginBundleHash(onDiskRead)
	return seedTerminalPluginDecideStamp(meta, onDiskHash, embeddedStamp)
}

func seedTerminalPluginDecideStamp(meta *terminalPluginBundleMeta, onDiskHash string, embeddedStamp int64) (terminalPluginSeedDecision, string, int64) {
	switch {
	case meta == nil || meta.ContentHash != onDiskHash:
		return terminalPluginDecisionReplacedNewer, "no-verifiable-meta-fail-safe", 0
	case meta.BuildStamp == 0 || embeddedStamp == 0:
		return terminalPluginDecisionReplacedNewer, "indeterminate-build-stamp-fail-safe", meta.BuildStamp
	case embeddedStamp > meta.BuildStamp:
		return terminalPluginDecisionReplacedNewer, "embedded-bundle-newer", meta.BuildStamp
	case embeddedStamp < meta.BuildStamp:
		return terminalPluginDecisionSkippedNewerOnDisk, "on-disk-bundle-newer", meta.BuildStamp
	}
	return terminalPluginDecisionReplacedNewer, "equal-build-stamp-content-differs-fail-safe", meta.BuildStamp
}

func seedTerminalPluginWriteBundle(distDir string) int {
	bundleWrote := 0
	for _, pair := range terminalPluginBundleFiles {
		embedPath, destName := pair[0], pair[1]
		data, err := terminalPluginEmbedFS.ReadFile(embedPath)
		if err != nil {
			continue
		}
		if werr := pluginSeedWriteDist(filepath.Join(distDir, destName), data, 0o644); werr != nil {
			fmt.Fprintf(os.Stderr, "ssg: terminal plugin seed: write dist/%s: %v\n", destName, werr)
			continue
		}
		bundleWrote++
	}
	return bundleWrote
}

func seedCorePlugins(root string) {
	seedTerminalPlugin(root)
}

func (r *Router) handleTerminalPluginShell(w http.ResponseWriter, req *http.Request) {
	r.phostServeShell(w, req, terminalPluginID)
}

func (r *Router) handleTerminalPluginAssetOrShell(w http.ResponseWriter, req *http.Request) {
	rel := req.PathValue("path")
	if rel == "" || rel == "/" {
		r.phostServeShell(w, req, terminalPluginID)
		return
	}
	r.phostServeAsset(w, req, terminalPluginID, rel)
}

func (r *Router) registerTerminalPlugin() {
	r.mux.HandleFunc("GET /plugins/terminal", r.handleTerminalPluginShell)
	r.mux.HandleFunc("GET /plugins/terminal/{path...}", r.handleTerminalPluginAssetOrShell)
}
