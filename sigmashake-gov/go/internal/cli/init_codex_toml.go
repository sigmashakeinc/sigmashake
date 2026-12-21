package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/tomlzero"
)

const (
	codexManagedGlobalBeginMarker  = "# BEGIN SSG CODEX GOVERNANCE (managed by ssg; do not edit)"
	codexManagedGlobalEndMarker    = "# END SSG CODEX GOVERNANCE (managed by ssg; do not edit)"
	codexManagedProjectBeginMarker = "# BEGIN SSG CODEX PROJECT MCP (managed by ssg; do not edit)"
	codexManagedProjectEndMarker   = "# END SSG CODEX PROJECT MCP (managed by ssg; do not edit)"
	codexKnownPluginID             = "ssg-governance@personal"
)

var (
	codexConflictingPluginIDs = map[string]bool{codexKnownPluginID: true}
	codexMigratablePluginIDs  = map[string]bool{codexKnownPluginID: true}
)

type codexManagedSpan struct {
	Found       bool
	Start       int
	MarkerStart int
	End         int
}

type codexTOMLFile struct {
	Path        string
	Data        []byte
	Mode        os.FileMode
	FileMode    os.FileMode
	Info        os.FileInfo
	Links       uint64
	IdentityDev string
	IdentityIno string
	ParentInfo  os.FileInfo
	Exists      bool
	Newline     string
	Root        map[string]any
	Global      codexManagedSpan
	Project     codexManagedSpan
}

type codexFileState struct {
	Exists      bool
	Data        []byte
	Mode        os.FileMode
	FileMode    os.FileMode
	Info        os.FileInfo
	Links       uint64
	IdentityDev string
	IdentityIno string
	ParentInfo  os.FileInfo
}

type codexFileMutation struct {
	Path   string
	Before codexFileState
	After  codexFileState
}

type codexNativeInstallResult struct {
	GlobalPath      string
	ProjectPath     string
	HookCount       int
	HooksFeatureOff bool
	LegacyRemoved   int
	PluginsDisabled []string
}

type codexNativeUninstallResult struct {
	HooksRemoved   int
	GlobalRemoved  bool
	ProjectRemoved bool
	MCPRemoved     bool
}

type codexLegacyTOMLRemoval struct {
	Hooks int
	MCP   bool
}

func (removal codexLegacyTOMLRemoval) Count() int {
	count := removal.Hooks
	if removal.MCP {
		count++
	}
	return count
}

func codexHomeDir() string {
	if home := strings.TrimSpace(os.Getenv("CODEX_HOME")); home != "" {
		return filepath.Clean(home)
	}
	return filepath.Join(config.Home(), ".codex")
}

func codexProjectConfigTomlPath(projectDir string) string {
	return filepath.Join(projectDir, ".codex", "config.toml")
}

func codexCanonicalConfigPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolve absolute Codex config path %s: %w", path, err)
	}
	abs = filepath.Clean(abs)
	leaf := filepath.Base(abs)
	current := filepath.Dir(abs)
	missing := []string{}
	for {
		resolved, resolveErr := filepath.EvalSymlinks(current)
		if resolveErr == nil {
			for i := len(missing) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, missing[i])
			}
			return filepath.Join(resolved, leaf), nil
		}
		if !os.IsNotExist(resolveErr) {
			return "", fmt.Errorf("canonicalize Codex config parent %s: %w", current, resolveErr)
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", fmt.Errorf("canonicalize Codex config path %s: no existing ancestor", path)
		}
		missing = append(missing, filepath.Base(current))
		current = parent
	}
}

func codexConfigPathsAlias(first, second string) bool {
	return first == second
}

var codexConfigLinkCount = codexFileLinkCount

var codexAfterOpenBeforeRead = func(string) {}

func codexReadStrictState(path, kind string) (codexFileState, error) {
	parentInfo, err := codexStrictParentInfo(path)
	if err != nil {
		return codexFileState{}, err
	}
	file, err := codexOpenNoFollow(path)
	if err != nil {
		return codexStrictOpenFailure(path, kind, err, parentInfo)
	}
	defer file.Close() //nolint:errcheck -- the snapshot is already complete

	inspected, err := codexStrictInspectOpen(file, path, kind)
	if err != nil {
		return codexFileState{}, err
	}
	codexAfterOpenBeforeRead(path)
	data, err := io.ReadAll(file)
	if err != nil {
		return codexFileState{}, fmt.Errorf("read %s: %w", path, err)
	}
	if err := codexStrictVerifyUnchanged(file, path, kind, inspected); err != nil {
		return codexFileState{}, err
	}
	before := inspected.info
	return codexFileState{
		Exists:      true,
		Data:        data,
		Mode:        codexSupportedModeBits(before.Mode()),
		FileMode:    before.Mode(),
		Info:        before,
		Links:       inspected.links,
		IdentityDev: inspected.identityDev,
		IdentityIno: inspected.identityIno,
		ParentInfo:  parentInfo,
	}, nil
}

type codexStrictInspected struct {
	info        os.FileInfo
	links       uint64
	identityDev string
	identityIno string
}

func codexStrictParentInfo(path string) (os.FileInfo, error) {
	var parentInfo os.FileInfo
	if info, parentErr := os.Lstat(filepath.Dir(path)); parentErr == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return nil, fmt.Errorf("transaction parent %s is not a directory", filepath.Dir(path))
		}
		parentInfo = info
	} else if !os.IsNotExist(parentErr) {
		return nil, parentErr
	}
	return parentInfo, nil
}

func codexStrictOpenFailure(path, kind string, err error, parentInfo os.FileInfo) (codexFileState, error) {
	if os.IsNotExist(err) {
		return codexFileState{Mode: 0o644, ParentInfo: parentInfo}, nil
	}
	if info, statErr := os.Lstat(path); statErr == nil && info.Mode()&os.ModeSymlink != 0 {
		return codexFileState{}, fmt.Errorf("refusing symlink %s %s", kind, path)
	}
	return codexFileState{}, fmt.Errorf("inspect %s: %w", path, err)
}

func codexStrictInspectOpen(file *os.File, path, kind string) (codexStrictInspected, error) {
	before, err := file.Stat()
	if err != nil {
		return codexStrictInspected{}, fmt.Errorf("inspect open %s %s: %w", kind, path, err)
	}
	if before.Mode()&os.ModeSymlink != 0 || !before.Mode().IsRegular() {
		return codexStrictInspected{}, fmt.Errorf("refusing symlink or non-regular %s %s", kind, path)
	}
	links, known := codexConfigLinkCount(file, before)
	if !known {
		return codexStrictInspected{}, fmt.Errorf("cannot determine hard-link count for %s %s; refusing to continue", kind, path)
	}
	if links > 1 {
		return codexStrictInspected{}, fmt.Errorf("refusing hard-linked %s %s (link count %d)", kind, path, links)
	}
	identityDev, identityIno, err := codexStableFileIdentity(file, before)
	if err != nil {
		return codexStrictInspected{}, fmt.Errorf("identify open %s %s: %w", kind, path, err)
	}
	return codexStrictInspected{info: before, links: links, identityDev: identityDev, identityIno: identityIno}, nil
}

func codexStrictVerifyUnchanged(file *os.File, path, kind string, inspected codexStrictInspected) error {
	before := inspected.info
	after, err := file.Stat()
	if err != nil {
		return fmt.Errorf("reinspect open %s %s: %w", kind, path, err)
	}
	afterLinks, afterKnown := codexConfigLinkCount(file, after)
	if !afterKnown || !os.SameFile(before, after) || before.Mode() != after.Mode() || inspected.links != afterLinks {
		return fmt.Errorf("%s %s changed while it was being read", kind, path)
	}
	live, err := os.Lstat(path)
	if err != nil || live.Mode()&os.ModeSymlink != 0 || !live.Mode().IsRegular() || !os.SameFile(after, live) {
		return fmt.Errorf("%s %s changed while it was being read", kind, path)
	}
	return nil
}

func codexAssertBoundParentExpected(parent *os.File, targetPath string, expected codexFileState) error {
	if err := codexParentStillBound(parent, targetPath); err != nil {
		return err
	}
	if expected.ParentInfo == nil {
		return nil
	}
	opened, err := parent.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(opened, expected.ParentInfo) {
		return fmt.Errorf("transaction parent %s changed after validation", filepath.Dir(targetPath))
	}
	return nil
}

func codexExistingConfigsSameFile(first, second string) (bool, error) {
	firstInfo, firstErr := os.Lstat(first)
	if firstErr != nil {
		if os.IsNotExist(firstErr) {
			return false, nil
		}
		return false, fmt.Errorf("inspect Codex config %s: %w", first, firstErr)
	}
	secondInfo, secondErr := os.Lstat(second)
	if secondErr != nil {
		if os.IsNotExist(secondErr) {
			return false, nil
		}
		return false, fmt.Errorf("inspect Codex config %s: %w", second, secondErr)
	}
	if firstInfo.Mode()&os.ModeSymlink != 0 || secondInfo.Mode()&os.ModeSymlink != 0 || !firstInfo.Mode().IsRegular() || !secondInfo.Mode().IsRegular() {
		return false, nil
	}
	return os.SameFile(firstInfo, secondInfo), nil
}

func codexDetectNewline(data []byte) string {
	if bytes.Contains(data, []byte("\r\n")) {
		return "\r\n"
	}
	return "\n"
}

func codexValidateTOML(path string, data []byte) (map[string]any, error) {
	doc, err := tomlzero.Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s is malformed TOML: %w", path, err)
	}
	return doc.Root, nil
}

func codexLineStart(data []byte, offset int) int {
	if offset <= 0 {
		return 0
	}
	if i := bytes.LastIndexByte(data[:offset], '\n'); i >= 0 {
		return i + 1
	}
	return 0
}

func codexLineEnd(data []byte, offset int) int {
	if offset >= len(data) {
		return len(data)
	}
	if i := bytes.IndexByte(data[offset:], '\n'); i >= 0 {
		return offset + i + 1
	}
	return len(data)
}

func codexFindManagedSpan(data []byte, begin, end string) (codexManagedSpan, error) {
	doc, err := tomlzero.Parse(data)
	if err != nil {
		return codexManagedSpan{}, fmt.Errorf("parse TOML comments: %w", err)
	}
	beginOffsets, endOffsets := codexMarkerOffsets(data, doc.Expressions, begin, end)
	if len(beginOffsets) == 0 && len(endOffsets) == 0 {
		return codexManagedSpan{}, nil
	}
	if len(beginOffsets) != 1 || len(endOffsets) != 1 || beginOffsets[0] >= endOffsets[0] {
		return codexManagedSpan{}, fmt.Errorf("malformed SSG managed span %q/%q: expected exactly one balanced marker pair", begin, end)
	}
	markerStart := beginOffsets[0]
	start := markerStart
	if markerStart > 0 {
		start--
		if start > 0 && data[start-1] == '\r' {
			start--
		}
	}
	return codexManagedSpan{Found: true, Start: start, MarkerStart: markerStart, End: endOffsets[0]}, nil
}

func codexMarkerOffsets(data []byte, expressions []tomlzero.Expression, begin, end string) (beginOffsets, endOffsets []int) {
	beginOffsets = []int{}
	endOffsets = []int{}
	for _, expression := range expressions {
		if expression.Kind != tomlzero.Comment {
			continue
		}
		offset := expression.Start
		lineStart := codexLineStart(data, offset)
		lineEnd := expression.End
		line := strings.TrimSuffix(strings.TrimSuffix(string(data[lineStart:lineEnd]), "\n"), "\r")
		if line == begin {
			beginOffsets = append(beginOffsets, lineStart)
		}
		if line == end {
			endOffsets = append(endOffsets, lineEnd)
		}
	}
	return beginOffsets, endOffsets
}

func codexManagedSpansOverlap(first, second codexManagedSpan) bool {
	return first.Found && second.Found && first.Start < second.End && second.Start < first.End
}

func codexReadTOMLFile(path string) (codexTOMLFile, error) {
	out := codexTOMLFile{Path: path, Mode: 0o644, Newline: "\n", Root: map[string]any{}}
	state, err := codexReadStrictState(path, "Codex config")
	if err != nil {
		return out, err
	}
	out.ParentInfo = state.ParentInfo
	if !state.Exists {
		return out, nil
	}
	data := state.Data
	root, err := codexValidateTOML(path, data)
	if err != nil {
		return out, err
	}
	global, project, err := codexFindManagedSpans(path, data)
	if err != nil {
		return out, err
	}
	out.Data = data
	out.Mode = state.Mode
	out.FileMode = state.FileMode
	out.Info = state.Info
	out.Links = state.Links
	out.IdentityDev = state.IdentityDev
	out.IdentityIno = state.IdentityIno
	out.Exists = true
	out.Newline = codexDetectNewline(data)
	out.Root = root
	out.Global = global
	out.Project = project
	return out, nil
}

