package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/devkit"
)

const (
	devkitCodexBegin = "# BEGIN ssg-devkit"
	devkitCodexEnd   = "# END ssg-devkit"
)

const (
	devkitHostAdded   = "added"
	devkitHostUpdated = "updated"
	devkitHostPresent = "present"
	devkitHostSkipped = "skipped"
	devkitHostFailed  = "failed"
)

var devkitServerName = lazyRe(`^[A-Za-z0-9_-]+$`)

type devkitHostOutcome struct {
	Host   string
	Path   string
	Status string
	Note   string
}

type devkitHostTarget struct {
	path  string
	write func(path string, srv devkit.MCPServer) (status string, err error)
}

func devkitHostTargets(host string) []devkitHostTarget {
	switch host {
	case "codex", "codex-desktop":
		return []devkitHostTarget{{codexConfigTomlPath(), devkitWireCodex}}
	case "cursor":
		return []devkitHostTarget{{filepath.Join(config.Home(), ".cursor", "mcp.json"), devkitWireJSON}}
	case "antigravity":
		return []devkitHostTarget{{antigravityUnifiedMcpConfigPath(), devkitWireJSON}}
	case "pi":
		return []devkitHostTarget{
			{piAgentMcpConfigPath(), devkitWireJSON},
			{piMcpConfigPath(), devkitWireJSON},
		}
	case "opencode":
		return []devkitHostTarget{{opencodeGlobalConfigPath(), devkitWireOpenCode}}
	}
	return nil
}

func devkitMCPReady(rs []devkit.Result) bool {
	for _, r := range rs {
		if r.ID == devkit.IDPlaywrightMCP {
			return r.Status == devkit.StatusOK || r.Status == devkit.StatusInstalled || r.Status == devkit.StatusExternal
		}
	}
	return false
}

func devkitWireHosts(w io.Writer, opts devkit.Options, rs []devkit.Result) []devkitHostOutcome {
	if !opts.InstallAllowed || !devkitMCPReady(rs) {
		return nil
	}
	hosts := initReadAgentHosts()
	if len(hosts) == 0 {
		return nil
	}
	srv, err := devkit.PlaywrightMCPServer(opts)
	if err != nil {
		fmt.Fprintf(w, "devkit: could not build the playwright MCP entry: %v%s\n", err, devkitNextStep)
		return nil
	}
	if err := devkitCheckServer(srv); err != nil {
		fmt.Fprintf(w, "devkit: the playwright MCP entry is not safe to write: %v%s\n", err, devkitNextStep)
		return nil
	}
	var out []devkitHostOutcome
	seen := map[string]bool{}
	for _, h := range hosts {
		for _, t := range devkitHostTargets(h.ID) {
			if seen[t.path] {
				continue
			}
			seen[t.path] = true
			o := devkitHostOutcome{Host: h.ID, Path: t.path}
			st, err := t.write(t.path, srv)
			o.Status = st
			if err != nil {
				o.Status, o.Note = devkitHostFailed, err.Error()
			}
			out = append(out, o)
			devkitPrintHostOutcome(w, srv.Name, o)
		}
	}
	return out
}

func devkitPrintHostOutcome(w io.Writer, name string, o devkitHostOutcome) {
	switch o.Status {
	case devkitHostAdded:
		fmt.Fprintf(w, "devkit: %s: added the %s MCP server to %s\n", o.Host, name, o.Path)
	case devkitHostUpdated:
		fmt.Fprintf(w, "devkit: %s: updated the %s MCP server in %s\n", o.Host, name, o.Path)
	case devkitHostPresent:
		fmt.Fprintf(w, "devkit: %s: the %s MCP server is already set in %s\n", o.Host, name, o.Path)
	case devkitHostSkipped:
		fmt.Fprintf(w, "devkit: %s: kept your own %s entry in %s\n", o.Host, name, o.Path)
	default:
		fmt.Fprintf(w, "devkit: %s: could not add the %s MCP server to %s: %s%s\n", o.Host, name, o.Path, o.Note, devkitNextStep)
	}
}

