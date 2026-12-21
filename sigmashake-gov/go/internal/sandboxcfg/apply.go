package sandboxcfg

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

var statePath = func() string { return config.Path("sandbox.json") }

type persistedState struct {
	Enabled   bool           `json:"enabled"`
	UpdatedAt string         `json:"updated_at"`
	Previous  map[string]any `json:"previous"`
}

func loadState() persistedState {
	st := persistedState{Previous: map[string]any{}}
	raw, err := os.ReadFile(statePath())
	if err != nil {
		return st
	}
	if json.Unmarshal(raw, &st) != nil {
		return persistedState{Previous: map[string]any{}}
	}
	if st.Previous == nil {
		st.Previous = map[string]any{}
	}
	return st
}

func saveState(st persistedState) error {
	path := statePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(path, raw)
}

func atomicWrite(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func backupIfNeeded(path string) error {
	bak := path + ".ssg-bak"
	if _, err := os.Stat(bak); err == nil {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return os.WriteFile(bak, raw, 0o644)
}

func Apply(enabled bool) (Master, []Result) {
	home := homeDir()
	state := loadState()
	wasEnabled := state.Enabled

	results := make([]Result, 0, len(providerDefs))
	for _, d := range providerDefs {
		results = append(results, applyOneProvider(d, home, &state, enabled, !wasEnabled))
	}

	state.Enabled = enabled
	state.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	_ = saveState(state)

	master, providers := Report()
	_ = providers
	return master, results
}

func ApplyProvider(id string, enabled bool) (Master, Result) {
	def := findProviderDef(id)
	if def == nil {
		master, _ := Report()
		return master, Result{ID: id, Status: "error", Detail: "unknown provider id: " + id}
	}

	home := homeDir()
	state := loadState()
	_, touched := state.Previous[def.id]

	res := applyOneProvider(*def, home, &state, enabled, !touched)

	state.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	_ = saveState(state)

	master, _ := Report()
	return master, res
}

func findProviderDef(id string) *providerDef {
	for i := range providerDefs {
		if providerDefs[i].id == id {
			return &providerDefs[i]
		}
	}
	return nil
}

func applyOneProvider(d providerDef, home string, state *persistedState, enabled bool, snapshot bool) Result {
	if !d.fileBased {
		return unsupportedResult(d)
	}
	installed := home != "" && d.detect(home)
	if !installed {
		return Result{
			ID: d.id, Label: d.label, Status: "skipped-not-installed",
			Detail: d.notInstalledDetail,
		}
	}
	path := d.configPath(home)
	if !dirExists(filepath.Dir(path)) {
		return Result{
			ID: d.id, Label: d.label, Status: "skipped-not-installed", Path: path,
			Detail: "config directory does not exist yet — run the client once, then re-apply",
		}
	}

	var res Result
	var newPrev any
	var havePrev bool
	if enabled {
		res, newPrev, havePrev = applyEnable(d, path, snapshot)
	} else {
		prevVal, touched := state.Previous[d.id]
		res, newPrev, havePrev = applyDisable(d, path, prevVal, touched)
	}
	if havePrev {
		state.Previous[d.id] = newPrev
	}
	return res
}

func unsupportedResult(d providerDef) Result {
	detail := "no local sandbox config for SSG to write"
	if d.id == "cursor" {
		detail = "Cursor sandbox is a GUI-only setting — SSG never writes .cursor/sandbox.json. Toggle it manually in Cursor Settings → Agent → Sandbox."
	} else if d.id == "copilot" {
		detail = "GitHub Copilot has no local sandbox config file — nothing to apply."
	}
	return Result{ID: d.id, Label: d.label, Status: "unsupported", Detail: detail}
}

func applyEnable(d providerDef, path string, snapshot bool) (res Result, prevOut any, havePrev bool) {
	switch d.format {
	case formatJSON:
		return applyEnableJSON(d, path, snapshot)
	case formatTOML:
		return applyEnableTOML(d, path, snapshot)
	}
	return Result{ID: d.id, Label: d.label, Status: "unsupported", Path: path}, nil, false
}

func applyEnableJSON(d providerDef, path string, snapshot bool) (Result, any, bool) {
	doc, raw, readErr := readJSONDoc(path)
	if readErr != nil {
		return Result{ID: d.id, Label: d.label, Status: "error", Path: path, Detail: readErr.Error()}, nil, false
	}
	cur, _ := getNested(doc, d.keyPath)

	if b, ok := cur.(bool); ok && b {
		if snapshot {
			return Result{ID: d.id, Label: d.label, Status: "already", Path: path, Detail: "already enabled"}, cur, true
		}
		return Result{ID: d.id, Label: d.label, Status: "already", Path: path, Detail: "already enabled"}, nil, false
	}

	if len(raw) > 0 {
		if err := backupIfNeeded(path); err != nil {
			return Result{ID: d.id, Label: d.label, Status: "error", Path: path, Detail: "backup failed: " + err.Error()}, nil, false
		}
	}
	setNested(doc, d.keyPath, true)
	if err := writeJSONDoc(path, doc); err != nil {
		return Result{ID: d.id, Label: d.label, Status: "error", Path: path, Detail: err.Error()}, nil, false
	}
	if snapshot {
		return Result{ID: d.id, Label: d.label, Status: "applied", Path: path, Detail: "sandbox enabled"}, cur, true
	}
	return Result{ID: d.id, Label: d.label, Status: "applied", Path: path, Detail: "sandbox enabled"}, nil, false
}

func readTOMLFile(path string) (content string, existed bool, err error) {
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return "", false, err
	}
	existed = err == nil
	if existed {
		content = string(raw)
	}
	return content, existed, nil
}

func snapshotResult(res Result, prev any, snapshot bool) (Result, any, bool) {
	if snapshot {
		return res, prev, true
	}
	return res, nil, false
}

func applyEnableTOML(d providerDef, path string, snapshot bool) (Result, any, bool) {
	content, fileExisted, err := readTOMLFile(path)
	if err != nil {
		return Result{ID: d.id, Label: d.label, Status: "error", Path: path, Detail: err.Error()}, nil, false
	}
	curVal, curPresent := readTOMLTopLevelString(content, d.keyPath[0])

	if curPresent && curVal == d.tomlValue {
		return snapshotResult(Result{ID: d.id, Label: d.label, Status: "already", Path: path, Detail: "already enabled"}, curVal, snapshot)
	}

	if fileExisted {
		if err := backupIfNeeded(path); err != nil {
			return Result{ID: d.id, Label: d.label, Status: "error", Path: path, Detail: "backup failed: " + err.Error()}, nil, false
		}
	}
	newContent := tomlSetTopLevelKey(content, d.keyPath[0], d.tomlValue)
	if err := atomicWrite(path, []byte(newContent)); err != nil {
		return Result{ID: d.id, Label: d.label, Status: "error", Path: path, Detail: err.Error()}, nil, false
	}
	var prev any
	if curPresent {
		prev = curVal
	}
	return snapshotResult(Result{ID: d.id, Label: d.label, Status: "applied", Path: path, Detail: `sandbox_mode = "workspace-write" set`}, prev, snapshot)
}

func applyDisable(d providerDef, path string, prevVal any, touched bool) (res Result, _ any, _ bool) {
	switch d.format {
	case formatJSON:
		return applyDisableJSON(d, path, prevVal, touched), nil, false
	case formatTOML:
		return applyDisableTOML(d, path, prevVal, touched), nil, false
	}
	return Result{ID: d.id, Label: d.label, Status: "unsupported", Path: path}, nil, false
}

func applyDisableJSON(d providerDef, path string, prevVal any, touched bool) Result {
	doc, raw, readErr := readJSONDoc(path)
	if readErr != nil {
		return Result{ID: d.id, Label: d.label, Status: "error", Path: path, Detail: readErr.Error()}
	}
	if res, skip := disableJSONSkip(d, path, doc, prevVal, touched); skip {
		return res
	}

	if len(raw) > 0 {
		if err := backupIfNeeded(path); err != nil {
			return Result{ID: d.id, Label: d.label, Status: "error", Path: path, Detail: "backup failed: " + err.Error()}
		}
	}
	if prevVal != nil {
		setNested(doc, d.keyPath, prevVal)
	} else {
		deleteNested(doc, d.keyPath)
	}
	if err := writeJSONDoc(path, doc); err != nil {
		return Result{ID: d.id, Label: d.label, Status: "error", Path: path, Detail: err.Error()}
	}
	return Result{ID: d.id, Label: d.label, Status: "reverted", Path: path, Detail: "sandbox reverted to its prior value"}
}

func disableJSONSkip(d providerDef, path string, doc map[string]any, prevVal any, touched bool) (Result, bool) {
	cur, curPresent := getNested(doc, d.keyPath)

	target, targetPresent := prevVal, prevVal != nil
	if curPresent == targetPresent && (!curPresent || reflect.DeepEqual(cur, target)) {
		return Result{ID: d.id, Label: d.label, Status: "already", Path: path, Detail: "already reverted"}, true
	}
	if curPresent && !touched {
		return Result{ID: d.id, Label: d.label, Status: "already", Path: path,
			Detail: "SSG never applied sandbox for this provider — the key is already set (possibly by hand) and was left untouched"}, true
	}
	return Result{}, false
}

func disableTOMLSkip(d providerDef, path, curVal string, curPresent bool, prevVal any, touched bool) (Result, bool) {
	prevStr, targetPresent := prevVal.(string)

	if curPresent == targetPresent && (!curPresent || curVal == prevStr) {
		return Result{ID: d.id, Label: d.label, Status: "already", Path: path, Detail: "already reverted"}, true
	}
	if curPresent && !touched {
		return Result{ID: d.id, Label: d.label, Status: "already", Path: path,
			Detail: "SSG never applied sandbox for this provider — sandbox_mode is already set (possibly by hand) and was left untouched"}, true
	}
	return Result{}, false
}

func applyDisableTOML(d providerDef, path string, prevVal any, touched bool) Result {
	content, fileExisted, err := readTOMLFile(path)
	if err != nil {
		return Result{ID: d.id, Label: d.label, Status: "error", Path: path, Detail: err.Error()}
	}
	curVal, curPresent := readTOMLTopLevelString(content, d.keyPath[0])
	if res, skip := disableTOMLSkip(d, path, curVal, curPresent, prevVal, touched); skip {
		return res
	}
	prevStr, targetPresent := prevVal.(string)

	if fileExisted {
		if err := backupIfNeeded(path); err != nil {
			return Result{ID: d.id, Label: d.label, Status: "error", Path: path, Detail: "backup failed: " + err.Error()}
		}
	}
	var newContent string
	if targetPresent {
		newContent = tomlSetTopLevelKey(content, d.keyPath[0], prevStr)
	} else {
		newContent = tomlDeleteTopLevelKey(content, d.keyPath[0])
	}
	if err := atomicWrite(path, []byte(newContent)); err != nil {
		return Result{ID: d.id, Label: d.label, Status: "error", Path: path, Detail: err.Error()}
	}
	return Result{ID: d.id, Label: d.label, Status: "reverted", Path: path, Detail: "sandbox_mode reverted to its prior value"}
}

func readJSONDoc(path string) (map[string]any, []byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]any{}, nil, nil
		}
		return nil, nil, err
	}
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil || doc == nil {
		return nil, raw, errInvalidJSON
	}
	return doc, raw, nil
}

