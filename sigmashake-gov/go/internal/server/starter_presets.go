package server

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/allowrule"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/rulechain"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
)

func hubResolveInstallDir(rulesDir, targetPath string) string {
	if strings.TrimSpace(targetPath) == "" {
		return rulesDir
	}
	abs, err := filepath.Abs(targetPath)
	if err != nil {
		abs = filepath.Clean(targetPath)
	}
	suffix := filepath.Join(".sigmashake", "rules")
	if strings.HasSuffix(abs, suffix) {
		return abs
	}
	return filepath.Join(abs, ".sigmashake", "rules")
}

//go:embed starter_presets.generated.json
var starterPresetsRaw []byte

type starterPreset struct {
	Filename string `json:"filename"`
	Content  string `json:"content"`
}

var (
	starterPresetsOnce sync.Once
	starterPresetsMap  map[string]starterPreset
)

func starterPresetCatalog() map[string]starterPreset {
	starterPresetsOnce.Do(func() {
		m := map[string]starterPreset{}
		if err := json.Unmarshal(starterPresetsRaw, &m); err != nil {
			fmt.Fprintf(os.Stderr, "starter presets: embedded catalog parse error: %v\n", err)
			m = map[string]starterPreset{}
		}
		starterPresetsMap = m
	})
	return starterPresetsMap
}

func getStarterPreset(id string) (starterPreset, bool) {
	p, ok := starterPresetCatalog()[id]
	return p, ok
}

func StarterPresetContent(id string) (filename, content string, ok bool) {
	p, found := getStarterPreset(id)
	if !found {
		return "", "", false
	}
	return p.Filename, p.Content, true
}

func starterParsedRuleToDB(pr rules.ParsedRule) (db.Rule, error) {
	groupsJSON, err := pr.GroupsJSON()
	if err != nil {
		return db.Rule{}, err
	}
	if err := allowrule.RefuseOwnedRule(groupsJSON); err != nil {
		return db.Rule{}, err
	}
	enabled := 0
	if pr.Enabled {
		enabled = 1
	}
	r := db.Rule{
		ID:       pr.ID,
		Priority: pr.Priority,
		Severity: pr.Severity,
		Decision: pr.Decision,
		Target:   pr.Target,
		Groups:   groupsJSON,
		Message:  pr.Message,
		Enabled:  enabled,
	}
	if pr.Prompt != "" {
		v := pr.Prompt
		r.Prompt = &v
	}
	if pr.Substitute != "" {
		v := pr.Substitute
		r.Substitute = &v
	}
	if pr.Context != "" {
		v := pr.Context
		r.Context = &v
	}
	if pr.Category != "" {
		v := pr.Category
		r.Category = &v
	}
	if len(pr.Tags) > 0 {
		if tagsJSON, terr := rules.MarshalStringArray(pr.Tags); terr == nil {
			r.Tags = &tagsJSON
		}
	}
	return r, nil
}

func (r *Router) installStarterPreset(ctx context.Context, id string, preset starterPreset, installDir string) (filesWritten []string, alreadyInstalled bool, err error) {
	if abs, aerr := filepath.Abs(installDir); aerr == nil {
		installDir = abs
	}
	if starterAlreadyPinned(id, installDir) {
		return nil, true, nil
	}

	if cerr := rulechain.Check(preset.Content, preset.Filename); cerr != nil {
		return nil, false, fmt.Errorf("preset %s holds an invalid rule: %w", preset.Filename, cerr)
	}
	if mkErr := os.MkdirAll(installDir, 0o755); mkErr != nil {
		return nil, false, fmt.Errorf("create rules dir: %w", mkErr)
	}
	full := filepath.Join(installDir, preset.Filename)
	if wErr := os.WriteFile(full, []byte(preset.Content), 0o644); wErr != nil {
		return nil, false, fmt.Errorf("write %s: %w", preset.Filename, wErr)
	}

	r.starterUpsertRules(ctx, preset, full)

	if pinErr := hubRecordInstall(id, "local", "starter-preset", installDir, []string{preset.Filename}); pinErr != nil {
		fmt.Fprintf(os.Stderr, "starter presets: pin write non-fatal: %v\n", pinErr)
	}

	r.hub.Broadcast("rules-changed", nil)
	return []string{preset.Filename}, false, nil
}

func starterAlreadyPinned(id, installDir string) bool {
	for _, fi := range hubFlattenInstalls() {
		if fi.ID == id && fi.Path == installDir {
			return true
		}
	}
	return false
}