func devkitCheckServer(srv devkit.MCPServer) error {
	if !devkitServerName().MatchString(srv.Name) {
		return fmt.Errorf("bad server name %q", srv.Name)
	}
	if srv.Command == "" {
		return fmt.Errorf("the command is empty")
	}
	for _, s := range append([]string{srv.Command}, srv.Args...) {
		if strings.ContainsAny(s, "\x00\r\n") {
			return fmt.Errorf("a value has a control character")
		}
	}
	return nil
}

func devkitEntryArgv(cur any) []string {
	v, ok := cur.(map[string]any)
	if !ok {
		return nil
	}
	if c, isStr := v["command"].(string); isStr {
		return append([]string{c}, devkitAnyStrings(v["args"])...)
	}
	return devkitAnyStrings(v["command"])
}

func devkitAnyStrings(v any) []string {
	raw, _ := v.([]any)
	var out []string
	for _, a := range raw {
		s, _ := a.(string)
		//goperf:ignore GP003 nil result is kept for empty input; capacity would make it non-nil
		out = append(out, s)
	}
	return out
}

func devkitSameEntry(cur any, srv devkit.MCPServer) bool {
	return slices.Equal(devkitEntryArgv(cur), devkitServerArgv(srv))
}

func devkitExistingStatus(path string, cur any, srv devkit.MCPServer) string {
	if devkitSameEntry(cur, srv) {
		return devkitHostPresent
	}
	argv := devkitEntryArgv(cur)
	if len(argv) > 0 && slices.Equal(argv, devkitAuthoredLoad()[path]) {
		return devkitHostStale
	}
	return devkitHostSkipped
}