func codexFindManagedSpans(path string, data []byte) (global, project codexManagedSpan, err error) {
	global, err = codexFindManagedSpan(data, codexManagedGlobalBeginMarker, codexManagedGlobalEndMarker)
	if err != nil {
		return global, project, fmt.Errorf("%s: %w", path, err)
	}
	project, err = codexFindManagedSpan(data, codexManagedProjectBeginMarker, codexManagedProjectEndMarker)
	if err != nil {
		return global, project, fmt.Errorf("%s: %w", path, err)
	}
	if codexManagedSpansOverlap(global, project) {
		return global, project, fmt.Errorf("%s: crossed or overlapping SSG managed global/project spans", path)
	}
	if global.Found {
		if err := codexValidateExactManagedSpan(data[global.MarkerStart:global.End], false); err != nil {
			return global, project, fmt.Errorf("%s: customized SSG managed global span: %w", path, err)
		}
	}
	if project.Found {
		if err := codexValidateExactManagedSpan(data[project.MarkerStart:project.End], true); err != nil {
			return global, project, fmt.Errorf("%s: customized SSG managed project span: %w", path, err)
		}
	}
	return global, project, nil
}

func codexCheckPluginNativeConflict() error {
	file, err := codexReadTOMLFile(codexConfigTomlPath())
	if err != nil {
		return err
	}
	if !file.Global.Found {
		return nil
	}
	return fmt.Errorf("SSG native Codex governance is already configured in %s. Choose one delivery path: disable the ssg-governance plugin, or run ssg uninstall to remove the native installation before enabling the plugin.", file.Path)
}

var codexPluginListCommand = func() ([]byte, error) {
	cmd := exec.Command("codex", "plugin", "list", "--available", "--json")
	return cmd.Output()
}

func codexKnownPluginCachePresent() (bool, error) {
	pluginDir := filepath.Join(codexHomeDir(), "plugins", "cache", "personal", "ssg-governance")
	info, err := os.Lstat(pluginDir)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("inspect Codex plugin cache %s: %w", pluginDir, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return false, fmt.Errorf("untrusted Codex plugin cache path %s", pluginDir)
	}
	return true, nil
}

func codexPluginRemedy(id string) string {
	return fmt.Sprintf("Fix it with `codex plugin remove %s`, or set enabled = false under [plugins.%q] in %s. To skip Codex, run `ssg init --client claude-code`.", id, id, codexConfigTomlPath())
}

func codexPluginMigrationError(id string, cause error) error {
	return fmt.Errorf("cannot turn off the old Codex plugin %s: %w. %s", id, cause, codexPluginRemedy(id))
}

func codexCheckEnabledPluginConflict() ([]string, error) {
	data, err := codexPluginListCommand()
	if err != nil {
		return nil, fmt.Errorf("cannot verify whether Codex plugin %s is enabled: %w", codexKnownPluginID, err)
	}
	installed, err := codexParsePluginList(data)
	if err != nil {
		return nil, err
	}
	seen := map[string]struct{}{}
	migrate := []string{}
	for i, raw := range installed {
		id, enabled, err := codexPluginListEntry(i, raw, seen)
		if err != nil {
			return nil, err
		}
		if !enabled || !codexConflictingPluginIDs[id] {
			continue
		}
		if codexMigratablePluginIDs[id] {
			migrate = append(migrate, id)
			continue
		}
		return nil, fmt.Errorf("Codex plugin %s is enabled and loads a second set of hooks next to native SSG governance. %s", id, codexPluginRemedy(id))
	}
	return migrate, nil
}

