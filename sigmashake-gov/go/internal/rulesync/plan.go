package rulesync

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/db"
)

type PlanOptions struct {
	PreserveExisting bool
	NoPrune          bool
	KeepSources      []string
	KeepRuleIDs      []string
}

type Plan struct {
	Effective    []db.Rule
	Upserts      []db.Rule
	Deletes      []string
	Rejected     []string
	Warnings     []string
	FileUpserted int
	Kept         []string
}

func PlanReconcile(rows, fileRules []db.Rule, scopeDirs []string, opts PlanOptions) Plan {
	var plan Plan
	fileRules, plan.Warnings = guardFleetOwned(rows, fileRules, scopeDirs)
	existing := planExistingIDs(rows, opts)

	accepted, incoming, fromFiles := planAcceptFileRules(&plan, fileRules)
	accepted = planAddKernelRows(&plan, accepted, incoming, len(fileRules))

	humanOwned := planHumanOwnedIDs(rows)
	toDelete, kept, pruneWarn := planPrune(rows, scopeDirs, incoming, humanOwned, opts)
	plan.Kept = kept
	plan.Warnings = append(plan.Warnings, pruneWarn...)

	planCarryWaivers(rows, accepted, fromFiles)

	for _, r := range accepted {
		if opts.PreserveExisting && existing[r.ID] {
			continue
		}
		plan.Upserts = append(plan.Upserts, r)
		if fromFiles[r.ID] {
			plan.FileUpserted++
		}
	}
	plan.Deletes = toDelete
	plan.Effective = applyPlan(rows, plan.Deletes, plan.Upserts)
	return plan
}

func planExistingIDs(rows []db.Rule, opts PlanOptions) map[string]bool {
	existing := map[string]bool{}
	if opts.PreserveExisting {
		for _, row := range rows {
			existing[row.ID] = true
		}
	}
	return existing
}

func planAcceptFileRules(plan *Plan, fileRules []db.Rule) (accepted []db.Rule, incoming, fromFiles map[string]bool) {
	accepted = make([]db.Rule, 0, len(fileRules)+len(KernelRuleIDs))
	incoming = make(map[string]bool, len(fileRules))
	fromFiles = make(map[string]bool, len(fileRules))
	for _, r := range fileRules {
		if reason := RejectReason(r); reason != "" {
			plan.Rejected = append(plan.Rejected, r.ID+": "+reason)
			continue
		}
		accepted = append(accepted, r)
		incoming[r.ID] = true
		fromFiles[r.ID] = true
	}
	return accepted, incoming, fromFiles
}

func planAddKernelRows(plan *Plan, accepted []db.Rule, incoming map[string]bool, fileCount int) []db.Rule {
	kernelRows, kerr := KernelDBRules()
	if kerr != nil {
		plan.Warnings = append(plan.Warnings, "kernel parse: "+kerr.Error())
	}
	for _, kr := range kernelRows {
		if incoming[kr.ID] {
			continue
		}
		accepted = append(accepted, kr)
		incoming[kr.ID] = true
	}
	if fileCount == 0 {
		plan.Warnings = append(plan.Warnings,
			"rules directory empty or produced no gating rules — sealed kernel rows retained")
	}
	return accepted
}

func planHumanOwnedIDs(rows []db.Rule) map[string]bool {
	humanOwned := map[string]bool{}
	for _, row := range rows {
		if strings.EqualFold(strings.TrimSpace(row.Decision), "allow") {
			humanOwned[row.ID] = true
		}
	}
	return humanOwned
}

func planCarryWaivers(rows, accepted []db.Rule, fromFiles map[string]bool) {
	waivers := make(map[string]*string, len(rows))
	for _, row := range rows {
		if row.ExceptionsJSON != nil && optJSON(row.ExceptionsJSON) != "" {
			waivers[row.ID] = row.ExceptionsJSON
		}
	}
	for i, r := range accepted {
		if !fromFiles[r.ID] || IsKernelID(r.ID) || optJSON(r.ExceptionsJSON) != "" {
			continue
		}
		if w, ok := waivers[r.ID]; ok {
			accepted[i].ExceptionsJSON = w
		}
	}
}

