package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"
)

const workspacePluginID = "workspace"

const workspacePluginVersion = "0.1.19"

var workspacePluginManifest = map[string]any{
	"id":          workspacePluginID,
	"version":     workspacePluginVersion,
	"name":        "Workspace",
	"description": "Monorepo manager for SigmaShake — projects, health, run scripts, edit, distribution, platform parity.",
	"entry":       "index.html",
	"nav": []map[string]any{
		{
			"label":   "Workspace",
			"path":    "/plugins/workspace/",
			"section": "tools",
			"order":   20,
		},
	},
}

func workspacePluginInstallRecord() map[string]any {
	return map[string]any{
		"id":                  workspacePluginID,
		"version":             workspacePluginVersion,
		"installed_at":        time.Now().UTC().Format(time.RFC3339),
		"source_pack_id":      nil,
		"source_repo":         nil,
		"content_hash":        "",
		"signing_fingerprint": "",
		"enabled":             true,
		"category":            "tools",
		"author_github":       nil,
		"homepage_url":        nil,
		"repo_url":            nil,
	}
}

var workspacePluginManifestGateFields = []string{"version", "name", "entry"}

func workspacePluginConvergeManifest(manifestPath string) bool {
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return false
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		fmt.Fprintf(os.Stderr, "ssg: workspace plugin seed: plugin.json is not valid JSON, leaving it as-is: %v\n", err)
		return false
	}
	changed := false
	for _, key := range workspacePluginManifestGateFields {
		want := workspacePluginManifest[key]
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
		fmt.Fprintf(os.Stderr, "ssg: workspace plugin seed: marshal converged plugin.json: %v\n", err)
		return false
	}
	if werr := pluginSeedWriteTop(manifestPath, append(b, '\n'), 0o644); werr != nil {
		fmt.Fprintf(os.Stderr, "ssg: workspace plugin seed: write converged plugin.json: %v\n", werr)
		return false
	}
	return true
}

func workspacePluginConvergeInstallRecord(installPath string) bool {
	raw, err := os.ReadFile(installPath)
	if err != nil {
		return false
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		fmt.Fprintf(os.Stderr, "ssg: workspace plugin seed: .installed.json is not valid JSON, leaving it as-is: %v\n", err)
		return false
	}
	source, _ := doc["source"].(string)
	if source != pluginsSourceLocal {
		return false
	}
	doc["source"] = ""
	doc["source_pack_id"] = nil
	doc["content_hash"] = ""
	doc["signing_fingerprint"] = ""
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "ssg: workspace plugin seed: marshal converged .installed.json: %v\n", err)
		return false
	}
	if werr := pluginSeedWriteTop(installPath, append(b, '\n'), 0o644); werr != nil {
		fmt.Fprintf(os.Stderr, "ssg: workspace plugin seed: write converged .installed.json: %v\n", werr)
		return false
	}
	return true
}

var workspacePluginBundleFiles = [][2]string{
	{"workspace_plugin_dist/index.html", "index.html"},
	{"workspace_plugin_dist/app.js", "app.js"},
	{"workspace_plugin_dist/app.css", "app.css"},
}

func workspacePluginEmbeddedIndex() []byte {
	b, err := workspacePluginEmbedFS.ReadFile("workspace_plugin_dist/index.html")
	if err != nil {
		return nil
	}
	return b
}

func workspacePluginIsPlaceholder(indexHTML []byte) bool {
	sentinel := []byte(workspacePluginBundleSentinel)
	return len(indexHTML) < 200 || bytes.Contains(indexHTML[:min(len(indexHTML), len(sentinel)+4)], sentinel)
}

const workspacePluginBundleMetaFile = ".bundle-meta.json"

type workspacePluginBundleMeta struct {
	ContentHash string `json:"content_hash"`
	BuildStamp  int64  `json:"build_stamp"`
	UpdatedAt   string `json:"updated_at"`
}

type workspacePluginSeedDecision int

const (
	workspacePluginDecisionNoop workspacePluginSeedDecision = iota
	workspacePluginDecisionSeeded
	workspacePluginDecisionReplacedPlaceholder
	workspacePluginDecisionReplacedNewer
	workspacePluginDecisionSkippedNewerOnDisk
	workspacePluginDecisionReplacedLocal
)

func (d workspacePluginSeedDecision) label() string {
	switch d {
	case workspacePluginDecisionNoop:
		return "no-op-identical"
	case workspacePluginDecisionSeeded:
		return "seeded"
	case workspacePluginDecisionReplacedPlaceholder:
		return "replaced-placeholder"
	case workspacePluginDecisionReplacedNewer:
		return "replaced-newer"
	case workspacePluginDecisionSkippedNewerOnDisk:
		return "skipped-newer-on-disk"
	case workspacePluginDecisionReplacedLocal:
		return "replaced-local-install"
	default:
		return "unknown"
	}
}

