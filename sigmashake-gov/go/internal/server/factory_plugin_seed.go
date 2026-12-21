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

const factoryPluginID = "factory"

const factoryPluginVersion = "0.1.0"

var factoryPluginManifest = map[string]any{
	"id":          factoryPluginID,
	"version":     factoryPluginVersion,
	"name":        "Software Factory",
	"description": "The shared Factory board only: This window, Pipeline and Checks. Each check shows OK / DEGRADED / UNAVAILABLE from a real probe.",
	"entry":       "index.html",
	"nav": []map[string]any{
		{
			"label":   "Software Factory",
			"path":    "/plugins/factory/",
			"section": "tools",
			"order":   25,
		},
	},
}

func factoryPluginInstallRecord() map[string]any {
	return map[string]any{
		"id":                  factoryPluginID,
		"version":             factoryPluginVersion,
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

var factoryPluginManifestGateFields = []string{"version", "name", "entry"}

func factoryPluginConvergeManifest(manifestPath string) bool {
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return false
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		fmt.Fprintf(os.Stderr, "ssg: factory plugin seed: plugin.json is not valid JSON, leaving it as-is: %v\n", err)
		return false
	}
	changed := false
	for _, key := range factoryPluginManifestGateFields {
		want := factoryPluginManifest[key]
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
		fmt.Fprintf(os.Stderr, "ssg: factory plugin seed: marshal converged plugin.json: %v\n", err)
		return false
	}
	if werr := pluginSeedWriteTop(manifestPath, append(b, '\n'), 0o644); werr != nil {
		fmt.Fprintf(os.Stderr, "ssg: factory plugin seed: write converged plugin.json: %v\n", werr)
		return false
	}
	return true
}

var factoryPluginBundleFiles = [][2]string{
	{"factory_plugin_dist/index.html", "index.html"},
	{"factory_plugin_dist/app.js", "app.js"},
	{"factory_plugin_dist/app.css", "app.css"},
}

func factoryPluginEmbeddedIndex() []byte {
	b, err := factoryPluginEmbedFS.ReadFile("factory_plugin_dist/index.html")
	if err != nil {
		return nil
	}
	return b
}

func factoryPluginIsPlaceholder(indexHTML []byte) bool {
	sentinel := []byte(factoryPluginBundleSentinel)
	return len(indexHTML) < 200 || bytes.Contains(indexHTML[:min(len(indexHTML), len(sentinel)+4)], sentinel)
}

const factoryPluginBundleMetaFile = ".bundle-meta.json"

type factoryPluginBundleMeta struct {
	ContentHash string `json:"content_hash"`
	BuildStamp  int64  `json:"build_stamp"`
	UpdatedAt   string `json:"updated_at"`
}

type factoryPluginSeedDecision int

const (
	factoryPluginDecisionNoop factoryPluginSeedDecision = iota
	factoryPluginDecisionSeeded
	factoryPluginDecisionReplacedPlaceholder
	factoryPluginDecisionReplacedNewer
	factoryPluginDecisionSkippedNewerOnDisk
)

func (d factoryPluginSeedDecision) label() string {
	switch d {
	case factoryPluginDecisionNoop:
		return "no-op-identical"
	case factoryPluginDecisionSeeded:
		return "seeded"
	case factoryPluginDecisionReplacedPlaceholder:
		return "replaced-placeholder"
	case factoryPluginDecisionReplacedNewer:
		return "replaced-newer"
	case factoryPluginDecisionSkippedNewerOnDisk:
		return "skipped-newer-on-disk"
	default:
		return "unknown"
	}
}

var factoryPluginProcessStart = time.Now()

var factoryPluginBuildStampFn = factoryPluginDefaultBuildStamp

var factoryPluginReadBuildInfo = debug.ReadBuildInfo

func factoryPluginDefaultBuildStamp() int64 {
	info, ok := factoryPluginReadBuildInfo()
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
		return factoryPluginProcessStart.Unix()
	}
	t, err := time.Parse(time.RFC3339, vcsTime)
	if err != nil {
		return 0
	}
	return t.Unix()
}

