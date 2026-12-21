package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/agenthosts"
)

const initAgentHostsVersion = agenthosts.Version

const initAgentHostsMax = 32

type initAgentHost = agenthosts.Host

type initAgentHostsDoc = agenthosts.Doc

func initAgentHostsPath() string { return agenthosts.FilePath() }

func initAgentHostIDs(set initResolvedAdapterSet) []string {
	ids := make([]string, 0, len(set.names))
	for _, name := range set.names {
		if set.mode == "auto" && name == "grok-bot" && !initDetectAdapter(name) {
			continue
		}
		ids = append(ids, name)
	}
	return ids
}

type initAgentHostMarker = agenthosts.Marker

func initAgentHostMarkers(name, cwd string) []initAgentHostMarker {
	return agenthosts.Markers(name, cwd)
}

func initWrapperFileName(goos string) string { return agenthosts.WrapperFileName(goos) }

func initSharedWrapperPath() string { return agenthosts.SharedWrapperPath() }

func initAgentHostWired(name, cwd string) bool { return agenthosts.Wired(name, cwd) }

func initReadAgentHosts() []initAgentHost { return agenthosts.ReadHosts() }

func initMergeAgentHostIDs(current []string, previous []initAgentHost) []string {
	seen := map[string]bool{}
	ids := make([]string, 0, len(current)+len(previous))
	add := func(id string) {
		if id == "" || seen[id] || len(ids) >= initAgentHostsMax {
			return
		}
		seen[id] = true
		ids = append(ids, id)
	}
	for _, id := range current {
		add(id)
	}
	for _, h := range previous {
		add(h.ID)
	}
	return ids
}

func initWriteAgentHosts(cwd string, set initResolvedAdapterSet) error {
	hosts := []initAgentHost{}
	for _, id := range initMergeAgentHostIDs(initAgentHostIDs(set), initReadAgentHosts()) {
		hosts = append(hosts, initAgentHost{ID: id, Wired: initAgentHostWired(id, cwd)})
	}
	raw, err := json.MarshalIndent(initAgentHostsDoc{
		Version:   initAgentHostsVersion,
		WrittenAt: time.Now().UTC().Format(time.RFC3339),
		Hosts:     hosts,
	}, "", "  ")
	if err != nil {
		return err
	}
	path := initAgentHostsPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return atomicWriteMode(path, string(raw)+"\n", 0o644)
}

func initRecordAgentHosts(cwd string, set initResolvedAdapterSet) {
	if err := initWriteAgentHosts(cwd, set); err != nil {
		fmt.Fprintf(os.Stderr, "[ssg] Warning: could not write agent-hosts.json: %v\n", err)
	}
}
