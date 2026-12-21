package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"
)

const rulesDirCacheMaxDirs = 8

type rulesDirEntry struct {
	fp        string
	installed *rulesInstalledCounts
	onDisk    *[]rulesOnDiskRule
	fileMap   map[string]string
}

var rulesDirCache = struct {
	mu sync.Mutex
	m  map[string]*rulesDirEntry
}{m: map[string]*rulesDirEntry{}}

var rulesDirRacyWindow = time.Second

func rulesDirFingerprint(dir string) (fp string, racy bool) {
	h := sha256.New()
	now := time.Now()
	buf := make([]byte, 0, 256)
	for _, rel := range rulesScanFiles(dir) {
		buf = append(buf[:0], rel...)
		fi, err := os.Stat(filepath.Join(dir, rel))
		if err != nil {
			buf = append(buf, "|unreadable\n"...)
			h.Write(buf)
			continue
		}
		if age := now.Sub(fi.ModTime()); age < rulesDirRacyWindow {
			racy = true
		}
		buf = append(buf, '|')
		buf = strconv.AppendInt(buf, fi.Size(), 10)
		buf = append(buf, '|')
		buf = strconv.AppendUint(buf, uint64(fi.Mode()), 8)
		buf = append(buf, '|')
		buf = strconv.AppendInt(buf, fi.ModTime().UnixNano(), 10)
		buf = append(buf, '\n')
		h.Write(buf)
	}
	return hex.EncodeToString(h.Sum(nil)[:12]), racy
}

func rulesDirEntryLocked(dir, fp string) *rulesDirEntry {
	key := rulesResolveRoot(dir)
	e := rulesDirCache.m[key]
	if e != nil && e.fp == fp {
		return e
	}
	if e == nil && len(rulesDirCache.m) >= rulesDirCacheMaxDirs {
		rulesDirCache.m = map[string]*rulesDirEntry{}
	}
	e = &rulesDirEntry{fp: fp}
	rulesDirCache.m[key] = e
	return e
}

func rulesDirCacheReset() {
	rulesDirCache.mu.Lock()
	rulesDirCache.m = map[string]*rulesDirEntry{}
	rulesDirCache.mu.Unlock()
}

func rulesInstalledCountsFromDir(dir string) rulesInstalledCounts {
	fp, racy := rulesDirFingerprint(dir)
	if racy {
		return rulesInstalledCountsUncached(dir)
	}
	rulesDirCache.mu.Lock()
	defer rulesDirCache.mu.Unlock()
	e := rulesDirEntryLocked(dir, fp)
	if e.installed == nil {
		c := rulesInstalledCountsUncached(dir)
		e.installed = &c
	}
	return *e.installed
}

func rulesListAllOnDisk(dir string) []rulesOnDiskRule {
	fp, racy := rulesDirFingerprint(dir)
	if racy {
		return rulesListAllOnDiskUncached(dir)
	}
	rulesDirCache.mu.Lock()
	defer rulesDirCache.mu.Unlock()
	e := rulesDirEntryLocked(dir, fp)
	if e.onDisk == nil {
		all := rulesListAllOnDiskUncached(dir)
		e.onDisk = &all
	}
	out := make([]rulesOnDiskRule, len(*e.onDisk))
	copy(out, *e.onDisk)
	return out
}

func rulesFileMap(dir string) map[string]string {
	fp, racy := rulesDirFingerprint(dir)
	if racy {
		return rulesFileMapUncached(dir)
	}
	rulesDirCache.mu.Lock()
	defer rulesDirCache.mu.Unlock()
	e := rulesDirEntryLocked(dir, fp)
	if e.fileMap == nil {
		e.fileMap = rulesFileMapUncached(dir)
	}
	return maps.Clone(e.fileMap)
}

func rulesFileMapAndOnDisk(dir string) (map[string]string, []rulesOnDiskRule) {
	fp, racy := rulesDirFingerprint(dir)
	if racy {
		return rulesFileMapUncached(dir), rulesListAllOnDiskUncached(dir)
	}
	rulesDirCache.mu.Lock()
	defer rulesDirCache.mu.Unlock()
	e := rulesDirEntryLocked(dir, fp)
	if e.fileMap == nil {
		e.fileMap = rulesFileMapUncached(dir)
	}
	if e.onDisk == nil {
		all := rulesListAllOnDiskUncached(dir)
		e.onDisk = &all
	}
	out := make([]rulesOnDiskRule, len(*e.onDisk))
	copy(out, *e.onDisk)
	return maps.Clone(e.fileMap), out
}

func (r *Router) startRulesWarmOutsideTests() {
	if testing.Testing() {
		return
	}
	r.tokenomicsGo(func(ctx context.Context) {
		dir := r.rulesDir()
		if ctx.Err() != nil {
			return
		}
		rulesInstalledCountsFromDir(dir)
		if ctx.Err() != nil {
			return
		}
		rulesFileMapAndOnDisk(dir)
	})
}