func factoryPluginBundleHash(get func(destName string) ([]byte, bool)) (string, bool) {
	h := sha256.New()
	any := false
	for _, pair := range factoryPluginBundleFiles {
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

func factoryPluginReadBundleMeta(distDir string) *factoryPluginBundleMeta {
	raw, err := os.ReadFile(filepath.Join(distDir, factoryPluginBundleMetaFile))
	if err != nil {
		return nil
	}
	var m factoryPluginBundleMeta
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil
	}
	return &m
}

func factoryPluginWriteBundleMeta(distDir, contentHash string, buildStamp int64) {
	m := factoryPluginBundleMeta{
		ContentHash: contentHash,
		BuildStamp:  buildStamp,
		UpdatedAt:   time.Now().UTC().Format(time.RFC3339),
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "ssg: factory plugin seed: marshal bundle meta: %v\n", err)
		return
	}
	if werr := pluginSeedWriteDist(filepath.Join(distDir, factoryPluginBundleMetaFile), append(b, '\n'), 0o644); werr != nil {
		fmt.Fprintf(os.Stderr, "ssg: factory plugin seed: write bundle meta: %v\n", werr)
	}
}

func seedFactoryPlugin(root string) {
	fmt.Fprintf(os.Stderr, "ssg: factory plugin seed: root=%s\n", root)

	dir := filepath.Join(root, factoryPluginID)
	distDir := filepath.Join(dir, "dist")

	if !pluginSeedPrepareDirs("factory", dir) {
		return
	}

	seedFactoryPluginManifest(dir)
	seedFactoryPluginInstallRecord(dir)

	embeddedIndex := factoryPluginEmbeddedIndex()
	if embeddedIndex == nil {
		fmt.Fprintf(os.Stderr, "ssg: factory plugin seed: embedded index.html unreadable — skipping bundle seed\n")
		return
	}

	onDiskRead := seedFactoryPluginDiskReader(distDir)

	embeddedHash, _ := factoryPluginBundleHash(seedFactoryPluginEmbeddedRead)
	embeddedStamp := factoryPluginBuildStampFn()

	onDiskIndex, onDiskIndexErr := os.ReadFile(filepath.Join(distDir, "index.html"))

	allIdentical := onDiskIndexErr == nil && seedFactoryPluginBundleIdentical(onDiskRead)

	decision, reason, diskStamp := seedFactoryPluginDecide(distDir, onDiskIndex, onDiskIndexErr, allIdentical, embeddedStamp, onDiskRead)

	if decision == factoryPluginDecisionNoop {
		fmt.Fprintf(os.Stderr, "ssg: factory plugin seed: no-op-identical (root=%s, reason=%s)\n", root, reason)
		return
	}
	if decision == factoryPluginDecisionSkippedNewerOnDisk {
		fmt.Fprintf(os.Stderr, "ssg: factory plugin seed: skipped-newer-on-disk (root=%s, reason=%s, embedded_stamp=%d, disk_stamp=%d)\n",
			root, reason, embeddedStamp, diskStamp)
		return
	}

	bundleWrote := seedFactoryPluginWriteBundle(distDir)
	factoryPluginWriteBundleMeta(distDir, embeddedHash, embeddedStamp)
	fmt.Fprintf(os.Stderr, "ssg: factory plugin seed: ok (root=%s, bundle=wrote %d/%d files, decision=%s, reason=%s)\n",
		root, bundleWrote, len(factoryPluginBundleFiles), decision.label(), reason)
}

func seedFactoryPluginManifest(dir string) {
	manifestPath := filepath.Join(dir, "plugin.json")
	if _, err := os.Stat(manifestPath); os.IsNotExist(err) {
		b, _ := json.MarshalIndent(factoryPluginManifest, "", "  ")
		if werr := pluginSeedWriteTop(manifestPath, append(b, '\n'), 0o644); werr != nil {
			fmt.Fprintf(os.Stderr, "ssg: factory plugin seed: write plugin.json: %v\n", werr)
		}
	} else if factoryPluginConvergeManifest(manifestPath) {
		fmt.Fprintf(os.Stderr, "ssg: factory plugin seed: converged stale plugin.json to version=%s\n", factoryPluginVersion)
	}
}

