package spec

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

const DefaultMaxSeats = 8

const MaxStartupBytes = 8 << 10

const (
	DelegatesTo      = "delegates_to"
	SpawnedBy        = "spawned_by"
	CanObserve       = "can_observe"
	CollaboratesWith = "collaborates_with"
	EscalatesTo      = "escalates_to"
)

var ErrCycle = errors.New("spec: launch order has a cycle")

var (
	rigName        = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)
	memberID       = regexp.MustCompile(`^[a-z0-9-]+$`)
	agentRef       = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	projectRef     = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,63}$`)
	models         = map[string]bool{"haiku": true, "sonnet": true, "opus": true}
	efforts        = map[string]bool{"": true, "medium": true, "high": true}
	kinds          = map[string]bool{DelegatesTo: true, SpawnedBy: true, CanObserve: true, CollaboratesWith: true, EscalatesTo: true}
	reservedAgents = map[string]bool{"general-purpose": true, "claude": true}
)

type RigSpec struct {
	Version     string `json:"version"`
	Name        string `json:"name"`
	Goal        string `json:"goal,omitempty"`
	CultureFile string `json:"culture_file,omitempty"`
	Cwd         string `json:"cwd,omitempty"`
	AutoDown    *bool  `json:"auto_down,omitempty"`
	Pods        []Pod  `json:"pods"`
	Edges       []Edge `json:"edges,omitempty"`
}

func (s RigSpec) AutoDownOn() bool { return s.AutoDown == nil || *s.AutoDown }

type Pod struct {
	ID      string   `json:"id"`
	Members []Member `json:"members"`
}

type Member struct {
	ID       string    `json:"id"`
	Agent    string    `json:"agent"`
	Model    string    `json:"model"`
	Effort   string    `json:"effort,omitempty"`
	Cwd      string    `json:"cwd,omitempty"`
	Startup  []Startup `json:"startup,omitempty"`
	Host     string    `json:"host,omitempty"`
	Worktree *Worktree `json:"worktree,omitempty"`
	Role     string    `json:"role,omitempty"`
}

const (
	RoleCoder   = "coder"
	RoleManager = "manager"
)

const maxWorktreeProjects = 8

type Worktree struct {
	Project string `json:"project"`
}

func (w Worktree) Projects() []string { return strings.Split(w.Project, ",") }

func (m Member) EffectiveRole() string {
	if m.Role == "" {
		return RoleCoder
	}
	return m.Role
}

type Startup struct {
	Text       string `json:"text"`
	Idempotent bool   `json:"idempotent"`
}

type Edge struct {
	From string `json:"from"`
	To   string `json:"to"`
	Kind string `json:"kind"`
}

func Decode(r io.Reader) (RigSpec, error) {
	var s RigSpec
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return RigSpec{}, fmt.Errorf("spec: %w", err)
	}
	if dec.More() {
		return RigSpec{}, errors.New("spec: trailing data after the spec")
	}
	return s, nil
}

func Address(member, rig string) string { return member + "@" + rig }

func (s RigSpec) Members() []Member {
	var out []Member
	total := 0
	for _, p := range s.Pods {
		total += len(p.Members)
	}
	if total > 0 {
		out = make([]Member, 0, total)
	}
	for _, p := range s.Pods {
		out = append(out, p.Members...)
	}
	return out
}

func (s RigSpec) Validate(maxSeats int) error {
	if maxSeats <= 0 {
		maxSeats = DefaultMaxSeats
	}
	if err := s.checkHeader(); err != nil {
		return err
	}
	if len(s.Pods) == 0 {
		return errors.New("spec: at least one pod is required")
	}
	seen, err := s.checkPods()
	if err != nil {
		return err
	}
	if len(seen) > maxSeats {
		return fmt.Errorf("spec: %d seats exceed the limit of %d", len(seen), maxSeats)
	}
	return s.checkEdges(seen)
}

func (s RigSpec) checkHeader() error {
	if s.Version != "1" {
		return errors.New(`spec: version must be "1"`)
	}
	if !rigName.MatchString(s.Name) {
		return errors.New("spec: name must match [a-z0-9-]{1,40}")
	}
	if len(s.Goal) > 4096 {
		return errors.New("spec: goal is longer than 4096 bytes")
	}
	for _, p := range []string{s.Cwd, s.CultureFile} {
		if err := checkPath(p); err != nil {
			return fmt.Errorf("spec: %w", err)
		}
	}
	return checkCulture(s.CultureFile)
}

var goos = runtime.GOOS

func isRemoteOrDevicePath(p string) bool {
	isSep := func(c byte) bool { return c == '\\' || c == '/' }
	if len(p) >= 2 && isSep(p[0]) && isSep(p[1]) {
		return true
	}
	return len(p) >= 4 && isSep(p[0]) && p[1] == '?' && p[2] == '?' && isSep(p[3])
}

func checkPath(p string) error {
	if p == "" {
		return nil
	}
	if goos == "windows" && isRemoteOrDevicePath(p) {
		return fmt.Errorf("path %q must be a local path, not a UNC or device path", p)
	}
	if !filepath.IsAbs(p) {
		return fmt.Errorf("path %q must be absolute", p)
	}
	return nil
}

func checkCulture(p string) error {
	if p == "" {
		return nil
	}
	if ext := filepath.Ext(p); filepath.Clean(p) != filepath.FromSlash(p) || (ext != ".md" && ext != ".txt") {
		return fmt.Errorf("spec: culture_file %q must be a path with no dot segments and no double separators, to a .md or .txt file", p)
	}
	return nil
}

func (s RigSpec) checkPods() (map[string]bool, error) {
	seen := map[string]bool{}
	managers := 0
	for _, p := range s.Pods {
		n, err := checkPod(p, seen)
		if err != nil {
			return nil, err
		}
		managers += n
	}
	if managers > 1 {
		return nil, fmt.Errorf("spec: a rig has at most one manager seat, found %d", managers)
	}
	return seen, nil
}

func checkPod(p Pod, seen map[string]bool) (int, error) {
	if !memberID.MatchString(p.ID) {
		return 0, fmt.Errorf("spec: pod id %q must match [a-z0-9-]+", p.ID)
	}
	if len(p.Members) == 0 {
		return 0, fmt.Errorf("spec: pod %q needs at least one member", p.ID)
	}
	managers := 0
	for _, m := range p.Members {
		if err := checkMember(m); err != nil {
			return 0, err
		}
		if seen[m.ID] {
			return 0, fmt.Errorf("spec: member id %q is not unique", m.ID)
		}
		seen[m.ID] = true
		if m.Role == RoleManager {
			managers++
		}
	}
	return managers, nil
}

func checkMember(m Member) error {
	if err := checkMemberRole(m); err != nil {
		return err
	}
	if err := checkSeatScope(m); err != nil {
		return err
	}
	return checkStartup(m)
}

func checkSeatScope(m Member) error {
	if m.Role != "" && m.Role != RoleCoder && m.Role != RoleManager {
		return fmt.Errorf("spec: member %q role must be coder or manager", m.ID)
	}
	if m.Host != "" && (m.Role != "" || m.Worktree != nil) {
		return fmt.Errorf("spec: member %q has a host, so it is a task and takes no role and no worktree", m.ID)
	}
	if m.Worktree == nil {
		return nil
	}
	return checkWorktree(m)
}

func checkWorktree(m Member) error {
	if m.Cwd != "" {
		return fmt.Errorf("spec: member %q sets both cwd and worktree: the worktree is the cwd", m.ID)
	}
	projects := m.Worktree.Projects()
	if len(projects) > maxWorktreeProjects {
		return fmt.Errorf("spec: member %q worktree names more than %d projects", m.ID, maxWorktreeProjects)
	}
	for _, p := range projects {
		if !projectRef.MatchString(p) {
			return fmt.Errorf("spec: member %q worktree project must be names of [A-Za-z0-9._-], comma separated", m.ID)
		}
	}
	return nil
}

func checkMemberRole(m Member) error {
	cwdErr := checkPath(m.Cwd)
	switch {
	case !memberID.MatchString(m.ID):
		return fmt.Errorf("spec: member id %q must match [a-z0-9-]+", m.ID)
	case !agentRef.MatchString(m.Agent):
		return fmt.Errorf("spec: member %q needs a valid agent charter name", m.ID)
	case reservedAgents[strings.ToLower(m.Agent)]:
		return fmt.Errorf("spec: member %q agent %q is a generic agent, not a charter", m.ID, m.Agent)
	case !models[m.Model]:
		return fmt.Errorf("spec: member %q model must be haiku, sonnet or opus", m.ID)
	case !efforts[m.Effort]:
		return fmt.Errorf("spec: member %q effort must be medium or high", m.ID)
	case cwdErr != nil:
		return fmt.Errorf("spec: member %q cwd: %w", m.ID, cwdErr)
	case m.Host != "" && !agentRef.MatchString(m.Host):
		return fmt.Errorf("spec: member %q host must be a runner name", m.ID)
	}
	return nil
}

func checkStartup(m Member) error {
	total := 0
	for _, st := range m.Startup {
		if st.Text == "" || !st.Idempotent {
			return fmt.Errorf("spec: member %q startup items need text and idempotent:true", m.ID)
		}
		total += len(st.Text)
	}
	if total > MaxStartupBytes {
		return fmt.Errorf("spec: member %q startup text is longer than %d bytes", m.ID, MaxStartupBytes)
	}
	return nil
}

func (s RigSpec) checkEdges(members map[string]bool) error {
	for _, e := range s.Edges {
		if !kinds[e.Kind] {
			return fmt.Errorf("spec: edge kind %q is not known", e.Kind)
		}
		if !members[e.From] || !members[e.To] {
			return fmt.Errorf("spec: edge %s -> %s names an unknown member", e.From, e.To)
		}
		if e.From == e.To {
			return fmt.Errorf("spec: edge %s -> %s points at itself", e.From, e.To)
		}
	}
	_, err := s.LaunchOrder()
	return err
}

func (s RigSpec) LaunchOrder() ([]string, error) {
	members := s.Members()
	pos := map[string]int{}
	for i, m := range members {
		pos[m.ID] = i
	}
	indeg, next := launchGraph(members, s.Edges)
	var ready, order []string
	for _, m := range members {
		if indeg[m.ID] == 0 {
			ready = append(ready, m.ID)
		}
	}
	for len(ready) > 0 {
		sort.Slice(ready, func(i, j int) bool { return pos[ready[i]] < pos[ready[j]] })
		id := ready[0]
		ready = ready[1:]
		order = append(order, id)
		for _, n := range next[id] {
			if indeg[n]--; indeg[n] == 0 {
				ready = append(ready, n)
			}
		}
	}
	if len(order) != len(members) {
		return nil, ErrCycle
	}
	return order, nil
}

func launchGraph(members []Member, edges []Edge) (map[string]int, map[string][]string) {
	indeg := map[string]int{}
	next := map[string][]string{}
	for _, m := range members {
		indeg[m.ID] = 0
	}
	for _, e := range edges {
		first, second, ok := launchPrecedence(e)
		if !ok {
			continue
		}
		next[first] = append(next[first], second)
		indeg[second]++
	}
	return indeg, next
}

func launchPrecedence(e Edge) (first, second string, ok bool) {
	switch e.Kind {
	case DelegatesTo:
		return e.From, e.To, true
	case SpawnedBy:
		return e.To, e.From, true
	}
	return "", "", false
}
