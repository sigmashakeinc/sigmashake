package terminal

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const PortableSchemaV1 = "ssg.terminal-layout/v1"

const MaxPortableSessions = 64

var (
	ErrPortableInvalidSchema    = errors.New("terminal: invalid portable layout schema")
	ErrPortableTooManySessions  = errors.New("terminal: portable layout exceeds max session count")
	ErrWorkspaceNotFound        = errors.New("terminal: workspace not found")
	ErrWorkspaceHasLiveSessions = errors.New("terminal: workspace has live sessions")
)

var allowedShellNames = map[string]bool{
	"bash": true, "zsh": true, "fish": true, "sh": true,
	"pwsh": true, "powershell": true, "cmd": true,
}

func sanitizeShellName(shell string) string {
	if allowedShellNames[shell] {
		return shell
	}
	return ""
}

type PortableSession struct {
	ID             string            `json:"id"`
	Title          string            `json:"title"`
	Cwd            string            `json:"cwd"`
	Agent          string            `json:"agent"`
	Shell          string            `json:"shell"`
	AgentModel     string            `json:"agentModel,omitempty"`
	AgentUltracode bool              `json:"agentUltracode,omitempty"`
	Env            map[string]string `json:"env,omitempty"`
}

type PortableLayout struct {
	Schema   string            `json:"schema"`
	Name     string            `json:"name"`
	OriginOS string            `json:"origin_os"`
	Layout   json.RawMessage   `json:"layout"`
	Sessions []PortableSession `json:"sessions"`
}

func ValidatePortableLayout(pl PortableLayout) error {
	if pl.Schema != PortableSchemaV1 {
		return fmt.Errorf("%w: got %q, want %q", ErrPortableInvalidSchema, pl.Schema, PortableSchemaV1)
	}
	if len(pl.Sessions) > MaxPortableSessions {
		return fmt.Errorf("%w: %d sessions (max %d)", ErrPortableTooManySessions, len(pl.Sessions), MaxPortableSessions)
	}
	return nil
}