func seedFactoryPluginInstallRecord(dir string) {
	installPath := filepath.Join(dir, ".installed.json")
	if _, err := os.Stat(installPath); os.IsNotExist(err) {
		b, _ := json.MarshalIndent(factoryPluginInstallRecord(), "", "  ")
		if werr := pluginSeedWriteTop(installPath, append(b, '\n'), 0o644); werr != nil {
			fmt.Fprintf(os.Stderr, "ssg: factory plugin seed: write .installed.json: %v\n", werr)
		}
		return
	}
	if factoryPluginConvergeInstallRecord(installPath) {
		fmt.Fprintf(os.Stderr, "ssg: factory plugin seed: converged local install record to built-in shape\n")
	}
	if pluginSeedConvergeRecordVersion(installPath, factoryPluginVersion, "factory") {
		fmt.Fprintf(os.Stderr, "ssg: factory plugin seed: converged install record to version=%s\n", factoryPluginVersion)
	}
}

func seedFactoryPluginEmbeddedRead(destName string) ([]byte, bool) {
	for _, pair := range factoryPluginBundleFiles {
		if pair[1] != destName {
			continue
		}
		data, err := factoryPluginEmbedFS.ReadFile(pair[0])
		if err != nil {
			return nil, false
		}
		return data, true
	}
	return nil, false
}

func seedFactoryPluginDiskReader(distDir string) func(string) ([]byte, bool) {
	return func(destName string) ([]byte, bool) {
		data, err := os.ReadFile(filepath.Join(distDir, destName))
		if err != nil {
			return nil, false
		}
		return data, true
	}
}

func seedFactoryPluginBundleIdentical(onDiskRead func(string) ([]byte, bool)) bool {
	for _, pair := range factoryPluginBundleFiles {
		embedData, ok := seedFactoryPluginEmbeddedRead(pair[1])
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

func seedFactoryPluginDecide(distDir string, onDiskIndex []byte, onDiskIndexErr error, allIdentical bool, embeddedStamp int64, onDiskRead func(string) ([]byte, bool)) (factoryPluginSeedDecision, string, int64) {
	switch {
	case onDiskIndexErr != nil:
		return factoryPluginDecisionSeeded, "no-dist-on-disk", 0
	case allIdentical:
		return factoryPluginDecisionNoop, "identical-content", 0
	case factoryPluginIsPlaceholder(onDiskIndex):
		return factoryPluginDecisionReplacedPlaceholder, "on-disk-is-placeholder-sentinel", 0
	}
	meta := factoryPluginReadBundleMeta(distDir)
	onDiskHash, _ := factoryPluginBundleHash(onDiskRead)
	return seedFactoryPluginDecideStamp(meta, onDiskHash, embeddedStamp)
}

func seedFactoryPluginDecideStamp(meta *factoryPluginBundleMeta, onDiskHash string, embeddedStamp int64) (factoryPluginSeedDecision, string, int64) {
	switch {
	case meta == nil || meta.ContentHash != onDiskHash:
		return factoryPluginDecisionReplacedNewer, "no-verifiable-meta-fail-safe", 0
	case meta.BuildStamp == 0 || embeddedStamp == 0:
		return factoryPluginDecisionReplacedNewer, "indeterminate-build-stamp-fail-safe", meta.BuildStamp
	case embeddedStamp > meta.BuildStamp:
		return factoryPluginDecisionReplacedNewer, "embedded-bundle-newer", meta.BuildStamp
	case embeddedStamp < meta.BuildStamp:
		return factoryPluginDecisionSkippedNewerOnDisk, "on-disk-bundle-newer", meta.BuildStamp
	}
	return factoryPluginDecisionReplacedNewer, "equal-build-stamp-content-differs-fail-safe", meta.BuildStamp
}

func seedFactoryPluginWriteBundle(distDir string) int {
	bundleWrote := 0
	for _, pair := range factoryPluginBundleFiles {
		embedPath, destName := pair[0], pair[1]
		data, err := factoryPluginEmbedFS.ReadFile(embedPath)
		if err != nil {
			continue
		}
		if werr := pluginSeedWriteDist(filepath.Join(distDir, destName), data, 0o644); werr != nil {
			fmt.Fprintf(os.Stderr, "ssg: factory plugin seed: write dist/%s: %v\n", destName, werr)
			continue
		}
		bundleWrote++
	}
	return bundleWrote
}
