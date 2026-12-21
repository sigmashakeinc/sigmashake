package ruleinbox

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
)

const (
	MaxFileBytes = 1 << 20
	maxSummary   = 200
	maxKnownIDs  = 4096

	StatusPending     = "pending"
	StatusApplied     = "applied"
	StatusDismissed   = "dismissed"
	StatusInvalid     = "invalid"
	StatusNeedsTarget = "needs-target"
	StatusSuperseded  = "superseded"

	StagingEnv = "SSG_RULES_STAGING_DIRS"
)

type Config struct {
	ProjectRoot string
	RulesDir    string
	ScopeDirs   []string
	StagingDirs []string
	StateDir    string
	Reconcile   func() (rulesync.Result, error)
}

type Block struct {
	RuleID  string `json:"ruleId"`
	Change  string `json:"change"`
	OldText string `json:"oldText,omitempty"`
	NewText string `json:"newText"`
}

//goperf:ignore GP001 wire key order
type Proposal struct {
	ID        string  `json:"id"`
	SHA       string  `json:"sha"`
	PlanSHA   string  `json:"planSha,omitempty"`
	Source    string  `json:"source"`
	Target    string  `json:"target"`
	TargetRel string  `json:"targetRel"`
	Status    string  `json:"status"`
	CreatedAt int64   `json:"createdAt"`
	Summary   string  `json:"summary"`
	Blocks    []Block `json:"blocks"`
	Error     string  `json:"error,omitempty"`

	Kind           string   `json:"kind,omitempty"`
	BulkSafe       bool     `json:"bulkSafe,omitempty"`
	ReviewRequired bool     `json:"reviewRequired,omitempty"`
	SupersededBy   string   `json:"supersededBy,omitempty"`
	Bucket         string   `json:"bucket,omitempty"`
	TargetHint     string   `json:"targetHint,omitempty"`
	Preview        *Preview `json:"preview,omitempty"`

	ProposedAt       int64     `json:"proposedAt"`
	OlderKind        string    `json:"olderKind,omitempty"`
	Dropped          []Dropped `json:"dropped,omitempty"`
	WouldRevert      []Revert  `json:"wouldRevert,omitempty"`
	TargetCandidates []string  `json:"targetCandidates,omitempty"`

	Category string `json:"category"`
	Risk     Risk   `json:"risk"`
	BulkWhy  string `json:"bulkWhy,omitempty"`
	Stats    *Stats `json:"stats"`

	Auto        *AutoInfo `json:"auto"`
	Evidence    *Evidence `json:"evidence"`
	InstalledBy *string   `json:"installedBy"`

	Thread ThreadInfo `json:"thread"`

	Read   bool   `json:"read"`
	ReadAt string `json:"readAt,omitempty"`
	Author string `json:"author,omitempty"`

	dupKey      string
	dropped     map[string]bool
	recorded    bool
	installID   string
	installAt   int64
	textApplied bool
	header      []string
	dups        []dupRef
}

type Stats struct {
	Asked      int `json:"asked"`
	Blocked    int `json:"blocked"`
	Days       int `json:"days"`
	AskedAll   int `json:"askedAll"`
	BlockedAll int `json:"blockedAll"`
}

type Counts struct {
	Pending     int `json:"pending"`
	Applied     int `json:"applied"`
	Dismissed   int `json:"dismissed"`
	Invalid     int `json:"invalid"`
	NeedsTarget int `json:"needsTarget"`
	Install     int `json:"install"`
	Older       int `json:"older"`
	Cannot      int `json:"cannot"`
	BulkSafe    int `json:"bulkSafe"`
}

type Listing struct {
	Proposals       []Proposal       `json:"proposals"`
	Older           []Proposal       `json:"older"`
	OlderDigest     string           `json:"olderDigest"`
	Counts          Counts           `json:"counts"`
	PartialArchives []PartialArchive `json:"partialArchives"`
	Unread          int              `json:"unread"`
}

type PartialArchive struct {
	BatchID string `json:"batchId"`
	Files   int    `json:"files"`
}

var mu sync.Mutex

var (
	cache struct {
		key  string
		all  []Proposal
		list Listing
	}
	known = map[string]string{}
	gen   uint64
	boot  = strconv.FormatInt(time.Now().UnixNano(), 36)
)

type fileStat struct {
	path  string
	size  int64
	mtime int64
}

func configuredStagingDirs(cfg Config) []string {
	dirs, _ := stagingDirList(cfg)
	return dirs
}