func (r *Router) starterUpsertRules(ctx context.Context, preset starterPreset, full string) {
	if r.db == nil {
		return
	}
	parsed, perr := rules.ParseRulesText(preset.Content, full)
	if perr != nil {
		fmt.Fprintf(os.Stderr, "starter presets: parse %s non-fatal: %v\n", preset.Filename, perr)
		return
	}
	for _, pr := range parsed {
		if pr.Ambient {
			continue
		}
		r.starterUpsertRule(ctx, pr)
	}
}

func (r *Router) starterUpsertRule(ctx context.Context, pr rules.ParsedRule) {
	rule, cErr := starterParsedRuleToDB(pr)
	if cErr != nil {
		fmt.Fprintf(os.Stderr, "starter presets: convert %q non-fatal: %v\n", pr.ID, cErr)
		return
	}
	if uErr := r.db.UpsertRule(ctx, rule); uErr != nil {
		fmt.Fprintf(os.Stderr, "starter presets: upsert %q non-fatal: %v\n", pr.ID, uErr)
	}
}

func (r *Router) uninstallStarterPreset(ctx context.Context, id string, preset starterPreset) (filesRemoved []string, err error) {
	dirs := map[string]bool{}
	for _, fi := range hubFlattenInstalls() {
		if fi.ID == id && fi.Path != "" {
			dirs[fi.Path] = true
		}
	}
	if len(dirs) == 0 {
		dirs[r.rulesDir()] = true
	}

	for dir := range dirs {
		full := filepath.Join(dir, preset.Filename)
		r.starterPruneRules(ctx, full)
		if rmErr := os.Remove(full); rmErr == nil {
			filesRemoved = append(filesRemoved, preset.Filename)
		} else if !os.IsNotExist(rmErr) {
			return filesRemoved, fmt.Errorf("remove %s: %w", preset.Filename, rmErr)
		}
		hubRemoveInstall(id, dir)
	}

	r.hub.Broadcast("rules-changed", nil)
	return filesRemoved, nil
}

func (r *Router) starterPruneRules(ctx context.Context, full string) {
	if r.db == nil {
		return
	}
	data, rErr := os.ReadFile(full)
	if rErr != nil {
		return
	}
	parsed, pErr := rules.ParseRulesText(string(data), full)
	if pErr != nil {
		return
	}
	sqlDB, ok := r.sqlDB()
	if !ok {
		return
	}
	for _, pr := range parsed {
		_, _ = sqlDB.ExecContext(ctx, `DELETE FROM rules WHERE id = ?`, pr.ID)
	}
}

var hubPinsMu sync.Mutex

func hubWritePins(pins map[string]hubPin) error {
	raw, err := json.MarshalIndent(pins, "", "  ")
	if err != nil {
		return err
	}
	path := hubPinsPath()
	if mkErr := os.MkdirAll(filepath.Dir(path), 0o755); mkErr != nil {
		return mkErr
	}
	tmp := path + ".tmp"
	if wErr := os.WriteFile(tmp, append(raw, '\n'), 0o644); wErr != nil {
		return wErr
	}
	return os.Rename(tmp, path)
}

func hubRecordInstall(id, version, hash, path string, files []string) error {
	hubPinsMu.Lock()
	defer hubPinsMu.Unlock()
	pins := hubLoadPins()
	key := id
	if version != "" {
		key = id + "@" + version
	}
	var existingKey string
	for k := range pins {
		if pid, _ := hubSplitPinKey(k); pid == id {
			existingKey = k
			break
		}
	}
	pin := hubPin{Installs: []hubInstallEntry{}}
	if existingKey != "" {
		pin = pins[existingKey]
		if existingKey != key {
			delete(pins, existingKey)
		}
	}
	pin.Hash = hash
	now := time.Now().UnixMilli()
	replaced := false
	for i, e := range pin.Installs {
		if e.Path == path {
			pin.Installs[i] = hubInstallEntry{Path: path, Files: files, InstalledAt: now}
			replaced = true
			break
		}
	}
	if !replaced {
		pin.Installs = append(pin.Installs, hubInstallEntry{Path: path, Files: files, InstalledAt: now})
	}
	pins[key] = pin
	return hubWritePins(pins)
}

func hubRemoveInstall(id, path string) {
	hubPinsMu.Lock()
	defer hubPinsMu.Unlock()
	pins := hubLoadPins()
	changed := false
	for key, pin := range pins {
		pinID, _ := hubSplitPinKey(key)
		if pinID != id {
			continue
		}
		kept := pin.Installs[:0]
		for _, e := range pin.Installs {
			if e.Path == path {
				changed = true
				continue
			}
			kept = append(kept, e)
		}
		pin.Installs = kept
		if len(pin.Installs) == 0 {
			delete(pins, key)
		} else {
			pins[key] = pin
		}
	}
	if changed {
		_ = hubWritePins(pins)
	}
}