func guardFleetOwned(rows, fileRules []db.Rule, scopeDirs []string) (kept []db.Rule, warnings []string) {
	if touchesFleetRoot(scopeDirs) {
		return fileRules, nil
	}
	fleet := newFleetRootResolver()
	owned := fleetOwnedIDsWith(rows, fleet)
	if len(owned) == 0 {
		return fileRules, nil
	}
	kept = make([]db.Rule, 0, len(fileRules))
	for _, r := range fileRules {
		if owned[r.ID] && !IsKernelID(r.ID) && !fleetSourced(fleet, r) {
			warnings = append(warnings, "kept fleet rule "+r.ID+": a local rule with the same id is ignored")
			continue
		}
		kept = append(kept, r)
	}
	return kept, warnings
}

func fleetSourced(fleet *fleetRootResolver, r db.Rule) bool {
	return r.SourceFile != nil && fleet.under(*r.SourceFile)
}

type pruneCtx struct {
	incoming, humanOwned map[string]bool
	queued               map[string]bool
	keepIDs              map[string]bool
	kept                 []string
	keptSeen             map[string]bool
}

func (c *pruneCtx) keepBack(id string) bool {
	if !c.keepIDs[id] {
		return false
	}
	if !c.keptSeen[id] {
		c.keptSeen[id] = true
		c.kept = append(c.kept, id)
	}
	return true
}

func (c *pruneCtx) orphans(rows []db.Rule, scopeDirs []string) (ids, warnings []string) {
	for _, id := range fileBackedIDsInScopeRows(rows, scopeDirs) {
		if c.incoming[id] || c.humanOwned[id] {
			continue
		}
		if IsKernelID(id) {
			warnings = append(warnings, "refusing to prune sealed kernel rule "+id)
			continue
		}
		if c.keepBack(id) {
			continue
		}
		c.queued[id] = true
		ids = append(ids, id)
	}
	return ids, warnings
}

func (c *pruneCtx) dangling(rows []db.Rule) (ids, warnings []string) {
	for _, d := range danglingRows(rows) {
		id := d[0]
		if c.queued[id] || c.incoming[id] || c.humanOwned[id] || IsKernelID(id) || c.keepBack(id) {
			continue
		}
		c.queued[id] = true
		ids = append(ids, id)
		warnings = append(warnings, "pruned "+id+": source file gone ("+d[1]+")")
	}
	return ids, warnings
}

func planPrune(rows []db.Rule, scopeDirs []string, incoming, humanOwned map[string]bool, opts PlanOptions) (deletes, kept, warnings []string) {
	c := &pruneCtx{
		incoming:   incoming,
		humanOwned: humanOwned,
		queued:     map[string]bool{},
		keepIDs:    keptRowIDs(rows, opts),
		keptSeen:   map[string]bool{},
	}
	deletes, warnings = c.orphans(rows, scopeDirs)
	danglingIDs, danglingWarn := c.dangling(rows)
	if opts.NoPrune {
		return nil, nil, warnings
	}
	deletes = append(deletes, danglingIDs...)
	warnings = append(warnings, danglingWarn...)
	if len(c.kept) == 0 {
		return deletes, nil, warnings
	}
	sort.Strings(c.kept)
	return deletes, c.kept, append(warnings, fmt.Sprintf(
		"kept %d rule rows of a rules file or dir that was refused or could not be read (not pruned): %s",
		len(c.kept), strings.Join(c.kept, ", ")))
}

func applyPlan(rows []db.Rule, deletes []string, upserts []db.Rule) []db.Rule {
	gone := make(map[string]bool, len(deletes))
	for _, id := range deletes {
		gone[id] = true
	}
	out := make([]db.Rule, 0, len(rows)+len(upserts))
	at := make(map[string]int, len(rows)+len(upserts))
	for _, r := range rows {
		if gone[r.ID] {
			continue
		}
		at[r.ID] = len(out)
		out = append(out, r)
	}
	for _, r := range upserts {
		if i, ok := at[r.ID]; ok {
			out[i] = r
			continue
		}
		at[r.ID] = len(out)
		out = append(out, r)
	}
	return out
}

func keptRowIDs(rows []db.Rule, opts PlanOptions) map[string]bool {
	out := rowsOfKeptSources(rows, opts.KeepSources)
	if len(opts.KeepRuleIDs) == 0 {
		return out
	}
	if out == nil {
		out = map[string]bool{}
	}
	for _, id := range opts.KeepRuleIDs {
		out[id] = true
	}
	return out
}