var errInvalidJSON = jsonParseError{}

type jsonParseError struct{}

func (jsonParseError) Error() string { return "config file is present but not valid JSON" }

func writeJSONDoc(path string, doc map[string]any) error {
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return atomicWrite(path, raw)
}

func setNested(doc map[string]any, path []string, value any) {
	cur := doc
	for i, key := range path {
		if i == len(path)-1 {
			cur[key] = value
			return
		}
		next, ok := cur[key].(map[string]any)
		if !ok {
			next = map[string]any{}
			cur[key] = next
		}
		cur = next
	}
}

func deleteNested(doc map[string]any, path []string) {
	cur := doc
	for i, key := range path {
		if i == len(path)-1 {
			delete(cur, key)
			return
		}
		next, ok := cur[key].(map[string]any)
		if !ok {
			return
		}
		cur = next
	}
}

func tomlTopLevelEnd(lines []string) int {
	for i, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(l), "[") {
			return i
		}
	}
	return len(lines)
}

func tomlLineKey(trimmed string) (string, bool) {
	idx := strings.IndexByte(trimmed, '=')
	if idx < 0 {
		return "", false
	}
	key := strings.TrimSpace(trimmed[:idx])
	key = strings.Trim(key, `"'`)
	if key == "" {
		return "", false
	}
	return key, true
}