func devkitWireJSON(path string, srv devkit.MCPServer) (string, error) {
	root, _, err := jsonSafeReadRoot(path)
	if err != nil {
		return "", err
	}
	var servers map[string]any
	if raw, ok := root["mcpServers"]; ok {
		m, isObj := raw.(map[string]any)
		if !isObj {
			return "", fmt.Errorf("%s: key \"mcpServers\" is not a JSON object", path)
		}
		servers = m
	}
	cur, exists := servers[srv.Name]
	status, write := devkitEntryPlan(path, cur, exists, srv)
	if !write {
		return status, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	var entry any = ssgCommandSpec{Command: srv.Command, Args: srv.Args}
	if status == devkitHostUpdated {
		entry = devkitOverlay(cur, map[string]any{"command": srv.Command, "args": append([]string{}, srv.Args...)})
	}
	if err := jsonSafeMergeSet(path, "mcpServers", srv.Name, entry); err != nil {
		return "", err
	}
	devkitRecordAuthored(path, srv)
	return status, nil
}

func devkitWireOpenCode(path string, srv devkit.MCPServer) (string, error) {
	cfg, err := opencodeReadGlobalConfigStrict()
	if err != nil {
		return "", err
	}
	var mcp map[string]any
	if raw, ok := cfg["mcp"]; ok {
		m, isObj := raw.(map[string]any)
		if !isObj {
			return "", fmt.Errorf("%s: key \"mcp\" is not a JSON object", path)
		}
		mcp = m
	} else {
		mcp = map[string]any{}
	}
	cur, exists := mcp[srv.Name]
	status, write := devkitEntryPlan(path, cur, exists, srv)
	if !write {
		return status, nil
	}
	command := buildOpenCodeMCPCommand(ssgCommandSpec{Command: srv.Command, Args: srv.Args})
	entry := map[string]any{
		"type":        "local",
		"command":     command,
		"environment": map[string]any{},
		"enabled":     true,
	}
	if status == devkitHostUpdated {
		entry = devkitOverlay(cur, map[string]any{"command": command})
	}
	mcp[srv.Name] = entry
	cfg["mcp"] = mcp
	if err := opencodeWriteGlobalConfig(cfg); err != nil {
		return "", err
	}
	devkitRecordAuthored(path, srv)
	return status, nil
}

func devkitRenderCodexBlock(srv devkit.MCPServer) string {
	args := make([]string, 0, len(srv.Args))
	for _, a := range srv.Args {
		args = append(args, `"`+codexEscapeToml(a)+`"`)
	}
	return strings.Join([]string{
		devkitCodexBegin,
		"[mcp_servers." + srv.Name + "]",
		`command = "` + codexEscapeToml(srv.Command) + `"`,
		"args = [" + strings.Join(args, ", ") + "]",
		devkitCodexEnd,
	}, "\n") + "\n"
}

func devkitCodexExisting(f codexTOMLFile, span codexManagedSpan, block, name string) (status string, done bool) {
	if span.Found {
		cur, err := codexManagedSpanLF(f.Data[span.MarkerStart:span.End])
		if err == nil && cur == block {
			return devkitHostPresent, true
		}
		return "", false
	}
	if servers, ok := f.Root["mcp_servers"].(map[string]any); ok {
		if _, has := servers[name]; has {
			return devkitHostSkipped, true
		}
	}
	return "", false
}

func devkitWireCodex(path string, srv devkit.MCPServer) (string, error) {
	f, err := codexReadTOMLFile(path)
	if err != nil {
		return "", err
	}
	span, err := codexFindManagedSpan(f.Data, devkitCodexBegin, devkitCodexEnd)
	if err != nil {
		return "", err
	}
	block := devkitRenderCodexBlock(srv)
	if status, done := devkitCodexExisting(f, span, block, srv.Name); done {
		return status, nil
	}
	next := codexAppendSpan(codexRemoveSpan(f.Data, span), block, f.Newline)
	if _, err := codexValidateTOML(path, next); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	if err := atomicWriteMode(path, string(next), f.Mode); err != nil {
		return "", err
	}
	return devkitHostAdded, nil
}

const devkitHostRemoved = "removed"

const devkitBackupSuffix = ".ssg-devkit-backup"

const devkitServerKey = "playwright"

var devkitUnwireHostIDs = []string{"codex", "cursor", "antigravity", "pi", "opencode"}

func devkitUnwireHosts(w io.Writer, apply bool) []devkitHostOutcome {
	authored := devkitAuthoredLoad()
	var out []devkitHostOutcome
	seen := map[string]bool{}
	for _, id := range devkitUnwireHostIDs {
		for _, t := range devkitHostTargets(id) {
			if seen[t.path] {
				continue
			}
			seen[t.path] = true
			st, note, err := devkitUnwireTarget(id, t.path, authored[t.path], apply)
			if err != nil {
				st, note = devkitHostFailed, err.Error()
			}
			if st == "" {
				continue
			}
			o := devkitHostOutcome{Host: id, Path: t.path, Status: st, Note: note}
			out = append(out, o)
			if apply {
				devkitPrintUnwireOutcome(w, o)
			}
		}
	}
	return out
}

func devkitPrintUnwireOutcome(w io.Writer, o devkitHostOutcome) {
	switch o.Status {
	case devkitHostRemoved:
		fmt.Fprintf(w, "[ssg] Removed the %s MCP server of the devkit from %s (backup: %s)\n", devkitServerKey, o.Path, o.Note)
	case devkitHostSkipped:
		fmt.Fprintf(w, "[ssg] Kept your own %s entry in %s\n", devkitServerKey, o.Path)
	default:
		fmt.Fprintf(w, "[ssg] Warning: could not remove the devkit entry from %s: %s. Remove the %s entry by hand\n", o.Path, o.Note, devkitServerKey)
	}
}

func devkitUnwireTarget(host, path string, argv []string, apply bool) (status, note string, err error) {
	switch host {
	case "codex":
		return devkitUnwireCodex(path, apply)
	case "opencode":
		return devkitUnwireJSON(path, "mcp", argv, apply)
	}
	return devkitUnwireJSON(path, "mcpServers", argv, apply)
}

func devkitUnwireCodex(path string, apply bool) (status, note string, err error) {
	f, err := codexReadTOMLFile(path)
	if err != nil {
		return "", "", err
	}
	span, err := codexFindManagedSpan(f.Data, devkitCodexBegin, devkitCodexEnd)
	if err != nil {
		return "", "", fmt.Errorf("%s: %w", path, err)
	}
	if !span.Found {
		return "", "", nil
	}
	next := codexRemoveSpan(f.Data, span)
	if _, err := codexValidateTOML(path, next); err != nil {
		return "", "", err
	}
	return devkitSaveRemoval(path, f.Data, next, f.Mode, apply)
}

func devkitUnwireJSON(path, container string, argv []string, apply bool) (status, note string, err error) {
	if len(argv) == 0 {
		return "", "", nil
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	if !info.Mode().IsRegular() {
		return "", "", fmt.Errorf("%s is a symbolic link or not a regular file", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", "", err
	}
	next, found, owned, err := devkitJSONCutEntry(data, container, devkitServerKey, func(v any) bool {
		return slices.Equal(devkitEntryArgv(v), argv)
	})
	if err != nil {
		return "", "", fmt.Errorf("%s: %w", path, err)
	}
	switch {
	case !found:
		return "", "", nil
	case !owned:
		return devkitHostSkipped, "", nil
	}
	return devkitSaveRemoval(path, data, next, info.Mode().Perm(), apply)
}

func devkitSaveRemoval(path string, old, next []byte, mode os.FileMode, apply bool) (status, note string, err error) {
	if !apply {
		return devkitHostRemoved, "", nil
	}
	backup := path + devkitBackupSuffix
	backupMode := mode
	if runtime.GOOS == "windows" || backupMode == 0 {
		backupMode = 0o600
	}
	if err := atomicWriteMode(backup, string(old), backupMode); err != nil {
		return "", "", fmt.Errorf("could not save the backup %s: %w", backup, err)
	}
	if err := atomicWriteMode(path, string(next), mode); err != nil {
		return "", "", err
	}
	return devkitHostRemoved, backup, nil
}

func devkitJSONMember(data []byte, lo, hi int, key string) (member, vStart, vEnd int, ok bool, err error) {
	dec := json.NewDecoder(bytes.NewReader(data[lo:hi]))
	if t, tErr := dec.Token(); tErr != nil {
		return 0, 0, 0, false, tErr
	} else if t != json.Delim('{') {
		return 0, 0, 0, false, nil
	}
	for dec.More() {
		before := int(dec.InputOffset())
		t, tErr := dec.Token()
		if tErr != nil {
			return 0, 0, 0, false, tErr
		}
		var raw json.RawMessage
		if dErr := dec.Decode(&raw); dErr != nil {
			return 0, 0, 0, false, dErr
		}
		if k, _ := t.(string); k != key {
			continue
		}
		end := int(dec.InputOffset())
		return lo + before + bytes.IndexByte(data[lo+before:hi], '"'), lo + end - len(raw), lo + end, true, nil
	}
	return 0, 0, 0, false, nil
}

func devkitJSONCutRange(data []byte, member, vEnd int) (lo, hi int) {
	i := devkitSkipSpaceFwd(data, vEnd)
	if i < len(data) && data[i] == ',' {
		return member, devkitSkipSpaceFwd(data, i+1)
	}
	j := devkitSkipSpaceBack(data, member)
	if j > 0 && data[j-1] == ',' {
		return j - 1, vEnd
	}
	return member, vEnd
}

func devkitIsJSONSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n'
}

func devkitSkipSpaceFwd(data []byte, i int) int {
	for i < len(data) && devkitIsJSONSpace(data[i]) {
		i++
	}
	return i
}

func devkitSkipSpaceBack(data []byte, i int) int {
	for i > 0 && devkitIsJSONSpace(data[i-1]) {
		i--
	}
	return i
}

func devkitJSONCutEntry(data []byte, container, key string, owned func(any) bool) (out []byte, found, own bool, err error) {
	_, cs, ce, ok, err := devkitJSONMember(data, 0, len(data), container)
	if err != nil || !ok {
		return nil, false, false, err
	}
	ms, vs, ve, ok, err := devkitJSONMember(data, cs, ce, key)
	if err != nil || !ok {
		return nil, false, false, err
	}
	var v any
	if err := json.Unmarshal(data[vs:ve], &v); err != nil {
		return nil, false, false, err
	}
	if !owned(v) {
		return nil, true, false, nil
	}
	lo, hi := devkitJSONCutRange(data, ms, ve)
	out = append(append([]byte{}, data[:lo]...), data[hi:]...)
	if !json.Valid(out) {
		return nil, false, false, fmt.Errorf("the edit would break the JSON file")
	}
	return out, true, true, nil
}