func stagingDirList(cfg Config) ([]string, bool) {
	var dirs []string
	explicit := true
	switch {
	case cfg.StagingDirs != nil:
		dirs = cfg.StagingDirs
	case os.Getenv(StagingEnv) != "":
		for _, d := range filepath.SplitList(os.Getenv(StagingEnv)) {
			if d != "" {
				dirs = append(dirs, d)
			}
		}
	default:
		explicit = false
		dirs = []string{
			filepath.Join(cfg.ProjectRoot, ".sigmashake", "staged-rules"),
			filepath.Join(cfg.ProjectRoot, "shared", "agent-config", "staged-rules"),
			harvestStagingDir(),
		}
	}
	out := make([]string, 0, len(dirs))
	for _, d := range dirs {
		out = append(out, absUnder(cfg.ProjectRoot, d))
	}
	return out, explicit
}

func absUnder(root, d string) string {
	if !filepath.IsAbs(d) {
		d = filepath.Join(root, d)
	}
	return filepath.Clean(d)
}

func harvestStagingDir() string {
	return config.Path("ruleharvest", "staging")
}

func stagingDirs(cfg Config) []string {
	var out []string
	seen := map[string]bool{}
	dirs, explicit := stagingDirList(cfg)
	skip := absUnder(cfg.ProjectRoot, harvestStagingDir())
	for _, d := range dirs {
		if !explicit && d == skip {
			continue
		}
		fi, err := os.Stat(d)
		if err != nil || !fi.IsDir() || seen[d] || underAny(d, cfg.ScopeDirs) {
			continue
		}
		seen[d] = true
		out = append(out, d)
	}
	return out
}

func OverlapsStaging(cfg Config, dir string) bool {
	rd, ok := realPath(dir)
	if !ok {
		return true
	}
	for _, s := range configuredStagingDirs(cfg) {
		rs, ok := realPath(s)
		if !ok {
			return true
		}
		if relInside(rs, rd) || relInside(rd, rs) {
			return true
		}
	}
	return false
}

func relInside(dir, path string) bool {
	if foldNames {
		dir, path = strings.ToLower(dir), strings.ToLower(path)
	}
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func underAny(dir string, scope []string) bool {
	under, _ := underAnyChecked(dir, scope)
	return under
}

func underAnyChecked(dir string, scope []string) (under, resolved bool) {
	rd, ok := realPath(dir)
	if !ok {
		return false, false
	}
	resolved = true
	for _, s := range scope {
		if s == "" {
			continue
		}
		rs, ok := realPath(s)
		if !ok {
			resolved = false
			continue
		}
		if relInside(rs, rd) {
			return true, true
		}
	}
	return false, resolved
}

func realPath(p string) (real string, ok bool) {
	return rulesync.ResolveFollowingLinks(p)
}

func isStagedName(name string) bool {
	return strings.HasSuffix(name, ".rules.staged") || strings.HasSuffix(name, ".rules")
}

func listStaged(dirs []string) (out, threads []fileStat) {
	seen := map[string]bool{}
	for _, d := range dirs {
		ents, err := os.ReadDir(d)
		if err != nil {
			continue
		}
		for _, e := range ents {
			st, isThread, ok := stagedEntry(d, e)
			if !ok || seen[st.path] {
				continue
			}
			seen[st.path] = true
			if isThread {
				threads = append(threads, st)
			} else {
				out = append(out, st)
			}
		}
	}
	return out, threads
}

func stagedEntry(dir string, e fs.DirEntry) (st fileStat, isThread, ok bool) {
	isThread = strings.HasSuffix(e.Name(), SidecarSuffix)
	if !e.Type().IsRegular() || (!isThread && !isStagedName(e.Name())) {
		return fileStat{}, false, false
	}
	fi, err := e.Info()
	if err != nil {
		return fileStat{}, false, false
	}
	return fileStat{filepath.Join(dir, e.Name()), fi.Size(), fi.ModTime().UnixNano()}, isThread, true
}

var foldNames = runtime.GOOS == "darwin" || runtime.GOOS == "windows"

func nameKey(name string) string {
	if foldNames {
		return strings.ToLower(name)
	}
	return name
}

type scopeIndex struct {
	stats   []fileStat
	statOf  map[string]fileStat
	byName  map[string][]string
	idFiles map[string][]string
	parsed  map[string]*parsedFile
	floor   shadowFloor
}

func listScope(dirs []string) []fileStat {
	var out []fileStat
	for _, d := range dirs {
		if d == "" {
			continue
		}
		_ = filepath.WalkDir(d, func(p string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() || !strings.HasSuffix(e.Name(), ".rules") {
				return nil
			}
			if fi, ierr := e.Info(); ierr == nil {
				out = append(out, fileStat{p, fi.Size(), fi.ModTime().UnixNano()})
			}
			return nil
		})
	}
	return out
}

func newScopeIndex(stats []fileStat) *scopeIndex {
	s := &scopeIndex{
		stats:   stats,
		statOf:  make(map[string]fileStat, len(stats)),
		byName:  map[string][]string{},
		idFiles: map[string][]string{},
		parsed:  map[string]*parsedFile{},
	}
	for _, st := range stats {
		s.statOf[st.path] = st
		name := nameKey(filepath.Base(st.path))
		if !containsStr(s.byName[name], st.path) {
			s.byName[name] = append(s.byName[name], st.path)
		}
		if st.size > MaxFileBytes {
			s.parsed[st.path] = &parsedFile{path: st.path, err: fmt.Errorf("file exceeds %d bytes", MaxFileBytes)}
			continue
		}
		data, err := os.ReadFile(st.path)
		if err != nil {
			continue
		}
		pf := parseText(st.path, string(data))
		s.parsed[st.path] = pf
		for _, pr := range pf.rules {
			s.idFiles[pr.ID] = append(s.idFiles[pr.ID], st.path)
		}
	}
	s.floor = floorOf(s)
	return s
}

func containsStr(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func signature(cfg Config, dirs []string, staged, scope, threads []fileStat) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s|%s|%s|%s|%v\n", cfg.ProjectRoot, cfg.RulesDir, cfg.StateDir, cfg.ScopeDirs, dirs)
	for _, list := range [][]fileStat{staged, scope, threads} {
		sort.Slice(list, func(i, j int) bool { return list[i].path < list[j].path })
		for _, f := range list {
			fmt.Fprintf(h, "%s|%d|%d\n", f.path, f.size, f.mtime)
		}
		h.Write([]byte("--\n"))
	}
	if fi, err := os.Stat(filepath.Join(cfg.StateDir, stateFile)); err == nil {
		fmt.Fprintf(h, "state|%d|%d\n", fi.Size(), fi.ModTime().UnixNano())
	}
	fmt.Fprintf(h, "fleet|%v\n", fleetActiveDirs())
	return hex.EncodeToString(h.Sum(nil))
}

func Scan(cfg Config) (Listing, error) {
	l, _, err := ScanTagged(cfg)
	return l, err
}

func ScanTagged(cfg Config) (Listing, string, error) {
	mu.Lock()
	defer mu.Unlock()
	if _, err := scanLocked(cfg); err != nil {
		return Listing{}, "", err
	}
	return cache.list, tagLocked(), nil
}

func tagLocked() string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%d", boot, cache.key, gen)))
	return hex.EncodeToString(sum[:16])
}