func readTOMLTopLevelString(content, key string) (string, bool) {
	if content == "" {
		return "", false
	}
	lines := strings.Split(content, "\n")
	end := tomlTopLevelEnd(lines)
	for i := 0; i < end; i++ {
		t := strings.TrimSpace(lines[i])
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		k, ok := tomlLineKey(t)
		if !ok || k != key {
			continue
		}
		idx := strings.IndexByte(t, '=')
		val := strings.TrimSpace(t[idx+1:])
		if ci := strings.IndexByte(val, '#'); ci >= 0 {
			val = val[:ci]
		}
		val = strings.TrimSpace(val)
		val = strings.Trim(val, `"`)
		return val, true
	}
	return "", false
}

func tomlSetTopLevelKey(content, key, value string) string {
	newLine := key + ` = "` + value + `"`
	if content == "" {
		return newLine + "\n"
	}
	lines := strings.Split(content, "\n")
	end := tomlTopLevelEnd(lines)
	for i := 0; i < end; i++ {
		t := strings.TrimSpace(lines[i])
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if k, ok := tomlLineKey(t); ok && k == key {
			lines[i] = newLine
			return strings.Join(lines, "\n")
		}
	}
	out := make([]string, 0, len(lines)+1)
	out = append(out, lines[:end]...)
	out = append(out, newLine)
	out = append(out, lines[end:]...)
	return strings.Join(out, "\n")
}

func tomlDeleteTopLevelKey(content, key string) string {
	if content == "" {
		return content
	}
	lines := strings.Split(content, "\n")
	end := tomlTopLevelEnd(lines)
	for i := 0; i < end; i++ {
		t := strings.TrimSpace(lines[i])
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if k, ok := tomlLineKey(t); ok && k == key {
			lines = append(lines[:i], lines[i+1:]...)
			return strings.Join(lines, "\n")
		}
	}
	return content
}