func PortableLayoutHash(pl PortableLayout) string {
	b, err := json.Marshal(pl)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func ExportPortable(ws Workspace) (PortableLayout, error) {
	root := config.ProjectRoot()
	home := config.Home()

	sessions := make([]PortableSession, 0, len(ws.Sessions))
	for _, sm := range ws.Sessions {
		sessions = append(sessions, PortableSession{
			ID:             sm.ID,
			Title:          sm.Title,
			Cwd:            sanitizeExportCwd(sm.Cwd, root, home),
			Agent:          sm.Agent,
			Shell:          sanitizeShellName(sm.ShellPref),
			AgentModel:     sm.AgentModel,
			AgentUltracode: sm.AgentUltracode,
			Env:            sm.Env,
		})
	}

	return PortableLayout{
		Schema:   PortableSchemaV1,
		Name:     ws.Name,
		OriginOS: runtime.GOOS,
		Layout:   ws.Layout,
		Sessions: sessions,
	}, nil
}

func sanitizeExportCwd(cwd, root, home string) string {
	if cwd == "" {
		return "."
	}
	if projectRootTrustworthy(root, home) {
		if rel, ok := relUnder(cwd, root); ok {
			if rel == "." {
				return "."
			}
			return filepath.ToSlash(rel)
		}
	}
	if rel, ok := relUnder(cwd, home); ok {
		if rel == "." {
			return "~"
		}
		return "~/" + filepath.ToSlash(rel)
	}
	return "."
}

func projectRootTrustworthy(root, home string) bool {
	if root == "" || home == "" {
		return true
	}
	_, homeUnderRoot := relUnder(filepath.Clean(home), filepath.Clean(root))
	return !homeUnderRoot
}

func relUnder(path, base string) (string, bool) {
	if base == "" {
		return "", false
	}
	cp := filepath.Clean(path)
	cb := filepath.Clean(base)
	if cp == cb {
		return ".", true
	}
	rel, err := filepath.Rel(cb, cp)
	if err != nil {
		return "", false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	if filepath.IsAbs(rel) {
		return "", false
	}
	return rel, true
}

type ImportResult struct {
	WorkspaceID     string
	SessionsCreated int
	SourceHash      string
}

func ImportPortable(h *Hub, pl PortableLayout) (ImportResult, error) {
	if err := ValidatePortableLayout(pl); err != nil {
		return ImportResult{}, err
	}

	sourceHash := PortableLayoutHash(pl)
	newSessions, idMap, err := materializePortableSessions(h, pl)
	if err != nil {
		return ImportResult{}, err
	}
	remappedLayout, err := remapSessionIDs(pl.Layout, idMap)
	if err != nil {
		return ImportResult{}, fmt.Errorf("terminal: remap portable layout ids: %w", err)
	}

	h.mu.Lock()
	for _, s := range newSessions {
		h.sessions[s.ID] = s
	}
	h.mu.Unlock()
	h.bumpSessionsRev()

	wsID := newSessionID()
	sessionIDs := make([]string, len(newSessions))
	for i, s := range newSessions {
		sessionIDs[i] = s.ID
	}
	if err := h.SaveWorkspace(wsID, pl.Name, remappedLayout, sessionIDs); err != nil {
		return ImportResult{}, err
	}
	stampWorkspaceSourceHash(h, wsID, sourceHash)

	return ImportResult{WorkspaceID: wsID, SessionsCreated: len(newSessions), SourceHash: sourceHash}, nil
}

func ReplaceWorkspacePortable(h *Hub, id string, pl PortableLayout) (ImportResult, error) {
	if err := ValidatePortableLayout(pl); err != nil {
		return ImportResult{}, err
	}

	oldSessionIDs, ok := h.portableWorkspaceSessionIDs(id)
	if !ok {
		return ImportResult{}, ErrWorkspaceNotFound
	}
	if h.portableHasLiveSession(oldSessionIDs) {
		return ImportResult{}, ErrWorkspaceHasLiveSessions
	}

	sourceHash := PortableLayoutHash(pl)
	newSessions, idMap, err := materializePortableSessions(h, pl)
	if err != nil {
		return ImportResult{}, err
	}
	remappedLayout, err := remapSessionIDs(pl.Layout, idMap)
	if err != nil {
		return ImportResult{}, fmt.Errorf("terminal: remap portable layout ids: %w", err)
	}

	killedIDs := h.portableSwapSessions(oldSessionIDs, newSessions)
	h.pruneSessionsFromWorkspaces(killedIDs)
	h.bumpSessionsRev()
	for _, sid := range oldSessionIDs {
		h.killAndCleanPersist(sid)
	}

	sessionIDs := make([]string, len(newSessions))
	for i, s := range newSessions {
		sessionIDs[i] = s.ID
	}
	if err := h.SaveWorkspace(id, pl.Name, remappedLayout, sessionIDs); err != nil {
		return ImportResult{}, err
	}
	stampWorkspaceSourceHash(h, id, sourceHash)

	return ImportResult{WorkspaceID: id, SessionsCreated: len(newSessions), SourceHash: sourceHash}, nil
}

func (h *Hub) portableWorkspaceSessionIDs(id string) (ids []string, ok bool) {
	h.wsMu.RLock()
	defer h.wsMu.RUnlock()
	ws, ok := h.workspaces[id]
	if !ok {
		return nil, false
	}
	return append([]string(nil), ws.sessionIDs...), true
}

func (h *Hub) portableHasLiveSession(ids []string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, sid := range ids {
		if s, exists := h.sessions[sid]; exists && !s.isDormant() {
			return true
		}
	}
	return false
}

func (h *Hub) portableSwapSessions(oldIDs []string, newSessions []*Session) []string {
	var killedIDs []string
	h.mu.Lock()
	for _, sid := range oldIDs {
		if s, exists := h.sessions[sid]; exists {
			s.kill()
			delete(h.sessions, sid)
			forgetClaudeHookState(sid)
			killedIDs = append(killedIDs, sid)
		}
	}
	for _, s := range newSessions {
		h.sessions[s.ID] = s
	}
	h.mu.Unlock()
	for _, sid := range killedIDs {
		runSessionEndHook(sid)
	}
	return killedIDs
}

func stampWorkspaceSourceHash(h *Hub, id, hash string) {
	h.wsMu.Lock()
	if ws, ok := h.workspaces[id]; ok {
		ws.sourceHash = hash
	}
	h.wsMu.Unlock()
	if h.st != nil {
		if err := h.writeManifest(); err != nil {
			log.Printf("[terminal/persist] stampWorkspaceSourceHash writeManifest %s: %v", id, err)
		}
	}
}

func materializePortableSessions(h *Hub, pl PortableLayout) ([]*Session, map[string]string, error) {
	root := config.ProjectRoot()
	home := config.Home()

	idMap := make(map[string]string, len(pl.Sessions))
	sessions := make([]*Session, 0, len(pl.Sessions))
	now := time.Now()
	for _, ps := range pl.Sessions {
		newID := newSessionID()
		if ps.ID != "" {
			idMap[ps.ID] = newID
		}
		cwd := resolveImportCwd(ps.Cwd, root, home)
		shell := sanitizeShellName(ps.Shell)
		agent := ps.Agent
		if agent != "" {
			if _, ok := AgentByID(agent); !ok {
				agent = ""
			}
		}

		s := newDormantSession(newID, ps.Title, 80, 24, cwd, now, "")
		s.Agent = agent
		s.agentModel = portableImportModel(ps, agent)
		s.agentUltracode = ps.AgentUltracode && agent == claudeAgentID
		s.noteCreateEnv(portableImportEnv(newID, ps.Env))
		s.ShellPref = shell
		s.OS = runtime.GOOS
		s.Host = hostname()
		s.hub = h
		sessions = append(sessions, s)
	}
	return sessions, idMap, nil
}

func portableImportEnv(id string, in map[string]string) map[string]string {
	var out map[string]string
	for k, v := range in {
		if err := validateCreateEnvValue(k, v, true); err != nil {
			log.Printf("[terminal/env] import session %s: %s dropped: %v", id, k, err)
			continue
		}
		if out == nil {
			out = make(map[string]string, len(in))
		}
		out[k] = v
	}
	return out
}

func portableImportModel(ps PortableSession, agent string) string {
	if ps.AgentModel == "" {
		return ""
	}
	if agent != claudeAgentID || !ValidClaudeModel(ps.AgentModel) {
		log.Printf("[terminal/portable] import: model dropped for a session with agent %q (not valid)", agent)
		return ""
	}
	return ps.AgentModel
}

func resolveImportCwd(cwd, root, home string) string {
	cwd = strings.TrimSpace(cwd)
	switch {
	case cwd == "" || cwd == ".":
		return root
	case cwd == "~":
		return home
	case strings.HasPrefix(cwd, "~/"):
		rel := filepath.FromSlash(strings.TrimPrefix(cwd, "~/"))
		return filepath.Join(home, rel)
	case !projectRootTrustworthy(root, home):
		return root
	default:
		rel := filepath.FromSlash(cwd)
		joined := filepath.Clean(filepath.Join(root, rel))
		cleanRoot := filepath.Clean(root)
		if joined != cleanRoot && !strings.HasPrefix(joined, cleanRoot+string(filepath.Separator)) {
			return root
		}
		return joined
	}
}

func remapSessionIDs(raw json.RawMessage, idMap map[string]string) (json.RawMessage, error) {
	if len(raw) == 0 || string(raw) == "null" || len(idMap) == 0 {
		return raw, nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	out, err := json.Marshal(remapJSONValue(v, idMap))
	if err != nil {
		return nil, err
	}
	return json.RawMessage(out), nil
}

func remapJSONValue(v any, idMap map[string]string) any {
	switch t := v.(type) {
	case string:
		if nv, ok := idMap[t]; ok {
			return nv
		}
		return t
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = remapJSONValue(e, idMap)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			nk := k
			if nv, ok := idMap[k]; ok {
				nk = nv
			}
			if k == "bridgeAuto" {
				val = remapKeyedBySession(val, idMap)
			}
			out[nk] = remapJSONValue(val, idMap)
		}
		return out
	default:
		return t
	}
}

func remapKeyedBySession(v any, idMap map[string]string) any {
	m, ok := v.(map[string]any)
	if !ok {
		return v
	}
	out := make(map[string]any, len(m))
	for k, val := range m {
		if nk, ok := idMap[k]; ok {
			out[nk] = val
		}
	}
	return out
}