func codexParsePluginList(data []byte) ([]any, error) {
	if !utf8.Valid(data) {
		return nil, fmt.Errorf("cannot verify whether Codex plugin %s is enabled: invalid plugin-list JSON: output is not valid UTF-8", codexKnownPluginID)
	}
	if err := codexRejectDuplicateJSONKeys(data); err != nil {
		return nil, fmt.Errorf("cannot verify whether Codex plugin %s is enabled: invalid plugin-list JSON: %w", codexKnownPluginID, err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("cannot verify whether Codex plugin %s is enabled: invalid plugin-list JSON: %w", codexKnownPluginID, err)
	}
	installed, ok := doc["installed"].([]any)
	if !ok {
		return nil, fmt.Errorf("cannot verify whether Codex plugin %s is enabled: plugin-list JSON has no installed array", codexKnownPluginID)
	}
	return installed, nil
}

func codexPluginListEntry(i int, raw any, seen map[string]struct{}) (string, bool, error) {
	entry, ok := raw.(map[string]any)
	if !ok {
		return "", false, fmt.Errorf("cannot verify whether Codex plugin %s is enabled: installed[%d] is not an authoritative plugin entry", codexKnownPluginID, i)
	}
	id, idOK := entry["pluginId"].(string)
	enabled, enabledOK := entry["enabled"].(bool)
	if !idOK || !codexValidPluginID(id) || !enabledOK {
		return "", false, fmt.Errorf("cannot verify whether Codex plugin %s is enabled: installed[%d] is not an authoritative plugin entry", codexKnownPluginID, i)
	}
	if _, duplicate := seen[id]; duplicate {
		return "", false, fmt.Errorf("cannot verify whether Codex plugin %s is enabled: duplicate installed plugin %s", codexKnownPluginID, id)
	}
	seen[id] = struct{}{}
	return id, enabled, nil
}

var codexEnabledTrueLine = lazyRe(`^([^=]*=[ \t]*)true\b`)

func codexPathEqual(a, b []string) bool {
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

func codexDisablePluginTOML(data []byte, id string) ([]byte, error) {
	doc, err := tomlzero.Parse(data)
	if err != nil {
		return nil, fmt.Errorf("parse Codex config: %w", err)
	}
	target := []string{"plugins", id}
	targetKey := []string{"plugins", id, "enabled"}
	current := []string{}
	headerEnd := -1
	for _, expression := range doc.Expressions {
		switch expression.Kind {
		case tomlzero.Table, tomlzero.ArrayTable:
			current = expression.Path
			if expression.Kind == tomlzero.Table && codexPathEqual(current, target) {
				headerEnd = expression.End
			}
		case tomlzero.KeyValue:
			full := append(append([]string{}, current...), expression.Path...)
			if !codexPathEqual(full, targetKey) {
				continue
			}
			return codexFlipPluginEnabled(data, expression, id)
		}
	}
	if headerEnd < 0 {
		return nil, fmt.Errorf("no [plugins.%q] table in the Codex config", id)
	}
	return codexInsertPluginEnabledFalse(data, headerEnd), nil
}

func codexFlipPluginEnabled(data []byte, expression tomlzero.Expression, id string) ([]byte, error) {
	match := codexEnabledTrueLine().FindSubmatchIndex(data[expression.Start:expression.End])
	if match == nil {
		return nil, fmt.Errorf("the enabled value of plugin %s is not a plain `true`", id)
	}
	valueStart := expression.Start + match[3]
	out := append([]byte(nil), data[:valueStart]...)
	out = append(out, "false"...)
	return append(out, data[valueStart+len("true"):]...), nil
}

func codexInsertPluginEnabledFalse(data []byte, headerEnd int) []byte {
	newline := codexDetectNewline(data)
	insert := "enabled = false" + newline
	if data[headerEnd-1] != '\n' {
		insert = newline + insert
	}
	out := append([]byte(nil), data[:headerEnd]...)
	out = append(out, insert...)
	return append(out, data[headerEnd:]...)
}

func codexValidPluginID(id string) bool {
	separator := strings.LastIndexByte(id, '@')
	if separator <= 0 || separator == len(id)-1 || strings.Count(id, "@") != 1 {
		return false
	}
	return codexPluginIDPartValid(id[:separator]) && codexPluginIDPartValid(id[separator+1:])
}

func codexPluginIDPartValid(part string) bool {
	for i, char := range []byte(part) {
		if !codexPluginIDCharValid(i, char) {
			return false
		}
	}
	return true
}

func codexPluginIDCharValid(i int, char byte) bool {
	if (char >= 'A' && char <= 'Z') || (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9') {
		return true
	}
	return i > 0 && (char == '.' || char == '_' || char == '-')
}

func codexRemoveSpan(data []byte, span codexManagedSpan) []byte {
	if !span.Found {
		return append([]byte(nil), data...)
	}
	out := make([]byte, 0, len(data)-(span.End-span.Start))
	out = append(out, data[:span.Start]...)
	out = append(out, data[span.End:]...)
	return out
}

func codexAppendSpan(data []byte, span, newline string) []byte {
	out := append([]byte(nil), data...)
	if len(out) > 0 {
		out = append(out, []byte(newline)...)
	}
	span = strings.ReplaceAll(span, "\n", newline)
	out = append(out, []byte(span)...)
	if !bytes.HasSuffix(out, []byte(newline)) {
		out = append(out, []byte(newline)...)
	}
	return out
}

func codexPosixQuote(arg string) string {
	return "'" + strings.ReplaceAll(arg, "'", "'\"'\"'") + "'"
}

func codexWindowsQuote(arg string) string {
	return "\"" + strings.ReplaceAll(arg, "\"", "\\\"") + "\""
}

func codexCommandLine(command string, args []string, windows bool) string {
	parts := make([]string, 0, len(args)+1)
	if windows {
		parts = append(parts, codexWindowsQuote(command))
		for _, arg := range args {
			parts = append(parts, codexWindowsQuote(arg))
		}
	} else {
		parts = append(parts, codexPosixQuote(command))
		for _, arg := range args {
			parts = append(parts, codexPosixQuote(arg))
		}
	}
	return strings.Join(parts, " ")
}

func codexNativeHookEvents(enabled map[string]bool) []initClaudeHookEvent {
	allowed := map[string]bool{
		"PreToolUse": true, "PostToolUse": true, "SessionStart": true,
		"PreCompact": true, "Stop": true, "SubagentStop": true,
	}
	events := []initClaudeHookEvent{}
	for _, event := range initClaudeHookEvents {
		if !allowed[event.EventKey] {
			continue
		}
		if enabled != nil && !enabled[event.EventKey] {
			continue
		}
		events = append(events, event)
	}
	return events
}

func codexRenderHookTables(exe, client string, events []initClaudeHookEvent) string {
	client = strings.TrimSpace(client)
	if client == "" {
		client = "codex"
	}
	lines := make([]string, 0, len(events))
	for _, event := range events {
		args := []string{"hook", event.Event, "--client=" + client}
		if event.EventKey == "PreToolUse" {
			args = []string{"hook", "codex", "--source=native", "--client=" + client}
		}
		lines = append(lines, "[[hooks."+event.EventKey+"]]")
		if event.EventKey == "PreToolUse" || event.EventKey == "PostToolUse" {
			lines = append(lines, "matcher = \"\"")
		}
		lines = append(lines,
			"", "[[hooks."+event.EventKey+".hooks]]",
			"type = \"command\"",
			"command = \""+codexEscapeToml(codexCommandLine(exe, args, false))+"\"",
			"command_windows = \""+codexEscapeToml(codexCommandLine(exe, args, true))+"\"",
			"timeout = 30",
			"statusMessage = \"Checking SSG governance\"", "",
		)
	}
	return strings.Join(lines, "\n")
}

func codexRenderMCPBlock(spec ssgCommandSpec) string {
	args := make([]string, 0, len(spec.Args))
	for _, arg := range spec.Args {
		args = append(args, "\""+codexEscapeToml(arg)+"\"")
	}
	lines := []string{
		"[mcp_servers.ssg-governance]",
		"command = \"" + codexEscapeToml(spec.Command) + "\"",
		"args = [" + strings.Join(args, ", ") + "]",
	}
	if len(spec.Env) > 0 {
		keys := make([]string, 0, len(spec.Env))
		for key := range spec.Env {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		lines = append(lines, "", "[mcp_servers.ssg-governance.env]")
		for _, key := range keys {
			lines = append(lines, key+" = \""+codexEscapeToml(spec.Env[key])+"\"")
		}
	}
	for _, toolName := range codexApprovedMcpTools {
		lines = append(lines, "", "[mcp_servers.ssg-governance.tools."+toolName+"]", "approval_mode = \"approve\"")
	}
	return strings.Join(lines, "\n")
}

func codexRenderGlobalSpan(exe, client string, events []initClaudeHookEvent, mcpEnabled bool, spec ssgCommandSpec) string {
	parts := []string{codexManagedGlobalBeginMarker}
	if len(events) > 0 {
		parts = append(parts, codexRenderHookTables(exe, client, events))
	}
	if mcpEnabled {
		parts = append(parts, codexRenderMCPBlock(spec))
	}
	parts = append(parts, codexManagedGlobalEndMarker)
	return strings.Join(parts, "\n") + "\n"
}

func codexRenderProjectSpan(spec ssgCommandSpec) string {
	return codexManagedProjectBeginMarker + "\n" + codexRenderMCPBlock(spec) + "\n" + codexManagedProjectEndMarker + "\n"
}

func codexManagedSpanLF(raw []byte) (string, error) {
	withoutCRLF := bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))
	if bytes.ContainsRune(withoutCRLF, '\r') {
		return "", errors.New("managed span contains a bare carriage return")
	}
	return string(withoutCRLF), nil
}

func codexMapSlice(value any) ([]map[string]any, bool) {
	if entries, ok := value.([]map[string]any); ok {
		return entries, true
	}
	generic, ok := value.([]any)
	if !ok {
		return nil, false
	}
	entries := make([]map[string]any, len(generic))
	for i, value := range generic {
		entry, ok := value.(map[string]any)
		if !ok {
			return nil, false
		}
		entries[i] = entry
	}
	return entries, true
}

func codexManagedHookArgs(event initClaudeHookEvent, client string) []string {
	if event.EventKey == "PreToolUse" {
		return []string{"hook", "codex", "--source=native", "--client=" + client}
	}
	return []string{"hook", event.Event, "--client=" + client}
}

func codexUnquoteManagedPosix(value string) (string, bool) {
	if len(value) < 2 || value[0] != '\'' || value[len(value)-1] != '\'' {
		return "", false
	}
	decoded := strings.ReplaceAll(value[1:len(value)-1], "'\"'\"'", "'")
	return decoded, codexPosixQuote(decoded) == value
}

func codexManagedHookIdentity(command string, event initClaudeHookEvent) (string, string, bool) {
	for _, client := range []string{"codex", "codex-desktop"} {
		args := codexManagedHookArgs(event, client)
		quotedArgs := make([]string, len(args))
		for i, arg := range args {
			quotedArgs[i] = codexPosixQuote(arg)
		}
		tail := " " + strings.Join(quotedArgs, " ")
		if !strings.HasSuffix(command, tail) {
			continue
		}
		exe, ok := codexUnquoteManagedPosix(strings.TrimSuffix(command, tail))
		if ok && command == codexCommandLine(exe, args, false) {
			return exe, client, true
		}
	}
	return "", "", false
}

func codexManagedHookModel(root map[string]any) ([]initClaudeHookEvent, string, string, error) {
	rawHooks, exists := root["hooks"]
	if !exists {
		return nil, "", "", nil
	}
	hooks, ok := rawHooks.(map[string]any)
	if !ok || len(hooks) == 0 {
		return nil, "", "", errors.New("hooks is not a non-empty event table")
	}
	events, err := codexManagedHookEvents(hooks)
	if err != nil {
		return nil, "", "", err
	}
	exe, client, err := codexManagedHookCommand(hooks, events[0])
	if err != nil {
		return nil, "", "", err
	}
	return events, exe, client, nil
}

func codexManagedHookEvents(hooks map[string]any) ([]initClaudeHookEvent, error) {
	allowed := map[string]initClaudeHookEvent{}
	for _, event := range codexNativeHookEvents(nil) {
		allowed[event.EventKey] = event
	}
	for eventKey := range hooks {
		if _, ok := allowed[eventKey]; !ok {
			return nil, fmt.Errorf("unsupported managed hook event %q", eventKey)
		}
	}
	events := []initClaudeHookEvent{}
	for _, event := range codexNativeHookEvents(nil) {
		if _, exists := hooks[event.EventKey]; exists {
			events = append(events, event)
		}
	}
	return events, nil
}

func codexManagedHookCommand(hooks map[string]any, first initClaudeHookEvent) (string, string, error) {
	firstEntries, ok := codexMapSlice(hooks[first.EventKey])
	if !ok || len(firstEntries) != 1 {
		return "", "", errors.New("managed hook event is not one generated table")
	}
	handlers, ok := codexMapSlice(firstEntries[0]["hooks"])
	if !ok || len(handlers) != 1 {
		return "", "", errors.New("managed hook event is not one generated handler")
	}
	command, ok := handlers[0]["command"].(string)
	if !ok {
		return "", "", errors.New("managed hook command is missing")
	}
	exe, client, ok := codexManagedHookIdentity(command, first)
	if !ok {
		return "", "", errors.New("managed hook command is not an exact SSG command")
	}
	return exe, client, nil
}

func codexManagedMCPModel(root map[string]any) (ssgCommandSpec, string, bool, error) {
	rawServers, exists := root["mcp_servers"]
	if !exists {
		return ssgCommandSpec{}, "", false, nil
	}
	servers, ok := rawServers.(map[string]any)
	if !ok || len(servers) != 1 {
		return ssgCommandSpec{}, "", true, errors.New("managed MCP root is not the single ssg-governance server")
	}
	server, ok := servers["ssg-governance"].(map[string]any)
	if !ok || len(server) != 4 {
		return ssgCommandSpec{}, "", true, errors.New("managed MCP server does not have the generated field set")
	}
	command, args, client, fieldsOK := codexMCPServerFields(server)
	if !fieldsOK {
		return ssgCommandSpec{}, "", true, errors.New("managed MCP command/args/env is not generated SSG data")
	}
	if !codexLegacyToolsExact(server["tools"]) {
		return ssgCommandSpec{}, "", true, errors.New("managed MCP tools are not the generated approval set")
	}
	return ssgCommandSpec{Command: command, Args: args, Env: map[string]string{"SSG_CLIENT": client}}, client, true, nil
}

func codexIsCodexClient(client string) bool {
	return client == "codex" || client == "codex-desktop"
}

func codexMCPServerFields(server map[string]any) (string, []string, string, bool) {
	command, commandOK := server["command"].(string)
	rawArgs, argsOK := server["args"].([]any)
	args, stringsOK := codexStringArgs(rawArgs)
	env, envOK := server["env"].(map[string]any)
	client, clientOK := env["SSG_CLIENT"].(string)
	if !commandOK || !argsOK || !stringsOK || !envOK || !clientOK || len(env) != 1 || !codexIsCodexClient(client) {
		return "", nil, "", false
	}
	return command, args, client, true
}

func codexManagedMCPArgsExact(spec ssgCommandSpec, client string) bool {
	expected := []string{"mcp-server", "--client=" + client}
	if codexArgsEqual(spec.Args, expected) {
		return true
	}
	return len(spec.Args) == len(expected)+1 && codexArgsEqual(spec.Args[:len(expected)], expected) && strings.HasPrefix(spec.Args[len(expected)], "--tools=") && strings.TrimPrefix(spec.Args[len(expected)], "--tools=") != ""
}

func codexValidateExactManagedSpan(raw []byte, project bool) error {
	span, err := codexManagedSpanLF(raw)
	if err != nil {
		return err
	}
	root, err := codexValidateTOML("managed span", []byte(span))
	if err != nil {
		return err
	}
	spec, mcpClient, mcpEnabled, err := codexManagedMCPModel(root)
	if err != nil {
		return err
	}
	if project {
		return codexValidateExactProjectSpan(span, root, spec, mcpClient, mcpEnabled)
	}
	return codexValidateExactGlobalSpan(span, root, spec, mcpClient, mcpEnabled)
}

func codexValidateExactProjectSpan(span string, root map[string]any, spec ssgCommandSpec, mcpClient string, mcpEnabled bool) error {
	if !mcpEnabled || len(root) != 1 || spec.Command != "ssg" || !codexManagedMCPArgsExact(spec, mcpClient) {
		return errors.New("project span is not the generated portable SSG MCP model")
	}
	if span != codexRenderProjectSpan(spec) {
		return errors.New("project span bytes differ from the exact generated SSG structure")
	}
	return nil
}

func codexValidateExactGlobalSpan(span string, root map[string]any, spec ssgCommandSpec, mcpClient string, mcpEnabled bool) error {
	events, exe, hookClient, err := codexManagedHookModel(root)
	if err != nil {
		return err
	}
	client := codexManagedGlobalClient(hookClient, mcpClient)
	if mcpEnabled {
		if err := codexValidateGlobalMCP(spec, mcpClient, client, exe); err != nil {
			return err
		}
	}
	if span != codexRenderGlobalSpan(exe, client, events, mcpEnabled, spec) {
		return errors.New("global span bytes differ from the exact generated SSG structure")
	}
	return nil
}

func codexManagedGlobalClient(hookClient, mcpClient string) string {
	if hookClient != "" {
		return hookClient
	}
	if mcpClient != "" {
		return mcpClient
	}
	return "codex"
}

func codexValidateGlobalMCP(spec ssgCommandSpec, mcpClient, client, exe string) error {
	if mcpClient != client || !codexManagedMCPArgsExact(spec, client) {
		return errors.New("global managed MCP client/args do not match the generated hook model")
	}
	if exe != "" {
		if spec.Command != exe {
			return errors.New("global managed MCP command differs from the managed hook executable")
		}
	} else if !codexLegacyAbsolutePath(spec.Command) {
		return errors.New("global managed MCP command is not an absolute installed executable")
	}
	return nil
}

func codexHooksFeatureOff(root map[string]any) bool {
	features, _ := root["features"].(map[string]any)
	if features == nil {
		return false
	}
	if value, ok := features["hooks"].(bool); ok {
		return !value
	}
	if value, ok := features["codex_hooks"].(bool); ok {
		return !value
	}
	return false
}

type codexTOMLHeader struct {
	Path  []string
	Array bool
	Start int
	End   int
}

func codexTOMLHeaders(data []byte) ([]codexTOMLHeader, error) {
	doc, err := tomlzero.Parse(data)
	if err != nil {
		return nil, err
	}
	headers := []codexTOMLHeader{}
	for _, expression := range doc.Expressions {
		if expression.Kind != tomlzero.Table && expression.Kind != tomlzero.ArrayTable {
			continue
		}
		headers = append(headers, codexTOMLHeader{
			Path:  append([]string(nil), expression.Path...),
			Array: expression.Kind == tomlzero.ArrayTable,
			Start: expression.Start,
		})
	}
	for i := range headers {
		headers[i].End = len(data)
		if i+1 < len(headers) {
			headers[i].End = headers[i+1].Start
		}
	}
	return headers, nil
}

func codexLegacyTableOwnedEnd(raw []byte) (int, error) {
	doc, err := tomlzero.Parse(raw)
	if err != nil {
		return 0, err
	}
	lastExpressionEnd := 0
	commentOffsets := []int{}
	for _, expression := range doc.Expressions {
		if expression.Kind == tomlzero.Comment {
			commentOffsets = append(commentOffsets, expression.Start)
			continue
		}
		if expression.End > lastExpressionEnd {
			lastExpressionEnd = expression.End
		}
	}
	if lastExpressionEnd == 0 {
		return 0, errors.New("legacy SSG table has no owned expressions")
	}
	for _, offset := range commentOffsets {
		if offset < lastExpressionEnd {
			return 0, errors.New("legacy SSG hook table contains an inline or attached comment; refusing to guess ownership")
		}
		between := raw[lastExpressionEnd:offset]
		if !bytes.Contains(between, []byte("\n")) {
			return 0, errors.New("legacy SSG hook table has an attached trailing comment; refusing to guess ownership")
		}
		break
	}
	return lastExpressionEnd, nil
}

func codexPathHasPrefix(path, prefix []string) bool {
	if len(path) < len(prefix) {
		return false
	}
	for i := range prefix {
		if path[i] != prefix[i] {
			return false
		}
	}
	return true
}

func codexLooksLikeSsgCommand(command string) bool {
	fields := strings.Fields(command)
	for _, field := range fields {
		base := strings.ToLower(filepath.Base(strings.Trim(field, "'\"")))
		if base == "ssg" || base == "ssg.exe" || field == "@sigmashake/ssg" {
			return true
		}
	}
	return strings.Contains(command, "@sigmashake/ssg")
}

func codexLegacySpecLooksLikeSsg(command string, args []any) bool {
	if codexLooksLikeSsgCommand(command) {
		return true
	}
	if strings.EqualFold(filepath.Base(command), "npx") || strings.EqualFold(filepath.Base(command), "npx.cmd") {
		for _, arg := range args {
			if value, ok := arg.(string); ok && value == "@sigmashake/ssg" {
				return true
			}
		}
	}
	return false
}

func codexStringArgs(args []any) ([]string, bool) {
	out := make([]string, len(args))
	for i, value := range args {
		arg, ok := value.(string)
		if !ok {
			return nil, false
		}
		out[i] = arg
	}
	return out, true
}

func codexArgsEqual(actual, expected []string) bool {
	if len(actual) != len(expected) {
		return false
	}
	for i := range expected {
		if actual[i] != expected[i] {
			return false
		}
	}
	return true
}

func codexLegacyNormalizePath(value string) string {
	return strings.ReplaceAll(value, `\`, "/")
}

func codexLegacyPathBasename(value string) string {
	normalized := strings.TrimRight(codexLegacyNormalizePath(strings.Trim(value, "'\"")), "/")
	if separator := strings.LastIndexByte(normalized, '/'); separator >= 0 {
		return normalized[separator+1:]
	}
	return normalized
}

func codexLegacyAbsolutePath(value string) bool {
	if value == "" || strings.TrimSpace(value) != value {
		return false
	}
	normalized := codexLegacyNormalizePath(value)
	if strings.HasPrefix(value, `\\`) || strings.HasPrefix(value, "//") {
		return codexLegacyUNCPath(normalized)
	}
	if strings.HasPrefix(value, "/") {
		return true
	}
	return codexLegacyDriveLetterPath(normalized)
}

func codexLegacyUNCPath(normalized string) bool {
	parts := strings.Split(strings.TrimPrefix(normalized, "//"), "/")
	return len(parts) >= 3 && parts[0] != "" && parts[1] != "" && parts[len(parts)-1] != ""
}

func codexLegacyDriveLetterPath(normalized string) bool {
	return len(normalized) >= 3 &&
		((normalized[0] >= 'A' && normalized[0] <= 'Z') || (normalized[0] >= 'a' && normalized[0] <= 'z')) &&
		normalized[1] == ':' && normalized[2] == '/'
}

func codexLegacyLauncherCommand(command string) (string, bool) {
	if command == "" || strings.TrimSpace(command) != command || strings.ContainsAny(command, "'\"") {
		return "", false
	}
	normalized := codexLegacyNormalizePath(command)
	base := strings.ToLower(codexLegacyPathBasename(command))
	if normalized == codexLegacyPathBasename(command) {
		return base, true
	}
	if !codexLegacyAbsolutePath(command) {
		return "", false
	}
	return base, true
}

func codexLegacyAbsoluteCLIPath(value string) bool {
	return !strings.ContainsAny(value, "'\"") && codexLegacyAbsolutePath(value) && strings.HasSuffix(codexLegacyNormalizePath(value), "/sigmashake-gov/src/cli.ts")
}

func codexLegacyDirectExecutable(name string) bool {
	switch strings.ToLower(name) {
	case "ssg", "ssg.exe", "ssg-linux-x64", "ssg-linux-arm64", "ssg-darwin-x64", "ssg-darwin-arm64", "ssg-win32-x64", "ssg-win32-x64.exe":
		return true
	default:
		return false
	}
}

func codexLegacyLaunchExact(command string, args []string, client string, allowPinnedClient bool) bool {
	base, commandExact := codexLegacyLauncherCommand(command)
	if !commandExact {
		return false
	}
	expected, ok := codexLegacyExpectedLaunchArgs(base, args)
	if !ok {
		return false
	}
	if codexArgsEqual(args, expected) {
		return true
	}
	if allowPinnedClient && codexIsCodexClient(client) {
		return codexArgsEqual(args, append(append([]string{}, expected...), "--client="+client))
	}
	return false
}

func codexLegacyExpectedLaunchArgs(base string, args []string) ([]string, bool) {
	switch {
	case codexLegacyDirectExecutable(base):
		return []string{"mcp-server"}, true
	case base == "npx" || base == "npx.cmd":
		return []string{"-y", "@sigmashake/ssg", "mcp-server"}, true
	case base == "bun" || base == "bun.exe":
		if len(args) < 3 || !codexLegacyAbsoluteCLIPath(args[1]) {
			return nil, false
		}
		return []string{"run", args[1], "mcp-server"}, true
	}
	return nil, false
}

func codexLegacyToolsExact(value any) bool {
	tools, ok := value.(map[string]any)
	if !ok || len(tools) != len(codexApprovedMcpTools) {
		return false
	}
	for _, name := range codexApprovedMcpTools {
		entry, ok := tools[name].(map[string]any)
		if !ok || len(entry) != 1 || entry["approval_mode"] != "approve" {
			return false
		}
	}
	return true
}

func codexLegacyMCPExact(root map[string]any) (bool, error) {
	servers, _ := root["mcp_servers"].(map[string]any)
	if servers == nil {
		return false, nil
	}
	raw, exists := servers["ssg-governance"]
	if !exists {
		return false, nil
	}
	server, ok := raw.(map[string]any)
	if !ok {
		return false, errors.New("conflicting mcp_servers.ssg-governance value")
	}
	command, args, client, fieldsOK := codexMCPServerFields(server)
	if !fieldsOK || !codexLegacyLaunchExact(command, args, client, true) {
		return false, errors.New("conflicting mcp_servers.ssg-governance block is not an exact SSG legacy entry")
	}
	if err := codexLegacyMCPKeysExact(server); err != nil {
		return false, err
	}
	return true, nil
}

func codexLegacyMCPKeysExact(server map[string]any) error {
	allowed := map[string]bool{"command": true, "args": true, "env": true}
	if tools, exists := server["tools"]; exists {
		if !codexLegacyToolsExact(tools) {
			return errors.New("conflicting legacy SSG MCP tools block")
		}
		allowed["tools"] = true
	}
	for key := range server {
		if !allowed[key] {
			return fmt.Errorf("conflicting legacy SSG MCP key %q", key)
		}
	}
	return nil
}

func codexLegacyHookBlockExact(raw []byte) (bool, bool, error) {
	doc, err := codexValidateTOML("legacy SSG hook table", raw)
	if err != nil {
		return false, false, err
	}
	entry := codexLegacyHookBlockEntry(doc)
	if entry == nil {
		return false, false, nil
	}
	name, _ := entry["name"].(string)
	if name != "ssg-governance" {
		return false, false, nil
	}
	command, _ := entry["command"].(string)
	when, _ := entry["when"].(string)
	fields := strings.Fields(command)
	if when != "pre_tool_use" || len(fields) < 2 || !codexLegacyLaunchExact(fields[0], fields[1:], "", false) {
		return true, false, errors.New("conflicting [[hooks]] name=ssg-governance block")
	}
	if err := codexLegacyHookKeysExact(entry); err != nil {
		return true, false, err
	}
	return true, true, nil
}

func codexLegacyHookBlockEntry(doc map[string]any) map[string]any {
	entries, _ := doc["hooks"].([]map[string]any)
	if len(entries) == 0 {
		if generic, ok := doc["hooks"].([]any); ok && len(generic) > 0 {
			entry, _ := generic[0].(map[string]any)
			entries = []map[string]any{entry}
		}
	}
	if len(entries) != 1 {
		return nil
	}
	return entries[0]
}

func codexLegacyHookKeysExact(entry map[string]any) error {
	for key := range entry {
		if key != "name" && key != "when" && key != "command" {
			return fmt.Errorf("conflicting legacy SSG hook key %q", key)
		}
	}
	if len(entry) != 3 {
		return errors.New("conflicting legacy SSG hook field set")
	}
	return nil
}

func codexRemoveRanges(data []byte, ranges []codexManagedSpan) []byte {
	sort.Slice(ranges, func(i, j int) bool { return ranges[i].Start > ranges[j].Start })
	out := append([]byte(nil), data...)
	for _, span := range ranges {
		out = append(append([]byte(nil), out[:span.Start]...), out[span.End:]...)
	}
	return out
}

func codexRemoveExactLegacyTOML(path string, data []byte) ([]byte, codexLegacyTOMLRemoval, error) {
	removal := codexLegacyTOMLRemoval{}
	root, err := codexValidateTOML(path, data)
	if err != nil {
		return nil, removal, err
	}
	headers, err := codexTOMLHeaders(data)
	if err != nil {
		return nil, removal, err
	}
	ranges := []codexManagedSpan{}
	mcpExact, err := codexLegacyMCPExact(root)
	if err != nil {
		return nil, removal, err
	}
	if mcpExact {
		mcpRanges, mcpErr := codexLegacyMCPRanges(data, headers)
		if mcpErr != nil {
			return nil, removal, mcpErr
		}
		ranges = append(ranges, mcpRanges...)
		removal.MCP = true
	}
	hookRanges, hookCount, hookErr := codexLegacyHookRanges(data, headers)
	removal.Hooks = hookCount
	if hookErr != nil {
		return nil, removal, hookErr
	}
	ranges = append(ranges, hookRanges...)
	if len(ranges) == 0 {
		return append([]byte(nil), data...), removal, nil
	}
	out := codexRemoveRanges(data, ranges)
	if _, err := codexValidateTOML(path, out); err != nil {
		return nil, removal, fmt.Errorf("legacy migration produced invalid TOML: %w", err)
	}
	return out, removal, nil
}

func codexLegacyMCPRanges(data []byte, headers []codexTOMLHeader) ([]codexManagedSpan, error) {
	ranges := []codexManagedSpan{}
	for _, header := range headers {
		if codexPathHasPrefix(header.Path, []string{"mcp_servers", "ssg-governance"}) {
			raw := data[header.Start:header.End]
			if bytes.Contains(raw, []byte("#")) {
				return nil, errors.New("legacy SSG MCP block contains comments; refusing to guess ownership")
			}
			ranges = append(ranges, codexManagedSpan{Start: header.Start, End: header.End})
		}
	}
	if len(ranges) == 0 {
		return nil, errors.New("legacy SSG MCP value is not represented by removable table blocks")
	}
	return ranges, nil
}

func codexLegacyHookRanges(data []byte, headers []codexTOMLHeader) ([]codexManagedSpan, int, error) {
	ranges := []codexManagedSpan{}
	count := 0
	for _, header := range headers {
		if !header.Array || len(header.Path) != 1 || header.Path[0] != "hooks" {
			continue
		}
		matched, exact, blockErr := codexLegacyHookBlockExact(data[header.Start:header.End])
		if blockErr != nil {
			return nil, count, blockErr
		}
		if matched && exact {
			ownedEnd, endErr := codexLegacyTableOwnedEnd(data[header.Start:header.End])
			if endErr != nil {
				return nil, count, endErr
			}
			ranges = append(ranges, codexManagedSpan{Start: header.Start, End: header.Start + ownedEnd})
			count++
		}
	}
	return ranges, count, nil
}

func codexReadFileState(path string) (codexFileState, error) {
	return codexReadStrictState(path, "legacy Codex artifact")
}

func codexRejectDuplicateJSONKeys(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	walker := &codexJSONKeyWalker{decoder: decoder}
	if err := walker.walkValue(); err != nil {
		return err
	}
	if token, err := decoder.Token(); !errors.Is(err, io.EOF) {
		if err != nil {
			return err
		}
		return fmt.Errorf("unexpected trailing JSON token %v", token)
	}
	return nil
}

type codexJSONKeyWalker struct {
	decoder *json.Decoder
}

func (w *codexJSONKeyWalker) walkValue() error {
	token, err := w.decoder.Token()
	if err != nil {
		return err
	}
	delim, compound := token.(json.Delim)
	if !compound {
		return nil
	}
	switch delim {
	case '{':
		return w.walkObject()
	case '[':
		return w.walkArray()
	}
	return fmt.Errorf("unexpected JSON delimiter %q", delim)
}

func (w *codexJSONKeyWalker) walkObject() error {
	seen := map[string]struct{}{}
	for w.decoder.More() {
		rawKey, keyErr := w.decoder.Token()
		if keyErr != nil {
			return keyErr
		}
		key, ok := rawKey.(string)
		if !ok {
			return errors.New("JSON object key is not a string")
		}
		if _, duplicate := seen[key]; duplicate {
			return fmt.Errorf("duplicate JSON key %q", key)
		}
		seen[key] = struct{}{}
		if err := w.walkValue(); err != nil {
			return err
		}
	}
	return w.closeContainer('}', "malformed JSON object")
}

func (w *codexJSONKeyWalker) walkArray() error {
	for w.decoder.More() {
		if err := w.walkValue(); err != nil {
			return err
		}
	}
	return w.closeContainer(']', "malformed JSON array")
}

func (w *codexJSONKeyWalker) closeContainer(want rune, message string) error {
	closing, closeErr := w.decoder.Token()
	if closeErr != nil {
		return closeErr
	}
	if closing != json.Delim(want) {
		return errors.New(message)
	}
	return nil
}

func codexUnmarshalOwnershipJSON(data []byte, out any) error {
	if err := codexRejectDuplicateJSONKeys(data); err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}

func codexLegacyHooksJSONOwned(data []byte) (bool, bool, error) {
	var doc map[string]any
	if err := codexUnmarshalOwnershipJSON(data, &doc); err != nil {
		return false, false, err
	}
	if !codexJSONContainsSsgHook(doc) {
		return false, false, nil
	}
	if len(doc) != 1 {
		return true, false, nil
	}
	hooks, ok := doc["hooks"].(map[string]any)
	if !ok || len(hooks) == 0 {
		return true, false, nil
	}
	for event, raw := range hooks {
		if !codexLegacyHookEventOwned(event, raw) {
			return true, false, nil
		}
	}
	return true, true, nil
}

func codexJSONContainsSsgHook(value any) bool {
	switch typed := value.(type) {
	case string:
		return codexLooksLikeSsgCommand(typed) && strings.Contains(typed, "hook")
	case []any:
		for _, child := range typed {
			if codexJSONContainsSsgHook(child) {
				return true
			}
		}
	case map[string]any:
		for _, child := range typed {
			if codexJSONContainsSsgHook(child) {
				return true
			}
		}
	}
	return false
}

func codexLegacyHookEventFor(event string) *initClaudeHookEvent {
	for i := range initClaudeHookEvents {
		candidate := &initClaudeHookEvents[i]
		if candidate.EventKey == "SessionEnd" {
			continue
		}
		if event == candidate.EventKey {
			return candidate
		}
	}
	return nil
}

func codexLegacyHookEventOwned(event string, raw any) bool {
	hookEvent := codexLegacyHookEventFor(event)
	if hookEvent == nil {
		return false
	}
	entries, ok := raw.([]any)
	if !ok || len(entries) != 1 {
		return false
	}
	entry, ok := entries[0].(map[string]any)
	if !ok || !codexLegacyHookEntryShape(event, entry) {
		return false
	}
	inner, ok := entry["hooks"].([]any)
	if !ok || len(inner) != 1 {
		return false
	}
	hook, ok := inner[0].(map[string]any)
	if !ok {
		return false
	}
	return codexLegacyHookHandlerOwned(hook, *hookEvent)
}

func codexLegacyHookEntryShape(event string, entry map[string]any) bool {
	expectsMatcher := event == "PreToolUse" || event == "PostToolUse"
	expectedEntryKeys := 1
	if expectsMatcher {
		expectedEntryKeys++
		if matcher, ok := entry["matcher"].(string); !ok || matcher != "" {
			return false
		}
	} else if _, exists := entry["matcher"]; exists {
		return false
	}
	return len(entry) == expectedEntryKeys
}

func codexLegacyHookHandlerOwned(hook map[string]any, hookEvent initClaudeHookEvent) bool {
	if !codexLegacyHookKeysAllowed(hook) || !codexLegacyHookFieldsShape(hook) {
		return false
	}
	command, commandOK := hook["command"].(string)
	windowsCommand, windowsOK := hook["commandWindows"].(string)
	if !commandOK || !windowsOK {
		return false
	}
	if !codexLegacyHookCommandsExact(command, windowsCommand, hookEvent) {
		return false
	}
	return codexLegacyHookTimeoutOK(hook)
}

func codexLegacyHookKeysAllowed(hook map[string]any) bool {
	for key := range hook {
		if key != "type" && key != "command" && key != "commandWindows" && key != "statusMessage" && key != "timeout" {
			return false
		}
	}
	return true
}

func codexLegacyHookFieldsShape(hook map[string]any) bool {
	return len(hook) >= 4 && len(hook) <= 5 && hook["type"] == "command" && hook["statusMessage"] == "Checking SSG governance"
}

func codexLegacyHookCommandsExact(command, windowsCommand string, hookEvent initClaudeHookEvent) bool {
	for _, client := range []string{"codex", "codex-desktop"} {
		if command == codexHookCommandGo(client, hookEvent) && windowsCommand == codexHookCommandWindowsGo(client, hookEvent) {
			return true
		}
	}
	return false
}

func codexLegacyHookTimeoutOK(hook map[string]any) bool {
	timeout, exists := hook["timeout"]
	if !exists {
		return true
	}
	value, ok := timeout.(float64)
	return ok && value == 30
}

func codexLegacyProjectJSONOwned(data []byte) (bool, bool, error) {
	var doc map[string]any
	if err := codexUnmarshalOwnershipJSON(data, &doc); err != nil {
		return false, false, err
	}
	servers, _ := doc["mcpServers"].(map[string]any)
	raw, exists := servers["ssg-governance"]
	if !exists {
		return false, false, nil
	}
	server, ok := raw.(map[string]any)
	if !ok {
		return true, false, nil
	}
	return true, codexLegacyProjectServerOwned(doc, servers, server), nil
}

func codexLegacyProjectServerOwned(doc, servers, server map[string]any) bool {
	command, commandOK := server["command"].(string)
	rawArgs, argsOK := server["args"].([]any)
	args, stringsOK := codexStringArgs(rawArgs)
	if !commandOK || !argsOK || !stringsOK {
		return false
	}
	client, ok := codexLegacyProjectClient(server)
	if !ok {
		return false
	}
	if !codexLegacyProjectLaunchOwned(command, args, client) {
		return false
	}
	if !codexLegacyProjectKeysOwned(server) {
		return false
	}
	return len(doc) == 1 && len(servers) == 1
}

func codexLegacyProjectKeysOwned(server map[string]any) bool {
	for key := range server {
		if key != "command" && key != "args" && key != "env" {
			return false
		}
	}
	return true
}

func codexLegacyProjectClient(server map[string]any) (string, bool) {
	rawEnv, exists := server["env"]
	if !exists {
		return "", true
	}
	env, ok := rawEnv.(map[string]any)
	if !ok || len(env) != 1 {
		return "", false
	}
	client, ok := env["SSG_CLIENT"].(string)
	if !ok || !codexIsCodexClient(client) {
		return "", false
	}
	return client, true
}

func codexLegacyProjectLaunchOwned(command string, args []string, client string) bool {
	launchArgs, toolsArg, ok := codexLegacySplitToolsArg(args)
	if !ok {
		return false
	}
	if !codexLegacyProjectLaunchExact(command, launchArgs, client) {
		return false
	}
	return toolsArg == "" || codexLegacyToolsArgPinned(launchArgs, client)
}

func codexLegacySplitToolsArg(args []string) (launchArgs []string, toolsArg string, ok bool) {
	launchArgs = args
	if len(launchArgs) > 0 && strings.HasPrefix(launchArgs[len(launchArgs)-1], "--tools=") {
		toolsArg = launchArgs[len(launchArgs)-1]
		launchArgs = launchArgs[:len(launchArgs)-1]
		if strings.TrimPrefix(toolsArg, "--tools=") == "" {
			return nil, "", false
		}
	}
	return launchArgs, toolsArg, true
}

func codexLegacyProjectLaunchExact(command string, launchArgs []string, client string) bool {
	if client != "" {
		return codexLegacyLaunchExact(command, launchArgs, client, true)
	}
	launchExact := codexLegacyLaunchExact(command, launchArgs, "", false)
	for _, candidate := range []string{"codex", "codex-desktop"} {
		launchExact = launchExact || codexLegacyLaunchExact(command, launchArgs, candidate, true)
	}
	return launchExact
}

func codexLegacyToolsArgPinned(launchArgs []string, client string) bool {
	for _, candidate := range []string{"codex", "codex-desktop"} {
		if len(launchArgs) > 0 && launchArgs[len(launchArgs)-1] == "--client="+candidate && (client == "" || client == candidate) {
			return true
		}
	}
	return false
}

func codexLegacyWrapperInvocation(script string) (string, bool) {
	const prefix = `printf '{"tool":"bash","input":{"command":"%s"}}' "$ESCAPED" | `
	const suffix = ` hook eval`
	match := ""
	for _, line := range strings.Split(script, "\n") {
		if !strings.HasPrefix(line, prefix) || !strings.HasSuffix(line, suffix) {
			continue
		}
		if match != "" {
			return "", false
		}
		match = strings.TrimSuffix(strings.TrimPrefix(line, prefix), suffix)
	}
	return match, match != ""
}

func codexLegacyWrapperExact(data []byte) bool {
	actual := string(data)
	clients := []string{"claude-code", "antigravity", "gemini", "codex", "pi", "generic", "aider", "nemoclaw"}
	for _, client := range clients {
		expected := codexShellWrapperScript(client)
		if actual == expected {
			return true
		}
		actualInvocation, actualOK := codexLegacyWrapperInvocation(actual)
		expectedInvocation, expectedOK := codexLegacyWrapperInvocation(expected)
		if !actualOK || !expectedOK {
			continue
		}
		decoded := actualInvocation
		if actualInvocation != "ssg" {
			var ok bool
			decoded, ok = codexUnquoteManagedPosix(actualInvocation)
			if !ok || !codexLegacyAbsolutePath(decoded) || !codexLegacyDirectExecutable(codexLegacyPathBasename(decoded)) {
				continue
			}
		}
		actualLine := "| " + actualInvocation + " hook eval"
		expectedLine := "| " + expectedInvocation + " hook eval"
		if strings.Replace(actual, actualLine, expectedLine, 1) == expected {
			return true
		}
	}
	return false
}

func codexPrepareLegacyDeletion(path, kind string) (*codexFileMutation, error) {
	state, err := codexReadFileState(path)
	if err != nil || !state.Exists {
		return nil, err
	}
	var has, owned bool
	if kind == "hooks" {
		has, owned, err = codexLegacyHooksJSONOwned(state.Data)
	} else {
		has, owned, err = codexLegacyProjectJSONOwned(state.Data)
	}
	if err != nil {
		return nil, fmt.Errorf("malformed legacy Codex %s JSON %s: %w", kind, path, err)
	}
	if has && !owned {
		return nil, fmt.Errorf("legacy Codex %s JSON %s mixes SSG with foreign content; refusing a lossy migration", kind, path)
	}
	if !has {
		return nil, nil
	}
	return &codexFileMutation{Path: path, Before: state, After: codexFileState{Mode: state.Mode}}, nil
}

func codexPrepareWrapperDeletion() (*codexFileMutation, error) {
	path := filepath.Join(config.Home(), ".sigmashake", "hooks", "bin", "bash")
	state, err := codexReadFileState(path)
	if err != nil || !state.Exists {
		return nil, err
	}
	if !codexLegacyWrapperExact(state.Data) {
		return nil, fmt.Errorf("legacy shell wrapper path %s contains an unrecognized file; refusing to delete it", path)
	}
	return &codexFileMutation{Path: path, Before: state, After: codexFileState{Mode: state.Mode}}, nil
}

type codexWriteReceipt struct {
	Exists      bool
	Info        os.FileInfo
	BackupPath  string
	IdentityDev string
	IdentityIno string
	Mode        os.FileMode
	Links       uint64
	Size        int64
}

var codexBeforeAtomicMutation = func(string) {}
var codexAfterAtomicBeforeRead = func(string) {}

func codexTransactionSidePath(path, label string) (string, error) {
	f, err := os.CreateTemp(filepath.Dir(path), ".ssg-codex-"+label+"-*")
	if err != nil {
		return "", err
	}
	name := f.Name()
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return "", err
	}
	if err := os.Remove(name); err != nil {
		return "", err
	}
	return name, nil
}

func codexWriteStateWithReceipt(path string, state, expected codexFileState) (codexWriteReceipt, error) {
	if !state.Exists {
		return codexWriteDeletionReceipt(path, expected)
	}
	return codexWriteReplacementReceipt(path, state, expected)
}

func codexJournalRecordPrepared(path string, receipt codexWriteReceipt, tempPath string) error {
	if codexActiveJournal == nil {
		return nil
	}
	return codexActiveJournal.recordPrepared(path, receipt, tempPath)
}

func codexJournalRecordApplied(path string) error {
	if codexActiveJournal == nil {
		return nil
	}
	return codexActiveJournal.recordApplied(path)
}

func codexWriteDeletionReceipt(path string, expected codexFileState) (codexWriteReceipt, error) {
	if !expected.Exists {
		return codexWriteReceipt{Exists: false}, nil
	}
	parent, err := codexBindParent(path)
	if err != nil {
		return codexWriteReceipt{}, err
	}
	defer parent.Close()
	backupPath, err := codexTransactionSidePath(path, "removed")
	if err != nil {
		return codexWriteReceipt{}, err
	}
	if err := codexAssertBoundParentExpected(parent, path, expected); err != nil {
		return codexWriteReceipt{}, err
	}
	receipt := codexWriteReceipt{Exists: false, BackupPath: backupPath}
	if err := codexJournalRecordPrepared(path, receipt, ""); err != nil {
		return codexWriteReceipt{}, err
	}
	codexBeforeAtomicMutation(path)
	if err := codexAtomicMoveNoReplaceIn(parent, path, backupPath); err != nil {
		return codexWriteReceipt{}, err
	}
	if err := codexJournalRecordApplied(path); err != nil {
		return receipt, err
	}
	codexAfterAtomicBeforeRead(path)
	if err := codexRevalidateFileState(backupPath, expected); err != nil {
		return receipt, fmt.Errorf("captured unexpected deletion target; recovery retained at %s: %w", backupPath, err)
	}
	return receipt, nil
}

type codexReplaceTxn struct {
	tmpPath           string
	preparedInfo      os.FileInfo
	mutationAttempted bool
}

func (t *codexReplaceTxn) cleanup() {
	if t.mutationAttempted {
		return
	}
	current, statErr := os.Lstat(t.tmpPath)
	if statErr == nil && os.SameFile(t.preparedInfo, current) {
		_ = os.Remove(t.tmpPath)
	}
}

func (t *codexReplaceTxn) abort(tmp *os.File, err error) error {
	_ = tmp.Close()
	t.cleanup()
	return err
}

func codexNewReplaceTxn(path string, parent *os.File, expected codexFileState) (*codexReplaceTxn, *os.File, error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".ssg-codex-*")
	if err != nil {
		return nil, nil, err
	}
	tmpPath := tmp.Name()
	if err := codexAssertBoundParentExpected(parent, path, expected); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return nil, nil, err
	}
	preparedInfo, err := tmp.Stat()
	if err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return nil, nil, fmt.Errorf("stat prepared transaction file: %w", err)
	}
	return &codexReplaceTxn{tmpPath: tmpPath, preparedInfo: preparedInfo}, tmp, nil
}

func (t *codexReplaceTxn) fill(tmp *os.File, state codexFileState) (os.FileInfo, string, string, error) {
	if _, err := tmp.Write(state.Data); err != nil {
		return nil, "", "", t.abort(tmp, err)
	}
	if err := tmp.Chmod(codexSupportedModeBits(state.Mode)); err != nil {
		return nil, "", "", t.abort(tmp, err)
	}
	if err := tmp.Sync(); err != nil {
		return nil, "", "", t.abort(tmp, err)
	}
	committedInfo, err := tmp.Stat()
	if err != nil {
		return nil, "", "", t.abort(tmp, fmt.Errorf("stat prepared transaction target: %w", err))
	}
	identityDev, identityIno, err := codexStableFileIdentity(tmp, committedInfo)
	if err != nil {
		return nil, "", "", t.abort(tmp, fmt.Errorf("identify prepared transaction target: %w", err))
	}
	if err := tmp.Close(); err != nil {
		t.cleanup()
		return nil, "", "", err
	}
	return committedInfo, identityDev, identityIno, nil
}

func (t *codexReplaceTxn) backupPathFor(path string, expected codexFileState) (string, error) {
	if !expected.Exists {
		return "", nil
	}
	backupPath, err := codexTransactionSidePath(path, "replaced")
	if err != nil {
		t.cleanup()
		return "", err
	}
	return codexAtomicBackupPath(t.tmpPath, backupPath), nil
}

func (t *codexReplaceTxn) install(parent *os.File, path string, expected codexFileState, receipt codexWriteReceipt) (codexWriteReceipt, error) {
	if err := codexJournalRecordPrepared(path, receipt, t.tmpPath); err != nil {
		t.cleanup()
		return codexWriteReceipt{}, err
	}
	codexBeforeAtomicMutation(path)
	t.mutationAttempted = true
	if err := codexAtomicInstall(parent, t.tmpPath, path, receipt.BackupPath, expected.Exists); err != nil {
		t.cleanup()
		return codexWriteReceipt{}, fmt.Errorf("%w; transaction recovery artifact retained at %s", err, t.tmpPath)
	}
	if err := codexJournalRecordApplied(path); err != nil {
		return receipt, err
	}
	codexAfterAtomicBeforeRead(path)
	if expected.Exists {
		if err := codexRevalidateFileState(receipt.BackupPath, expected); err != nil {
			return receipt, fmt.Errorf("captured unexpected replacement target; recovery retained at %s: %w", receipt.BackupPath, err)
		}
	}
	return receipt, nil
}

func codexWriteReplacementReceipt(path string, state, expected codexFileState) (codexWriteReceipt, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return codexWriteReceipt{}, err
	}
	parent, err := codexBindParent(path)
	if err != nil {
		return codexWriteReceipt{}, err
	}
	defer parent.Close()
	txn, tmp, err := codexNewReplaceTxn(path, parent, expected)
	if err != nil {
		return codexWriteReceipt{}, err
	}
	committedInfo, identityDev, identityIno, err := txn.fill(tmp, state)
	if err != nil {
		return codexWriteReceipt{}, err
	}
	backupPath, err := txn.backupPathFor(path, expected)
	if err != nil {
		return codexWriteReceipt{}, err
	}
	receipt := codexWriteReceipt{
		Exists:      true,
		Info:        committedInfo,
		BackupPath:  backupPath,
		IdentityDev: identityDev,
		IdentityIno: identityIno,
		Mode:        committedInfo.Mode(),
		Links:       1,
		Size:        committedInfo.Size(),
	}
	return txn.install(parent, path, expected, receipt)
}

func codexWriteState(path string, state codexFileState) error {
	before, err := codexReadFileState(path)
	if err != nil {
		return err
	}
	receipt, err := codexWriteStateWithReceipt(path, state, before)
	_ = receipt
	return err
}

var codexApplyFileMutation = func(mutation codexFileMutation) (codexWriteReceipt, error) {
	return codexWriteStateWithReceipt(mutation.Path, mutation.After, mutation.Before)
}

var codexReadCommittedFileState = codexReadFileState

var codexReadRollbackFileState = codexReadFileState

func codexRevalidateFileState(path string, expected codexFileState) error {
	current, err := codexReadFileState(path)
	if err != nil {
		return err
	}
	if codexParentIdentityChanged(expected, current) {
		return errors.New("parent directory identity changed")
	}
	if current.Exists != expected.Exists {
		return fmt.Errorf("existence changed (prepared=%v current=%v)", expected.Exists, current.Exists)
	}
	if !expected.Exists {
		return nil
	}
	if !codexIdentityMatches(expected.Info, current.Info, expected.IdentityDev, expected.IdentityIno, current.IdentityDev, current.IdentityIno) {
		return errors.New("file identity changed")
	}
	if codexFileModeChanged(expected, current) {
		return fmt.Errorf("file type/mode changed (prepared=%v current=%v)", expected.FileMode, current.FileMode)
	}
	if current.Links != expected.Links {
		return fmt.Errorf("hard-link metadata changed (prepared=%d current=%d)", expected.Links, current.Links)
	}
	if !bytes.Equal(current.Data, expected.Data) {
		return errors.New("file bytes changed")
	}
	return nil
}

func codexParentIdentityChanged(expected, current codexFileState) bool {
	return expected.ParentInfo != nil && (current.ParentInfo == nil || !os.SameFile(expected.ParentInfo, current.ParentInfo))
}

func codexFileModeChanged(expected, current codexFileState) bool {
	return current.FileMode != expected.FileMode || current.Mode != expected.Mode
}

func codexStateMatchesDesired(actual, desired codexFileState) error {
	if actual.Exists != desired.Exists {
		return fmt.Errorf("existence=%v want %v", actual.Exists, desired.Exists)
	}
	if !desired.Exists {
		return nil
	}
	if actual.FileMode&os.ModeType != 0 || !actual.FileMode.IsRegular() {
		return fmt.Errorf("written artifact is not regular: %v", actual.FileMode)
	}
	actualMode := codexSupportedModeBits(actual.FileMode)
	desiredMode := codexSupportedModeBits(desired.Mode)
	if actualMode != desiredMode {
		return fmt.Errorf("mode=%v want %v", actualMode, desiredMode)
	}
	if actual.Links != 1 {
		return fmt.Errorf("link count=%d want 1", actual.Links)
	}
	if !bytes.Equal(actual.Data, desired.Data) {
		return errors.New("written bytes differ from prepared mutation")
	}
	return nil
}

func codexReceiptMatchesCommitted(receipt codexWriteReceipt, committed codexFileState) error {
	if receipt.Exists != committed.Exists {
		return fmt.Errorf("written identity existence=%v current=%v", receipt.Exists, committed.Exists)
	}
	if !receipt.Exists {
		return nil
	}
	if !codexIdentityMatches(receipt.Info, committed.Info, receipt.IdentityDev, receipt.IdentityIno, committed.IdentityDev, committed.IdentityIno) {
		return errors.New("committed path is not the file identity written by this transaction")
	}
	return nil
}

func codexIdentityMatches(expectedInfo, currentInfo os.FileInfo, expectedDev, expectedIno, currentDev, currentIno string) bool {
	if expectedInfo != nil && currentInfo != nil {
		return os.SameFile(expectedInfo, currentInfo)
	}
	if expectedDev != "" && expectedIno != "" {
		return expectedDev == currentDev && expectedIno == currentIno
	}
	return false
}

type codexAppliedMutationState struct {
	Mutation  codexFileMutation
	Committed codexFileState
	Receipt   codexWriteReceipt
}

var codexBeforeRollbackAtomic = func(string) {}

func codexRestoreRacedRollback(entry codexAppliedMutationState, quarantinePath string, raced codexFileState) error {
	if entry.Mutation.Before.Exists {
		recoveryPath, err := codexTransactionSidePath(entry.Mutation.Path, "rollback-original")
		if err != nil {
			return fmt.Errorf("rollback captured a concurrent target at %s; original remains live: %w", quarantinePath, err)
		}
		actualRecovery, err := codexAtomicRestoreBackup(entry.Mutation.Path, quarantinePath, recoveryPath, true)
		if err != nil {
			return fmt.Errorf("rollback captured a concurrent target at %s and could not restore it: %w", quarantinePath, err)
		}
		if err := codexRevalidateFileState(entry.Mutation.Path, raced); err != nil {
			return fmt.Errorf("concurrent target restoration could not be verified; original recovery retained at %s: %w", recoveryPath, err)
		}
		if err := codexRevalidateFileState(actualRecovery, entry.Mutation.Before); err != nil {
			return fmt.Errorf("original rollback recovery retained at %s but could not be verified: %w", recoveryPath, err)
		}
		return fmt.Errorf("concurrent target was restored; original rollback artifact retained at %s", recoveryPath)
	}
	if err := codexAtomicMoveNoReplace(quarantinePath, entry.Mutation.Path); err != nil {
		return fmt.Errorf("rollback captured concurrent target at %s and could not restore it: %w", quarantinePath, err)
	}
	if err := codexRevalidateFileState(entry.Mutation.Path, raced); err != nil {
		return fmt.Errorf("restored concurrent target could not be verified: %w", err)
	}
	return errors.New("concurrent target was restored; rollback was not applied")
}

func codexUndoUnverifiableRollback(entry codexAppliedMutationState, quarantinePath string, cause error) error {
	if entry.Mutation.Before.Exists {
		recoveryPath, err := codexTransactionSidePath(entry.Mutation.Path, "rollback-original")
		if err != nil {
			return fmt.Errorf("unverifiable concurrent target retained at %s and original remains live: %v; recovery path: %w", quarantinePath, cause, err)
		}
		actualRecovery, err := codexAtomicRestoreBackup(entry.Mutation.Path, quarantinePath, recoveryPath, true)
		if err != nil {
			return fmt.Errorf("unverifiable concurrent target retained at %s; original remains live: %v; reverse: %w", quarantinePath, cause, err)
		}
		if err := codexRevalidateFileState(actualRecovery, entry.Mutation.Before); err != nil {
			return fmt.Errorf("concurrent target was restored but original recovery at %s is unverifiable: %v; original: %w", recoveryPath, cause, err)
		}
		return fmt.Errorf("unverifiable concurrent target was restored; original rollback artifact retained at %s: %w", recoveryPath, cause)
	}
	if err := codexAtomicMoveNoReplace(quarantinePath, entry.Mutation.Path); err != nil {
		return fmt.Errorf("unverifiable concurrent target retained at %s: %v; restore: %w", quarantinePath, cause, err)
	}
	return fmt.Errorf("unverifiable concurrent target was restored; rollback was not applied: %w", cause)
}

func codexRollbackAppliedMutation(entry codexAppliedMutationState) error {
	parent, err := codexBindParent(entry.Mutation.Path)
	if err != nil {
		return err
	}
	defer parent.Close()
	if err := codexAssertBoundParentExpected(parent, entry.Mutation.Path, entry.Committed); err != nil {
		return err
	}
	if err := codexRevalidateFileState(entry.Mutation.Path, entry.Committed); err != nil {
		return fmt.Errorf("diverged before rollback and was not overwritten: %w", err)
	}
	codexBeforeRollbackAtomic(entry.Mutation.Path)
	quarantinePath, err := codexRollbackQuarantinePath(entry)
	if err != nil {
		return err
	}
	if err := codexJournalRecordRollbackPrepared(entry.Mutation.Path, quarantinePath); err != nil {
		return err
	}
	capturedPath, err := codexRollbackCapture(parent, entry, quarantinePath)
	if err != nil {
		return err
	}
	if capturedPath != "" {
		if err := codexRollbackCheckCaptured(entry, capturedPath); err != nil {
			return err
		}
	}
	if err := codexRollbackVerifyRestored(entry); err != nil {
		return err
	}
	return codexJournalRecordRolledBack(entry.Mutation.Path)
}

func codexRollbackQuarantinePath(entry codexAppliedMutationState) (string, error) {
	if !entry.Mutation.After.Exists {
		return "", nil
	}
	return codexTransactionSidePath(entry.Mutation.Path, "rollback")
}

func codexJournalRecordRollbackPrepared(path, quarantinePath string) error {
	if codexActiveJournal == nil {
		return nil
	}
	return codexActiveJournal.recordRollbackPrepared(path, quarantinePath)
}

func codexJournalRecordRolledBack(path string) error {
	if codexActiveJournal == nil {
		return nil
	}
	if err := codexActiveJournal.recordRolledBack(path); err != nil {
		return fmt.Errorf("rollback completed but journal update failed: %w", err)
	}
	return nil
}

func codexRollbackCapture(parent *os.File, entry codexAppliedMutationState, quarantinePath string) (string, error) {
	if !entry.Mutation.Before.Exists {
		if err := codexAtomicMoveNoReplaceIn(parent, entry.Mutation.Path, quarantinePath); err != nil {
			return "", err
		}
		return quarantinePath, nil
	}
	if entry.Receipt.BackupPath == "" {
		return "", errors.New("rollback backup is missing")
	}
	return codexAtomicRestoreBackupIn(
		parent,
		entry.Mutation.Path,
		entry.Receipt.BackupPath,
		quarantinePath,
		entry.Mutation.After.Exists,
	)
}

func codexRollbackCheckCaptured(entry codexAppliedMutationState, capturedPath string) error {
	captured, captureErr := codexReadFileState(capturedPath)
	if captureErr != nil {
		return codexUndoUnverifiableRollback(entry, capturedPath, captureErr)
	}
	if err := codexRevalidateFileState(capturedPath, entry.Committed); err != nil {
		return codexRestoreRacedRollback(entry, capturedPath, captured)
	}
	return nil
}

func codexRollbackVerifyRestored(entry codexAppliedMutationState) error {
	restored, err := codexReadRollbackFileState(entry.Mutation.Path)
	if err != nil {
		return fmt.Errorf("rollback verification read failed: %w", err)
	}
	if err := codexStateMatchesDesired(restored, entry.Mutation.Before); err != nil {
		return fmt.Errorf("rollback verification state failed: %w", err)
	}
	if entry.Mutation.Before.Exists {
		if err := codexRevalidateFileState(entry.Mutation.Path, entry.Mutation.Before); err != nil {
			return fmt.Errorf("rollback verification identity failed: %w", err)
		}
	}
	return nil
}

func codexMutationFailure(path string, cause error, applied []codexAppliedMutationState) error {
	if len(applied) == 0 {
		return fmt.Errorf("write %s: %w", path, cause)
	}
	rollbackErrors := []string{}
	for i := len(applied) - 1; i >= 0; i-- {
		entry := applied[i]
		if err := codexRollbackAppliedMutation(entry); err != nil {
			rollbackErrors = append(rollbackErrors, fmt.Sprintf("%s: %v", entry.Mutation.Path, err))
		}
	}
	if len(rollbackErrors) > 0 {
		return fmt.Errorf("write %s: %w; rollback errors: %s", path, cause, strings.Join(rollbackErrors, "; "))
	}
	return fmt.Errorf("write %s: %w (applied changes rolled back)", path, cause)
}

func codexPostWriteReadFailure(mutation codexFileMutation, receipt codexWriteReceipt, cause error, applied []codexAppliedMutationState) error {
	committed, recoveryErr := codexReadFileState(mutation.Path)
	if recoveryErr != nil {
		return codexMutationFailure(mutation.Path, fmt.Errorf("%w; current mutation could not be verified for rollback and was not overwritten: %v", cause, recoveryErr), applied)
	}
	if identityErr := codexReceiptMatchesCommitted(receipt, committed); identityErr != nil {
		return codexMutationFailure(mutation.Path, fmt.Errorf("%w; current mutation has a foreign post-write identity and was not overwritten: %v", cause, identityErr), applied)
	}
	if matchErr := codexStateMatchesDesired(committed, mutation.After); matchErr != nil {
		return codexMutationFailure(mutation.Path, fmt.Errorf("%w; current mutation diverged after write and was not overwritten: %v", cause, matchErr), applied)
	}
	applied = append(applied, codexAppliedMutationState{Mutation: mutation, Committed: committed, Receipt: receipt})
	return codexMutationFailure(mutation.Path, cause, applied)
}

func codexActionablePreflightError(path string, cause error) error {
	return fmt.Errorf("ssg could not access %s: %w — check that this path exists, is writable (not on a read-only mount, correct file/directory ownership and permissions), and has free disk space, then re-run `ssg init`; to use a different Codex config location, set CODEX_HOME to a writable directory", path, cause)
}

func codexCommitMutations(mutations []codexFileMutation) (resultErr error) {
	effective := codexEffectiveMutations(mutations)
	if len(effective) == 0 {
		return nil
	}
	lock, err := codexAcquireTransactionLock()
	if err != nil {
		return codexActionablePreflightError(codexTransactionLockPath(), err)
	}
	defer func() {
		codexActiveJournal = nil
		if releaseErr := codexReleaseTransactionLock(lock); releaseErr != nil && resultErr == nil {
			resultErr = fmt.Errorf("Codex config committed but transaction lock cleanup failed: %w", releaseErr)
		}
	}()
	if err := codexRecoverTransactionJournal(); err != nil {
		return err
	}
	controller, err := codexCreateTransactionJournal(effective)
	if err != nil {
		return err
	}
	codexActiveJournal = controller
	applied := []codexAppliedMutationState{}
	for _, mutation := range effective {
		entry, err := codexCommitOneMutation(controller, mutation, applied)
		if err != nil {
			return err
		}
		applied = append(applied, entry)
	}
	return codexCommitFinalize(controller, applied)
}

func codexEffectiveMutations(mutations []codexFileMutation) []codexFileMutation {
	effective := make([]codexFileMutation, 0, len(mutations))
	for _, mutation := range mutations {
		if mutation.Before.Exists == mutation.After.Exists && bytes.Equal(mutation.Before.Data, mutation.After.Data) && codexSupportedModeBits(mutation.Before.Mode) == codexSupportedModeBits(mutation.After.Mode) {
			continue
		}
		effective = append(effective, mutation)
	}
	return effective
}

func codexCommitOneMutation(controller *codexJournalController, mutation codexFileMutation, applied []codexAppliedMutationState) (codexAppliedMutationState, error) {
	if err := codexRevalidateFileState(mutation.Path, mutation.Before); err != nil {
		return codexAppliedMutationState{}, codexMutationFailure(mutation.Path, fmt.Errorf("prepared file diverged before commit: %w", err), applied)
	}
	receipt, err := codexApplyFileMutation(mutation)
	if err != nil {
		if receipt.Exists || receipt.BackupPath != "" {
			return codexAppliedMutationState{}, codexPostWriteReadFailure(mutation, receipt, err, applied)
		}
		return codexAppliedMutationState{}, codexMutationFailure(mutation.Path, err, applied)
	}
	if err := codexCommitRecordJournal(controller, mutation, receipt, applied); err != nil {
		return codexAppliedMutationState{}, err
	}
	committed, err := codexReadCommittedFileState(mutation.Path)
	if err != nil {
		return codexAppliedMutationState{}, codexPostWriteReadFailure(mutation, receipt, fmt.Errorf("write succeeded but its committed state could not be verified: %w", err), applied)
	}
	if err := codexReceiptMatchesCommitted(receipt, committed); err != nil {
		return codexAppliedMutationState{}, codexMutationFailure(mutation.Path, fmt.Errorf("committed path has a foreign post-write identity and was not overwritten: %w", err), applied)
	}
	if err := codexStateMatchesDesired(committed, mutation.After); err != nil {
		return codexAppliedMutationState{}, codexMutationFailure(mutation.Path, fmt.Errorf("committed state differs from prepared mutation and was not overwritten: %w", err), applied)
	}
	return codexAppliedMutationState{Mutation: mutation, Committed: committed, Receipt: receipt}, nil
}

func codexCommitRecordJournal(controller *codexJournalController, mutation codexFileMutation, receipt codexWriteReceipt, applied []codexAppliedMutationState) error {
	journalEntry, journalErr := controller.entry(mutation.Path)
	if journalErr != nil {
		return codexMutationFailure(mutation.Path, journalErr, applied)
	}
	if journalEntry.Stage == "pending" {
		if err := controller.recordPrepared(mutation.Path, receipt, ""); err != nil {
			return codexPostWriteReadFailure(mutation, receipt, err, applied)
		}
		if err := controller.recordApplied(mutation.Path); err != nil {
			return codexPostWriteReadFailure(mutation, receipt, err, applied)
		}
	}
	return nil
}

func codexCommitFinalize(controller *codexJournalController, applied []codexAppliedMutationState) error {
	controller.journal.Phase = "committed"
	if err := controller.persist(); err != nil {
		controller.journal.Phase = "applying"
		return codexMutationFailure("transaction journal", err, applied)
	}
	for _, entry := range applied {
		if entry.Receipt.BackupPath == "" {
			continue
		}
		if err := codexRevalidateFileState(entry.Receipt.BackupPath, entry.Mutation.Before); err != nil {
			return fmt.Errorf("committed recovery artifact %s diverged: %v", entry.Receipt.BackupPath, err)
		}
	}
	if err := codexFinishTransactionJournal(); err != nil {
		return fmt.Errorf("Codex config committed but journal cleanup failed: %w", err)
	}
	return nil
}

func codexMutationForTOML(file codexTOMLFile, data []byte) (codexFileMutation, error) {
	if _, err := codexValidateTOML(file.Path, data); err != nil {
		return codexFileMutation{}, err
	}
	return codexFileMutation{
		Path:   file.Path,
		Before: codexFileState{Exists: file.Exists, Data: file.Data, Mode: file.Mode, FileMode: file.FileMode, Info: file.Info, Links: file.Links, IdentityDev: file.IdentityDev, IdentityIno: file.IdentityIno, ParentInfo: file.ParentInfo},
		After:  codexFileState{Exists: true, Data: data, Mode: file.Mode},
	}, nil
}

func codexValidateManagedLayerPlacement(global, project codexTOMLFile, sharedConfig bool) error {
	if sharedConfig {
		return nil
	}
	if global.Project.Found {
		return fmt.Errorf("project-managed SSG span is in the global Codex config %s; refusing wrong-layer mutation", global.Path)
	}
	if project.Global.Found {
		return fmt.Errorf("global-managed SSG span is in the project Codex config %s; refusing wrong-layer mutation", project.Path)
	}
	return nil
}

func codexPreflightNativeInstall(projectDir, client string) error {
	migrate, err := codexPreflightPrerequisites(projectDir, client)
	if err != nil {
		return err
	}
	layers, err := codexLoadNativeLayers(projectDir)
	if err != nil {
		return err
	}
	if err := codexPreflightMigration(layers, migrate); err != nil {
		return err
	}
	return codexPreflightLegacyDeletions(projectDir)
}

type codexConfigLayers struct {
	globalPath  string
	projectPath string
	shared      bool
	global      codexTOMLFile
	project     codexTOMLFile
}

func codexLoadConfigLayers(projectDir string) (layers codexConfigLayers, hardLinked bool, err error) {
	globalPath, err := codexCanonicalConfigPath(codexConfigTomlPath())
	if err != nil {
		return layers, false, err
	}
	projectPath, err := codexCanonicalConfigPath(codexProjectConfigTomlPath(projectDir))
	if err != nil {
		return layers, false, err
	}
	layers = codexConfigLayers{globalPath: globalPath, projectPath: projectPath}
	layers.shared = codexConfigPathsAlias(globalPath, projectPath)
	if !layers.shared {
		sameFile, sameFileErr := codexExistingConfigsSameFile(globalPath, projectPath)
		if sameFileErr != nil {
			return layers, false, sameFileErr
		}
		if sameFile {
			return layers, true, nil
		}
	}
	layers.global, err = codexReadTOMLFile(globalPath)
	if err != nil {
		return layers, false, err
	}
	layers.project = layers.global
	if !layers.shared {
		layers.project, err = codexReadTOMLFile(projectPath)
		if err != nil {
			return layers, false, err
		}
	}
	return layers, false, nil
}

func codexLoadNativeLayers(projectDir string) (codexConfigLayers, error) {
	layers, hardLinked, err := codexLoadConfigLayers(projectDir)
	if err != nil {
		return layers, err
	}
	if hardLinked {
		return layers, fmt.Errorf("refusing hard-linked global and project Codex configs %s and %s", layers.globalPath, layers.projectPath)
	}
	if err := codexValidateManagedLayerPlacement(layers.global, layers.project, layers.shared); err != nil {
		return layers, err
	}
	return layers, nil
}

func codexLayerGlobalRanges(layers codexConfigLayers) []codexManagedSpan {
	ranges := []codexManagedSpan{}
	if layers.global.Global.Found {
		ranges = append(ranges, layers.global.Global)
	}
	if layers.shared && layers.global.Project.Found {
		ranges = append(ranges, layers.global.Project)
	}
	return ranges
}

func codexPreflightPrerequisites(projectDir, client string) ([]string, error) {
	if err := codexRecoverInterruptedTransaction(); err != nil {
		return nil, codexActionablePreflightError(codexTransactionLockPath(), err)
	}
	if !codexIsCodexClient(client) {
		return nil, fmt.Errorf("unsupported Codex client %q", client)
	}
	if _, err := codexPreHealLegacyTOML(projectDir); err != nil {
		return nil, err
	}
	migrate, err := codexCheckEnabledPluginConflict()
	if err != nil {
		return nil, err
	}
	if _, err := resolveSsgCommandSpecGo(client); err != nil {
		return nil, err
	}
	return migrate, nil
}

func codexPreflightMigration(layers codexConfigLayers, migrate []string) error {
	global, project := layers.global, layers.project
	for _, id := range migrate {
		if _, err := codexDisablePluginTOML(global.Data, id); err != nil {
			return codexPluginMigrationError(id, err)
		}
	}
	if _, _, err := codexRemoveExactLegacyTOML(global.Path, codexRemoveRanges(global.Data, codexLayerGlobalRanges(layers))); err != nil {
		return fmt.Errorf("migrate %s: %w", global.Path, err)
	}
	if !layers.shared {
		if _, _, err := codexRemoveExactLegacyTOML(project.Path, codexRemoveSpan(project.Data, project.Project)); err != nil {
			return fmt.Errorf("migrate %s: %w", project.Path, err)
		}
	}
	return nil
}

func codexPreflightLegacyDeletions(projectDir string) error {
	if _, err := codexPrepareLegacyDeletion(filepath.Join(codexHomeDir(), "hooks.json"), "hooks"); err != nil {
		return err
	}
	if _, err := codexPrepareLegacyDeletion(filepath.Join(projectDir, ".codex", "mcp.json"), "mcp"); err != nil {
		return err
	}
	if _, err := codexPrepareWrapperDeletion(); err != nil {
		return err
	}
	return nil
}

func codexPreHealLegacyTOML(projectDir string) (int, error) {
	layers, hardLinked, err := codexLoadConfigLayers(projectDir)
	if err != nil {
		return 0, err
	}
	if hardLinked || codexLayersHaveManagedSpan(layers) {
		return 0, nil
	}

	removedTotal := 0
	mutations := []codexFileMutation{}
	files := []codexTOMLFile{layers.global}
	if !layers.shared {
		files = append(files, layers.project)
	}
	for _, file := range files {
		mutation, removed, err := codexPreHealFile(file)
		if err != nil {
			return 0, err
		}
		if mutation != nil {
			mutations = append(mutations, *mutation)
			removedTotal += removed
		}
	}
	if err := codexCommitMutations(mutations); err != nil {
		return 0, err
	}
	return removedTotal, nil
}

func codexLayersHaveManagedSpan(layers codexConfigLayers) bool {
	global, project := layers.global, layers.project
	return global.Global.Found || global.Project.Found || (!layers.shared && (project.Global.Found || project.Project.Found))
}

func codexPreHealFile(file codexTOMLFile) (*codexFileMutation, int, error) {
	next, removed, err := codexRemoveExactLegacyTOML(file.Path, file.Data)
	if err != nil {
		return nil, 0, fmt.Errorf("migrate %s: %w", file.Path, err)
	}
	if removed.Count() == 0 {
		return nil, 0, nil
	}
	mutation, err := codexMutationForTOMLPtr(file, next)
	if err != nil {
		return nil, 0, err
	}
	return mutation, removed.Count(), nil
}

func codexMutationForTOMLPtr(file codexTOMLFile, data []byte) (*codexFileMutation, error) {
	mutation, err := codexMutationForTOML(file, data)
	if err != nil {
		return nil, err
	}
	return &mutation, nil
}

func codexInstallNativeTOML(projectDir, client string, enabled map[string]bool, mcpEnabled bool, mcpToolGroups []string) (codexNativeInstallResult, error) {
	result := codexNativeInstallResult{}
	plan, err := codexInstallPrerequisites(&result, projectDir, client, enabled, mcpEnabled, mcpToolGroups)
	if err != nil {
		return result, err
	}
	layers, err := codexLoadNativeLayers(projectDir)
	if err != nil {
		return result, err
	}
	mutations, err := codexInstallBuildMutations(&result, layers, plan)
	if err != nil {
		return result, err
	}
	mutations, err = codexInstallAppendLegacyDeletions(&result, projectDir, mutations)
	if err != nil {
		return result, err
	}
	if err := codexCommitMutations(mutations); err != nil {
		return result, err
	}
	result.GlobalPath = layers.global.Path
	if mcpEnabled && !layers.shared {
		result.ProjectPath = layers.project.Path
	}
	result.HookCount = len(plan.events)
	return result, nil
}

type codexInstallPlan struct {
	client        string
	spec          ssgCommandSpec
	events        []initClaudeHookEvent
	migrate       []string
	mcpEnabled    bool
	mcpToolGroups []string
}

func codexInstallPrerequisites(result *codexNativeInstallResult, projectDir, client string, enabled map[string]bool, mcpEnabled bool, mcpToolGroups []string) (codexInstallPlan, error) {
	if err := codexRecoverInterruptedTransaction(); err != nil {
		return codexInstallPlan{}, err
	}
	earlyLegacyRemoved, err := codexPreHealLegacyTOML(projectDir)
	if err != nil {
		return codexInstallPlan{}, err
	}
	result.LegacyRemoved = earlyLegacyRemoved
	migrate, err := codexCheckEnabledPluginConflict()
	if err != nil {
		return codexInstallPlan{}, err
	}
	spec, err := resolveSsgCommandSpecGo(client)
	if err != nil {
		return codexInstallPlan{}, err
	}
	spec = initApplyMcpToolGroups(spec, mcpToolGroups)
	return codexInstallPlan{
		client:        client,
		spec:          spec,
		events:        codexNativeHookEvents(enabled),
		migrate:       migrate,
		mcpEnabled:    mcpEnabled,
		mcpToolGroups: mcpToolGroups,
	}, nil
}

func codexInstallBuildMutations(result *codexNativeInstallResult, layers codexConfigLayers, plan codexInstallPlan) ([]codexFileMutation, error) {
	globalMutation, err := codexInstallGlobalMutation(result, layers, plan)
	if err != nil {
		return nil, err
	}
	mutations := []codexFileMutation{globalMutation}
	if layers.shared {
		return mutations, nil
	}
	projectMutation, err := codexInstallProjectMutation(result, layers.project, plan)
	if err != nil {
		return nil, err
	}
	if projectMutation != nil {
		mutations = append(mutations, *projectMutation)
	}
	return mutations, nil
}

func codexInstallGlobalMutation(result *codexNativeInstallResult, layers codexConfigLayers, plan codexInstallPlan) (codexFileMutation, error) {
	global := layers.global
	globalBase := codexRemoveRanges(global.Data, codexLayerGlobalRanges(layers))
	globalBase, removed, err := codexRemoveExactLegacyTOML(global.Path, globalBase)
	if err != nil {
		return codexFileMutation{}, fmt.Errorf("migrate %s: %w", global.Path, err)
	}
	result.LegacyRemoved += removed.Count()
	for _, id := range plan.migrate {
		globalBase, err = codexDisablePluginTOML(globalBase, id)
		if err != nil {
			return codexFileMutation{}, codexPluginMigrationError(id, err)
		}
		result.PluginsDisabled = append(result.PluginsDisabled, id)
	}
	globalRoot, err := codexValidateTOML(global.Path, globalBase)
	if err != nil {
		return codexFileMutation{}, err
	}
	result.HooksFeatureOff = codexHooksFeatureOff(globalRoot)
	globalNext := codexAppendSpan(globalBase, codexRenderGlobalSpan(plan.spec.Command, plan.client, plan.events, plan.mcpEnabled, plan.spec), global.Newline)
	return codexMutationForTOML(global, globalNext)
}

func codexInstallProjectMutation(result *codexNativeInstallResult, project codexTOMLFile, plan codexInstallPlan) (*codexFileMutation, error) {
	projectBase := codexRemoveSpan(project.Data, project.Project)
	projectBase, projectLegacyRemoved, projectErr := codexRemoveExactLegacyTOML(project.Path, projectBase)
	if projectErr != nil {
		return nil, fmt.Errorf("migrate %s: %w", project.Path, projectErr)
	}
	result.LegacyRemoved += projectLegacyRemoved.Count()
	if plan.mcpEnabled {
		projectSpec := initApplyMcpToolGroups(ssgCommandSpec{Command: "ssg", Args: []string{"mcp-server", "--client=" + plan.client}, Env: map[string]string{"SSG_CLIENT": plan.client}}, plan.mcpToolGroups)
		projectNext := codexAppendSpan(projectBase, codexRenderProjectSpan(projectSpec), project.Newline)
		return codexMutationForTOMLPtr(project, projectNext)
	}
	if project.Project.Found || projectLegacyRemoved.Count() > 0 {
		return codexMutationForTOMLPtr(project, projectBase)
	}
	return nil, nil
}

func codexInstallAppendLegacyDeletions(result *codexNativeInstallResult, projectDir string, mutations []codexFileMutation) ([]codexFileMutation, error) {
	prepares := []func() (*codexFileMutation, error){
		func() (*codexFileMutation, error) {
			return codexPrepareLegacyDeletion(filepath.Join(codexHomeDir(), "hooks.json"), "hooks")
		},
		func() (*codexFileMutation, error) {
			return codexPrepareLegacyDeletion(filepath.Join(projectDir, ".codex", "mcp.json"), "mcp")
		},
		codexPrepareWrapperDeletion,
	}
	for _, prepare := range prepares {
		mutation, err := prepare()
		if err != nil {
			return mutations, err
		}
		if mutation != nil {
			mutations = append(mutations, *mutation)
			result.LegacyRemoved++
		}
	}
	return mutations, nil
}

func codexUninstallNativeTOML(projectDir string) (codexNativeUninstallResult, error) {
	result := codexNativeUninstallResult{}
	if err := codexRecoverInterruptedTransaction(); err != nil {
		return result, err
	}
	layers, err := codexLoadNativeLayers(projectDir)
	if err != nil {
		return result, err
	}
	mutations, err := codexUninstallLayerMutations(&result, layers)
	if err != nil {
		return result, err
	}
	mutations, err = codexUninstallAppendLegacyDeletions(&result, projectDir, mutations)
	if err != nil {
		return result, err
	}
	if err := codexCommitMutations(mutations); err != nil {
		return result, err
	}
	return result, nil
}

func codexUninstallOwnedGlobal(result *codexNativeUninstallResult, global codexTOMLFile, ranges []codexManagedSpan) []codexManagedSpan {
	if !global.Global.Found {
		return ranges
	}
	owned := global.Data[global.Global.Start:global.Global.End]
	result.HooksRemoved = bytes.Count(owned, []byte("[[hooks.")) / 2
	result.MCPRemoved = bytes.Contains(owned, []byte("[mcp_servers.ssg-governance]"))
	ranges = append(ranges, global.Global)
	result.GlobalRemoved = true
	return ranges
}

func codexUninstallLayerMutations(result *codexNativeUninstallResult, layers codexConfigLayers) ([]codexFileMutation, error) {
	mutations := []codexFileMutation{}
	globalRanges := codexUninstallOwnedGlobal(result, layers.global, []codexManagedSpan{})
	if layers.shared && layers.global.Project.Found {
		globalRanges = append(globalRanges, layers.global.Project)
		result.ProjectRemoved = true
		result.MCPRemoved = true
	}
	mutation, err := codexUninstallLayer(result, layers.global, globalRanges, &result.GlobalRemoved)
	if err != nil {
		return nil, err
	}
	if mutation != nil {
		mutations = append(mutations, *mutation)
	}
	if layers.shared {
		return mutations, nil
	}

	projectRanges := []codexManagedSpan{}
	if layers.project.Project.Found {
		projectRanges = append(projectRanges, layers.project.Project)
		result.ProjectRemoved = true
		result.MCPRemoved = true
	}
	mutation, err = codexUninstallLayer(result, layers.project, projectRanges, &result.ProjectRemoved)
	if err != nil {
		return nil, err
	}
	if mutation != nil {
		mutations = append(mutations, *mutation)
	}
	return mutations, nil
}

func codexUninstallLayer(result *codexNativeUninstallResult, file codexTOMLFile, ranges []codexManagedSpan, removedFlag *bool) (*codexFileMutation, error) {
	next := codexRemoveRanges(file.Data, ranges)
	next, legacy, err := codexRemoveExactLegacyTOML(file.Path, next)
	if err != nil {
		return nil, fmt.Errorf("remove legacy entries from %s: %w", file.Path, err)
	}
	result.HooksRemoved += legacy.Hooks
	result.MCPRemoved = result.MCPRemoved || legacy.MCP
	if legacy.Count() > 0 {
		*removedFlag = true
	}
	if len(ranges) == 0 && legacy.Count() == 0 {
		return nil, nil
	}
	return codexMutationForTOMLPtr(file, next)
}

func codexUninstallAppendLegacyDeletions(result *codexNativeUninstallResult, projectDir string, mutations []codexFileMutation) ([]codexFileMutation, error) {
	legacyHooks, err := codexPrepareLegacyDeletion(filepath.Join(codexHomeDir(), "hooks.json"), "hooks")
	if err != nil {
		return mutations, err
	}
	if legacyHooks != nil {
		mutations = append(mutations, *legacyHooks)
	}
	legacyMCP, err := codexPrepareLegacyDeletion(filepath.Join(projectDir, ".codex", "mcp.json"), "mcp")
	if err != nil {
		return mutations, err
	}
	if legacyMCP != nil {
		mutations = append(mutations, *legacyMCP)
		result.MCPRemoved = true
	}
	wrapper, err := codexPrepareWrapperDeletion()
	if err != nil {
		return mutations, err
	}
	if wrapper != nil {
		mutations = append(mutations, *wrapper)
	}
	return mutations, nil
}