func summarize(all []Proposal) Listing {
	l := Listing{Proposals: []Proposal{}, Older: []Proposal{}, PartialArchives: []PartialArchive{}}
	for _, p := range all {
		if p.OlderKind != "" {
			l.Older = append(l.Older, p)
		}
		if countStatus(&l, p) {
			l.Proposals = append(l.Proposals, p)
		}
	}
	for _, p := range l.Proposals {
		countBucket(&l, p)
	}
	l.OlderDigest = digestOf(l.Older)
	l.Unread = countUnread(l.Proposals)
	return l
}

func countStatus(l *Listing, p Proposal) bool {
	switch p.Status {
	case StatusPending:
		l.Counts.Pending++
	case StatusApplied:
		if p.SupersededBy == "" {
			l.Counts.Applied++
		}
		return false
	case StatusSuperseded:
		l.Counts.Older++
		return false
	case StatusDismissed:
		l.Counts.Dismissed++
		return false
	case StatusInvalid:
		l.Counts.Invalid++
	case StatusNeedsTarget:
		l.Counts.NeedsTarget++
	}
	return true
}

func countBucket(l *Listing, p Proposal) {
	switch p.Bucket {
	case BucketInstall:
		l.Counts.Install++
		if p.BulkSafe {
			l.Counts.BulkSafe++
		}
	case BucketCannot:
		l.Counts.Cannot++
	}
}

var stateErrLogged string

func noteStateReadError(err error) {
	if err == nil {
		stateErrLogged = ""
		return
	}
	if msg := err.Error(); msg != stateErrLogged {
		stateErrLogged = msg
		log.Printf("ruleinbox: state.json cannot be read, the backfill is skipped and nothing is written: %v", err)
	}
}