var workspacePluginProcessStart = time.Now()

var workspacePluginBuildStampFn = workspacePluginDefaultBuildStamp

var workspacePluginReadBuildInfo = debug.ReadBuildInfo

func workspacePluginDefaultBuildStamp() int64 {
	info, ok := workspacePluginReadBuildInfo()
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
		return workspacePluginProcessStart.Unix()
	}
	t, err := time.Parse(time.RFC3339, vcsTime)
	if err != nil {
		return 0
	}
	return t.Unix()
}

func workspacePluginBundleHash(get func(destName string) ([]byte, bool)) (string, bool) {
	h := sha256.New()
	any := false
	for _, pair := range workspacePluginBundleFiles {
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

func workspacePluginReadBundleMeta(distDir string) *workspacePluginBundleMeta {
	raw, err := os.ReadFile(filepath.Join(distDir, workspacePluginBundleMetaFile))
	if err != nil {
		return nil
	}
	var m workspacePluginBundleMeta
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil
	}
	return &m
}

func workspacePluginWriteBundleMeta(distDir, contentHash string, buildStamp int64) {
	m := workspacePluginBundleMeta{
		ContentHash: contentHash,
		BuildStamp:  buildStamp,
		UpdatedAt:   time.Now().UTC().Format(time.RFC3339),
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "ssg: workspace plugin seed: marshal bundle meta: %v\n", err)
		return
	}
	if werr := pluginSeedWriteDist(filepath.Join(distDir, workspacePluginBundleMetaFile), append(b, '\n'), 0o644); werr != nil {
		fmt.Fprintf(os.Stderr, "ssg: workspace plugin seed: write bundle meta: %v\n", werr)
	}
}

func seedWorkspacePlugin(root string) {
	fmt.Fprintf(os.Stderr, "ssg: workspace plugin seed: root=%s\n", root)

	dir := filepath.Join(root, workspacePluginID)
	distDir := filepath.Join(dir, "dist")

	if !pluginSeedPrepareDirs("workspace", dir) {
		return
	}

	workspacePluginSeedManifest(dir)
	convergedLocal := workspacePluginSeedInstallRecord(dir)

	embeddedIndex := workspacePluginEmbeddedIndex()
	if embeddedIndex == nil {
		fmt.Fprintf(os.Stderr, "ssg: workspace plugin seed: embedded index.html unreadable — skipping bundle seed\n")
		return
	}

	onDiskRead := workspacePluginOnDiskReader(distDir)

	embeddedHash, _ := workspacePluginBundleHash(workspacePluginEmbeddedRead)
	embeddedStamp := workspacePluginBuildStampFn()

	onDiskIndex, onDiskIndexErr := os.ReadFile(filepath.Join(distDir, "index.html"))

	allIdentical := onDiskIndexErr == nil && workspacePluginBundlesIdentical(onDiskRead)

	decision, reason, diskStamp := workspacePluginSeedDecide(distDir, onDiskIndex, onDiskIndexErr, allIdentical, convergedLocal, embeddedStamp, onDiskRead)

	if decision == workspacePluginDecisionNoop {
		fmt.Fprintf(os.Stderr, "ssg: workspace plugin seed: no-op-identical (root=%s, reason=%s)\n", root, reason)
		return
	}
	if decision == workspacePluginDecisionSkippedNewerOnDisk {
		fmt.Fprintf(os.Stderr, "ssg: workspace plugin seed: skipped-newer-on-disk (root=%s, reason=%s, embedded_stamp=%d, disk_stamp=%d)\n",
			root, reason, embeddedStamp, diskStamp)
		return
	}

	bundleWrote := workspacePluginWriteBundleFiles(distDir)
	workspacePluginWriteBundleMeta(distDir, embeddedHash, embeddedStamp)
	fmt.Fprintf(os.Stderr, "ssg: workspace plugin seed: ok (root=%s, bundle=wrote %d/%d files, decision=%s, reason=%s)\n",
		root, bundleWrote, len(workspacePluginBundleFiles), decision.label(), reason)
}

func workspacePluginSeedManifest(dir string) {
	manifestPath := filepath.Join(dir, "plugin.json")
	if _, err := os.Stat(manifestPath); os.IsNotExist(err) {
		b, _ := json.MarshalIndent(workspacePluginManifest, "", "  ")
		if werr := pluginSeedWriteTop(manifestPath, append(b, '\n'), 0o644); werr != nil {
			fmt.Fprintf(os.Stderr, "ssg: workspace plugin seed: write plugin.json: %v\n", werr)
		}
	} else if workspacePluginConvergeManifest(manifestPath) {
		fmt.Fprintf(os.Stderr, "ssg: workspace plugin seed: converged stale plugin.json to version=%s\n", workspacePluginVersion)
	}
}

