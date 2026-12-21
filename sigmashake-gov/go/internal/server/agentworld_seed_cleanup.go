package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

const removedAgentWorldPluginID = "agent-world"

var (
	removedAgentWorldTopFiles  = []string{"plugin.json", ".installed.json"}
	removedAgentWorldDistFiles = []string{"index.html", "app.js", "app.css"}
)

var agentWorldSeedBeforeRemove func(dir string)

func removeSeededAgentWorldPlugin(root string) {
	dir := filepath.Join(root, removedAgentWorldPluginID)
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		return
	}
	parent, err := os.OpenRoot(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ssg: agent-world plugin cleanup: kept %s: cannot open the plugins root: %v\n", dir, err)
		return
	}
	defer parent.Close()
	dirRoot, reason := agentWorldOpenDirRoot(parent, removedAgentWorldPluginID)
	if reason != "" {
		fmt.Fprintf(os.Stderr, "ssg: agent-world plugin cleanup: kept %s: %s\n", dir, reason)
		return
	}
	defer dirRoot.Close()
	if reason := agentWorldSeedKeepReason(dirRoot); reason != "" {
		fmt.Fprintf(os.Stderr, "ssg: agent-world plugin cleanup: kept %s: %s\n", dir, reason)
		return
	}
	if agentWorldSeedBeforeRemove != nil {
		agentWorldSeedBeforeRemove(dir)
	}
	if err := agentWorldSeedRemove(parent, dirRoot); err != nil {
		fmt.Fprintf(os.Stderr, "ssg: agent-world plugin cleanup: partial removal of %s: %v\n", dir, err)
		return
	}
	fmt.Fprintf(os.Stderr, "ssg: agent-world plugin cleanup: removed the seeded copy at %s\n", dir)
}

func agentWorldOpenDirRoot(parent *os.Root, name string) (*os.Root, string) {
	info, err := parent.Lstat(name)
	if err != nil {
		return nil, fmt.Sprintf("cannot stat %s: %v", name, err)
	}
	if !info.IsDir() {
		return nil, fmt.Sprintf("%s is not a real directory (symlink or file)", name)
	}
	sub, err := parent.OpenRoot(name)
	if err != nil {
		return nil, fmt.Sprintf("cannot open %s: %v", name, err)
	}
	opened, err := sub.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		sub.Close()
		return nil, fmt.Sprintf("%s changed while it was opened", name)
	}
	return sub, ""
}

func agentWorldSeedKeepReason(dir *os.Root) string {
	if reason := agentWorldSeedRecordKeepReason(dir, ".installed.json"); reason != "" {
		return reason
	}
	return agentWorldSeedLayoutKeepReason(dir)
}

func agentWorldSeedRecordKeepReason(dir *os.Root, name string) string {
	info, err := dir.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return ".installed.json is missing or not a regular file"
	}
	raw, err := dir.ReadFile(name)
	if err != nil {
		return fmt.Sprintf(".installed.json is unreadable: %v", err)
	}
	var rec map[string]any
	if json.Unmarshal(raw, &rec) != nil || rec == nil {
		return ".installed.json is not a valid JSON object"
	}
	if id, _ := rec["id"].(string); id != removedAgentWorldPluginID {
		return ".installed.json id is not agent-world"
	}
	if pack, ok := rec["source_pack_id"]; !ok || pack != nil {
		return "marketplace install (source_pack_id is not null)"
	}
	if source, ok := rec["source"]; ok && source != "" {
		return fmt.Sprintf("install source is %v, not a seed", source)
	}
	return ""
}

func agentWorldReadNames(dir *os.Root) ([]string, error) {
	f, err := dir.Open(".")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	entries, err := f.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names, nil
}

func agentWorldSeedLayoutKeepReason(dir *os.Root) string {
	names, err := agentWorldReadNames(dir)
	if err != nil {
		return fmt.Sprintf("cannot list the directory: %v", err)
	}
	for _, name := range names {
		info, err := dir.Lstat(name)
		if err != nil {
			return fmt.Sprintf("cannot stat %s: %v", name, err)
		}
		switch {
		case name == "dist":
			if reason := agentWorldSeedDistKeepReason(dir, info); reason != "" {
				return reason
			}
		case info.Mode().IsRegular() && agentWorldSeedHas(removedAgentWorldTopFiles, name):
		default:
			return fmt.Sprintf("extra entry %s is not part of the seed", name)
		}
	}
	return ""
}

func agentWorldSeedDistKeepReason(dir *os.Root, info fs.FileInfo) string {
	if !info.IsDir() {
		return "dist is not a real directory"
	}
	distRoot, reason := agentWorldOpenDirRoot(dir, "dist")
	if reason != "" {
		return reason
	}
	defer distRoot.Close()
	names, err := agentWorldReadNames(distRoot)
	if err != nil {
		return fmt.Sprintf("cannot list dist: %v", err)
	}
	for _, name := range names {
		fi, err := distRoot.Lstat(name)
		if err != nil || !fi.Mode().IsRegular() || !agentWorldSeedHas(removedAgentWorldDistFiles, name) {
			return fmt.Sprintf("extra entry dist/%s is not part of the seed", name)
		}
	}
	return ""
}

func agentWorldSeedHas(names []string, name string) bool {
	for _, n := range names {
		if n == name {
			return true
		}
	}
	return false
}

func agentWorldRemoveRegular(dir *os.Root, name string) error {
	info, err := dir.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file at removal time", name)
	}
	if err := dir.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func agentWorldSeedRemove(parent, dir *os.Root) error {
	if _, err := dir.Lstat("dist"); err == nil {
		distRoot, reason := agentWorldOpenDirRoot(dir, "dist")
		if reason != "" {
			return errors.New(reason)
		}
		defer distRoot.Close()
		for _, name := range removedAgentWorldDistFiles {
			if err := agentWorldRemoveRegular(distRoot, name); err != nil {
				return err
			}
		}
		if err := dir.Remove("dist"); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, name := range removedAgentWorldTopFiles {
		if err := agentWorldRemoveRegular(dir, name); err != nil {
			return err
		}
	}
	info, err := parent.Lstat(removedAgentWorldPluginID)
	if err != nil {
		return err
	}
	opened, err := dir.Stat(".")
	if err != nil || !info.IsDir() || !os.SameFile(info, opened) {
		return fmt.Errorf("%s changed before its removal", removedAgentWorldPluginID)
	}
	return parent.Remove(removedAgentWorldPluginID)
}