func scanLocked(cfg Config) ([]Proposal, error) {
	if cfg.RulesDir == "" || cfg.StateDir == "" {
		return nil, fmt.Errorf("ruleinbox: RulesDir and StateDir are required")
	}
	dirs := stagingDirs(cfg)
	staged, threads := listStaged(dirs)
	scopeStats := listScope(cfg.ScopeDirs)
	key := signature(cfg, dirs, staged, scopeStats, threads)
	if cache.key == key && cache.all != nil {
		return cache.all, nil
	}
	scope := newScopeIndex(scopeStats)
	st, serr := loadStateStrict(cfg.StateDir)
	if serr != nil {
		st = normalizeState(stateDoc{})
	}
	noteStateReadError(serr)
	all, hiddenIDs := planStaged(cfg, scope, staged)
	markDismissed(all, st.Dismissed)
	all, folded := mergeDuplicates(all)
	hiddenIDs = append(hiddenIDs, folded...)
	setProposedAt(all, threads)
	sortProposals(all)
	triageWith(all, triageState{installed: st.Installed, restored: st.Restored, root: cfg.ProjectRoot})
	if serr == nil && backfillInstalled(cfg, &st, all) {
		return scanLocked(cfg)
	}
	markRead(all, st.Read)
	for i := range all {
		th := buildThread(&all[i])
		all[i].Thread = infoOf(th)
		all[i].Author = threadAuthor(th)
	}
	rememberAll(all)
	for _, id := range hiddenIDs {
		delete(known, id)
	}
	cache.key, cache.all, cache.list = key, all, summarize(all)
	cache.list.PartialArchives = partialArchives(st.Archived, stagingDirs(cfg))
	return all, nil
}

func markDismissed(all []Proposal, dismissed map[string]int64) {
	for i := range all {
		if _, hidden := dismissed[all[i].ID]; hidden {
			all[i].textApplied = all[i].Status == StatusApplied
			all[i].Status = StatusDismissed
		}
	}
}

func sortProposals(all []Proposal) {
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].ProposedAt != all[j].ProposedAt {
			return all[i].ProposedAt > all[j].ProposedAt
		}
		if all[i].CreatedAt != all[j].CreatedAt {
			return all[i].CreatedAt > all[j].CreatedAt
		}
		return all[i].Source < all[j].Source
	})
}

func planFile(cfg Config, scope *scopeIndex, f fileStat) planned {
	planFileCalls.Add(1)
	mtimeMs := f.mtime / 1e6
	if f.size > MaxFileBytes {
		return invalidPlan(f, mtimeMs, fmt.Sprintf("file exceeds %d bytes", MaxFileBytes))
	}
	data, _, err := readSafe(f.path, MaxFileBytes)
	if err != nil {
		return invalidPlan(f, mtimeMs, "cannot read file: "+err.Error())
	}
	if len(data) > MaxFileBytes {
		return invalidPlan(f, mtimeMs, fmt.Sprintf("file exceeds %d bytes", MaxFileBytes))
	}
	pl := buildPlan(cfg, scope, f.path, data, mtimeMs)
	if pl.prop.Status == StatusPending {
		if verr := validateFull(pl.prop.Target, pl.newContent); verr != nil {
			pl.prop.Status = StatusInvalid
			pl.prop.Error = "the install would fail: " + verr.Error()
		} else {
			pl.prop.BulkSafe = pl.bulkWhy == ""
			pl.prop.ReviewRequired = !pl.prop.BulkSafe
		}
	}
	classify(&pl)
	pl.hidden = askItem(f.path, pl)
	return pl
}

func invalidPlan(f fileStat, mtimeMs int64, msg string) planned {
	id := proposalID(f.path, []byte(fmt.Sprintf("%d", f.size)))
	pl := planned{prop: Proposal{
		ID: id, SHA: "", Source: f.path, Status: StatusInvalid, CreatedAt: mtimeMs,
		Blocks: []Block{}, Error: msg,
	}, hidden: askNamed(f.path)}
	classify(&pl)
	return pl
}

func classify(pl *planned) {
	var changed map[string]bool
	if len(pl.prop.Blocks) > 0 {
		changed = map[string]bool{}
		for _, id := range changedIDs(pl.prop.Blocks) {
			changed[id] = true
		}
		if len(changed) == 0 {
			changed = nil
		}
	}
	pl.prop.Risk, _, pl.prop.Category = assess(pl.staged, changed)
	if pl.prop.Status == StatusPending && pl.bulkWhy != "" {
		pl.prop.BulkWhy = pl.bulkWhy
	}
}

func rememberAll(all []Proposal) {
	if len(known)+len(all) > maxKnownIDs {
		known = make(map[string]string, len(all))
	}
	for _, p := range all {
		known[p.ID] = p.Source
	}
}

func invalidate() {
	cache.key, cache.all, cache.list = "", nil, Listing{}
	gen++
}