func workspacePluginSeedInstallRecord(dir string) bool {
	installPath := filepath.Join(dir, ".installed.json")
	convergedLocal := false
	if _, err := os.Stat(installPath); os.IsNotExist(err) {
		b, _ := json.MarshalIndent(workspacePluginInstallRecord(), "", "  ")
		if werr := pluginSeedWriteTop(installPath, append(b, '\n'), 0o644); werr != nil {
			fmt.Fprintf(os.Stderr, "ssg: workspace plugin seed: write .installed.json: %v\n", werr)
		}
		return convergedLocal
	}
	if workspacePluginConvergeInstallRecord(installPath) {
		convergedLocal = true
		fmt.Fprintf(os.Stderr, "ssg: workspace plugin seed: converged local install record to built-in shape\n")
	}
	if pluginSeedConvergeRecordVersion(installPath, workspacePluginVersion, "workspace") {
		fmt.Fprintf(os.Stderr, "ssg: workspace plugin seed: converged install record to version=%s\n", workspacePluginVersion)
	}
	return convergedLocal
}

func workspacePluginEmbeddedRead(destName string) ([]byte, bool) {
	for _, pair := range workspacePluginBundleFiles {
		if pair[1] != destName {
			continue
		}
		data, err := workspacePluginEmbedFS.ReadFile(pair[0])
		if err != nil {
			return nil, false
		}
		return data, true
	}
	return nil, false
}

func workspacePluginOnDiskReader(distDir string) func(destName string) ([]byte, bool) {
	return func(destName string) ([]byte, bool) {
		data, err := os.ReadFile(filepath.Join(distDir, destName))
		if err != nil {
			return nil, false
		}
		return data, true
	}
}

func workspacePluginBundlesIdentical(onDiskRead func(destName string) ([]byte, bool)) bool {
	for _, pair := range workspacePluginBundleFiles {
		embedData, ok := workspacePluginEmbeddedRead(pair[1])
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

func workspacePluginSeedDecide(
	distDir string,
	onDiskIndex []byte,
	onDiskIndexErr error,
	allIdentical, convergedLocal bool,
	embeddedStamp int64,
	onDiskRead func(destName string) ([]byte, bool),
) (workspacePluginSeedDecision, string, int64) {
	switch {
	case onDiskIndexErr != nil:
		return workspacePluginDecisionSeeded, "no-dist-on-disk", 0
	case allIdentical:
		return workspacePluginDecisionNoop, "identical-content", 0
	case convergedLocal:
		return workspacePluginDecisionReplacedLocal, "local-install-converged", 0
	case workspacePluginIsPlaceholder(onDiskIndex):
		return workspacePluginDecisionReplacedPlaceholder, "on-disk-is-placeholder-sentinel", 0
	}
	return workspacePluginDecideOnDisk(distDir, embeddedStamp, onDiskRead)
}

func workspacePluginDecideOnDisk(
	distDir string,
	embeddedStamp int64,
	onDiskRead func(destName string) ([]byte, bool),
) (workspacePluginSeedDecision, string, int64) {
	meta := workspacePluginReadBundleMeta(distDir)
	onDiskHash, _ := workspacePluginBundleHash(onDiskRead)
	switch {
	case meta == nil || meta.ContentHash != onDiskHash:
		return workspacePluginDecisionReplacedNewer, "no-verifiable-meta-fail-safe", 0
	case meta.BuildStamp == 0 || embeddedStamp == 0:
		return workspacePluginDecisionReplacedNewer, "indeterminate-build-stamp-fail-safe", meta.BuildStamp
	case embeddedStamp > meta.BuildStamp:
		return workspacePluginDecisionReplacedNewer, "embedded-bundle-newer", meta.BuildStamp
	case embeddedStamp < meta.BuildStamp:
		return workspacePluginDecisionSkippedNewerOnDisk, "on-disk-bundle-newer", meta.BuildStamp
	}
	return workspacePluginDecisionReplacedNewer, "equal-build-stamp-content-differs-fail-safe", meta.BuildStamp
}

func workspacePluginWriteBundleFiles(distDir string) int {
	bundleWrote := 0
	for _, pair := range workspacePluginBundleFiles {
		embedPath, destName := pair[0], pair[1]
		data, err := workspacePluginEmbedFS.ReadFile(embedPath)
		if err != nil {
			continue
		}
		if werr := pluginSeedWriteDist(filepath.Join(distDir, destName), data, 0o644); werr != nil {
			fmt.Fprintf(os.Stderr, "ssg: workspace plugin seed: write dist/%s: %v\n", destName, werr)
			continue
		}
		bundleWrote++
	}
	return bundleWrote
}