func rowsOfKeptSources(rows []db.Rule, keep []string) map[string]bool {
	if len(keep) == 0 {
		return nil
	}
	keys := keepKeysOf(keep)
	out := map[string]bool{}
	for _, r := range rows {
		if r.SourceFile == nil || *r.SourceFile == "" {
			continue
		}
		raw, real := cleanAbs(*r.SourceFile), keyOfPath(*r.SourceFile)
		for _, k := range keys {
			if k.matches(raw, real) {
				out[r.ID] = true
				break
			}
		}
	}
	return out
}

type keepKey struct {
	raw, real string
	link      bool
}

func keepKeysOf(keep []string) []keepKey {
	keys := make([]keepKey, 0, len(keep))
	for _, k := range keep {
		if strings.TrimSpace(k) == "" {
			continue
		}
		raw := cleanAbs(k)
		fi, err := os.Lstat(raw)
		keys = append(keys, keepKey{raw, keyOfPath(k), err == nil && fi.Mode()&os.ModeSymlink != 0})
	}
	return keys
}

func (k keepKey) matches(raw, real string) bool {
	if underDirMode(raw, k.raw, foldsCase) {
		return true
	}
	return !k.link && underDirMode(real, k.real, foldsCase)
}

func keyOfPath(p string) string {
	if real, err := resolveReal(p); err == nil {
		return real
	}
	return cleanAbs(p)
}

func cleanScopeDir(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	return filepath.Clean(abs)
}

func cleanScopeDirs(scopeDirs []string) []string {
	out := make([]string, 0, len(scopeDirs))
	for _, d := range scopeDirs {
		if strings.TrimSpace(d) == "" {
			continue
		}
		out = append(out, cleanScopeDir(d))
	}
	return out
}

func fileBackedIDsInScopeRows(rows []db.Rule, scopeDirs []string) []string {
	cleanDirs := cleanScopeDirs(scopeDirs)
	var ids []string
	for _, r := range rows {
		if sourceUnderScope(r.SourceFile, cleanDirs) {
			ids = append(ids, r.ID)
		}
	}
	return ids
}

func sourceUnderScope(sourceFile *string, cleanDirs []string) bool {
	if sourceFile == nil || *sourceFile == "" {
		return false
	}
	fileAbs := cleanScopeDir(*sourceFile)
	for _, d := range cleanDirs {
		if fileAbs == d || strings.HasPrefix(fileAbs, d+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func danglingRows(rows []db.Rule) [][2]string {
	var out [][2]string
	for _, r := range rows {
		if r.SourceFile == nil || *r.SourceFile == "" {
			continue
		}
		src := *r.SourceFile
		if !filepath.IsAbs(src) {
			continue
		}
		if _, serr := os.Stat(src); errors.Is(serr, fs.ErrNotExist) {
			out = append(out, [2]string{r.ID, src})
		}
	}
	return out
}

func SavedFileWins(src, savedPath string) bool {
	return SavedFileWinsIn(src, savedPath, DefaultLoadDirs())
}

func LoadDirsWithServeDir(serveDir string) []string {
	dirs := DefaultLoadDirs()
	if serveDir == "" || loadRank(serveDir, dirs) >= 0 {
		return dirs
	}
	out := make([]string, 0, len(dirs)+1)
	out = append(out, dirs[:2]...)
	out = append(out, serveDir)
	return append(out, dirs[2:]...)
}

func SavedFileWinsIn(src, savedPath string, dirs []string) bool {
	if src == "" || !filepath.IsAbs(src) {
		return true
	}
	srcAbs, savedAbs := cleanAbs(src), cleanAbs(savedPath)
	if srcAbs == savedAbs {
		return true
	}
	if _, err := os.Stat(srcAbs); err != nil {
		return errors.Is(err, fs.ErrNotExist)
	}
	srcRank, savedRank := loadRank(srcAbs, dirs), loadRank(savedAbs, dirs)
	switch {
	case srcRank < 0:
		return true
	case savedRank < 0:
		return false
	case srcRank != savedRank:
		return savedRank > srcRank
	}
	return walkPathLess(srcAbs, savedAbs)
}

func loadRank(path string, dirs []string) int {
	for i, d := range dirs {
		if underDir(path, d) {
			return i
		}
	}
	return -1
}

func walkPathLess(a, b string) bool {
	ae := strings.Split(a, string(filepath.Separator))
	be := strings.Split(b, string(filepath.Separator))
	for i := 0; i < len(ae) && i < len(be); i++ {
		if ae[i] != be[i] {
			return ae[i] < be[i]
		}
	}
	return len(ae) < len(be)
}
