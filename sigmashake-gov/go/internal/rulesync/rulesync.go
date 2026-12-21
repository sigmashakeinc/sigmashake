package rulesync

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/rulechain"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
)

var lastAppliedUnixMs atomic.Int64

func LastAppliedUnixMs() int64 { return lastAppliedUnixMs.Load() }

type Result struct {
	Upserted       int
	Pruned         []string
	Warnings       []string
	Rejected       []string
	FileErrors     []string
	Invalid        []*rules.RuleError
	AppliedUnixMs  int64
	LiveCount      int
	RejectedAllow  int
	RejectedKernel int
	RefusedUnsafe  []string
}

func ProjectRulesDir() string {
	return guardTestRulesDir(resolveProjectRulesDir())
}

func resolveProjectRulesDir() string {
	if td := os.Getenv("SIGMASHAKE_TEST_DIR"); td != "" {
		return filepath.Join(td, ".sigmashake", "rules")
	}
	cwd, _ := os.Getwd()
	home := resolvedHome()
	stop := ancestorStopDir(cwd, home)
	stopAtHome := stop != ""
	ancStop := ancestorCheckStop(cwd, stop)
	dir := cwd
	for i := 0; i < 50; i++ {
		atHome := home != "" && sameDirKey(cleanDirKey(dir), home)
		if sharedWritableDir(dir) {
			warnRefusedOnce("shared:"+dir, "project rules walk stopped at "+dir+": it is writable by every user and has the sticky bit")
			break
		}
		if candidate, ok := trustedRulesDirIn(dir, ancStop); ok {
			return walkHit(candidate, atHome)
		}
		parent := filepath.Dir(dir)
		if parent == dir || (stopAtHome && atHome) {
			break
		}
		dir = parent
	}
	return config.Path("rules")
}

func ancestorStopDir(cwd, home string) string {
	if home != "" && underDirMode(cleanDirKey(cwd), home, foldsCase) {
		return home
	}
	return ""
}

func resolvedHome() string {
	if h := config.Home(); h != "" {
		return cleanDirKey(h)
	}
	return ""
}

func trustedRulesDirIn(dir, stop string) (string, bool) {
	candidate := filepath.Join(dir, ".sigmashake", "rules")
	fi, err := os.Stat(candidate)
	if err != nil || !fi.IsDir() {
		return candidate, false
	}
	if !candidateTrusted(candidate) {
		reason := refusalReason(candidate)
		if reason == "" {
			reason = candidate + " is not trusted"
		}
		warnRefusedOnce(candidate, "project rules dir skipped: "+reason)
		return candidate, false
	}
	if reason := ancestorRefusal(candidate, stop); reason != "" {
		warnRefusedOnce(candidate, "project rules dir "+candidate+" skipped: "+reason)
		return candidate, false
	}
	return candidate, true
}

var refusalWriter io.Writer = os.Stderr

var refusedWarned sync.Map

func warnRefusedOnce(key, msg string) {
	if _, dup := refusedWarned.LoadOrStore(key, struct{}{}); dup {
		return
	}
	fmt.Fprintln(refusalWriter, "ssg: "+msg)
}

func walkHit(candidate string, atHome bool) string {
	if atHome || TouchesFleetRootResolved(candidate) {
		return config.Path("rules")
	}
	return candidate
}

func PolicyUserRulesDir() string {
	return config.Path("policy", "user")
}

func DefaultScopeDirs() []string {
	return []string{PolicyUserRulesDir(), ProjectRulesDir()}
}

func LoadGatingRules(rulesDir string, verbose bool) []db.Rule {
	out, skipped := loadGatingRules(rulesDir)
	warnSkipped(skipped)
	_ = verbose
	return out
}

func warnSkipped(skipped []string) {
	for _, msg := range skipped {
		fmt.Fprintln(os.Stderr, msg)
	}
}

func loadGatingRules(rulesDir string) ([]db.Rule, []string) {
	out, skipped, _ := loadGatingRulesDetailed(rulesDir)
	return out, skipped
}

func loadGatingRulesDetailed(rulesDir string) (out []db.Rule, skipped, unread []string) {
	l := loadGatingRulesKept(rulesDir)
	return l.out, l.skipped, l.unread
}

func loadGatingRulesKept(rulesDir string) *rulesLoad {
	return scanRulesDir(rulesDir, false)
}

func scanRulesDir(rulesDir string, quiet bool) *rulesLoad {
	return scanRulesDirOpts(rulesDir, quiet, false)
}

func loadGatingRulesKeptOpts(rulesDir string, refuseUnsafe bool) *rulesLoad {
	return scanRulesDirOpts(rulesDir, false, refuseUnsafe)
}

func scanRulesDirOpts(rulesDir string, quiet, refuseUnsafe bool) *rulesLoad {
	l := &rulesLoad{quiet: quiet, refuseUnsafe: refuseUnsafe}
	if rulesDir == "" {
		return l
	}
	if _, err := os.Stat(rulesDir); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			l.markUnread(rulesDir, fmt.Sprintf("rules dir %s unreadable: %v", rulesDir, err))
		}
		return l
	}
	_ = filepath.WalkDir(rulesDir, l.visit)
	return l
}

type rulesLoad struct {
	out             []db.Rule
	skipped, unread []string
	invalid         []*rules.RuleError
	keep            []string
	keepIDs         []string
	refusedUnsafe   []string
	refusedFiles    []string
	refuseUnsafe    bool
	quiet           bool
}

func (l *rulesLoad) addUnknown(o *rulesLoad) {
	l.unread = append(l.unread, o.unread...)
	l.keep = append(l.keep, o.keep...)
	l.keepIDs = append(l.keepIDs, o.keepIDs...)
}

func (l *rulesLoad) markUnread(path, msg string) {
	l.unread = append(l.unread, msg)
	l.keep = append(l.keep, path)
	l.invalid = append(l.invalid, unreadError(path, msg))
}

func unreadError(path, msg string) *rules.RuleError {
	return &rules.RuleError{
		File: path, Code: CodeFileUnreadable, Message: msg,
		Hint: "its rules are not loaded; make the file or dir owned by you and not writable by others",
	}
}

func (l *rulesLoad) visit(path string, d fs.DirEntry, werr error) error {
	if werr != nil {
		l.markUnread(path, fmt.Sprintf("%s unreadable: %v", path, werr))
		return nil
	}
	isRules := !d.IsDir() && strings.HasSuffix(d.Name(), ".rules")
	if !d.IsDir() && !isRules {
		return nil
	}
	if msg, refused := refuseEntry(path, l.quiet); refused {
		l.markUnread(path, msg)
		if d.IsDir() {
			return fs.SkipDir
		}
		return nil
	}
	if isRules {
		l.loadFile(path)
	}
	return nil
}

func (l *rulesLoad) loadFile(path string) {
	fl := loadRulesFileDetailed(path)
	if l.refuseUnsafe {
		var msgs []string
		for _, r := range fl.rules {
			//goperf:ignore GP003 one rule yields a variable number of unsafe-pattern messages, so the count is not known before the loop
			msgs = append(msgs, rulechain.UnsafePatternMessagesFromGroupsJSON(r.ID, r.Groups)...)
		}
		if len(msgs) > 0 {
			for _, m := range msgs {
				l.refusedUnsafe = append(l.refusedUnsafe, path+": "+m)
				l.refusedFiles = append(l.refusedFiles, path)
			}
			l.unread = append(l.unread, fmt.Sprintf("%s refused: unsafe pattern", path))
			l.keep = append(l.keep, path)
			l.skipped = append(l.skipped, fl.skipped...)
			l.invalid = append(l.invalid, fl.invalid...)
			return
		}
	}
	l.out = append(l.out, fl.rules...)
	l.skipped = append(l.skipped, fl.skipped...)
	l.invalid = append(l.invalid, fl.invalid...)
	l.keepIDs = append(l.keepIDs, fl.skippedIDs...)
	l.unread = append(l.unread, fl.unread...)
	for _, msg := range fl.unread {
		l.invalid = append(l.invalid, unreadError(path, msg))
	}
	if len(fl.unread) > 0 || len(fl.invalid) > 0 {
		l.keep = append(l.keep, path)
	}
}

func refuseEntry(path string, quiet bool) (msg string, refused bool) {
	reason := entryRefusal(path)
	if reason == "" {
		return "", false
	}
	if !quiet {
		warnRefusedOnce("entry:"+path, "rules entry skipped: "+reason)
	}
	return fmt.Sprintf("%s refused: %s", path, reason), true
}

type fileLoad struct {
	rules       []db.Rule
	skipped     []string
	invalid     []*rules.RuleError
	unread      []string
	skippedIDs  []string
	parseFailed bool
}

var parsedToDBFor = parsedToDB

func loadRulesFileDetailed(path string) fileLoad {
	data, readErr := os.ReadFile(path)
	if readErr != nil {
		return fileLoad{unread: []string{fmt.Sprintf("%s unreadable: %v", path, readErr)}}
	}
	parsed, bad, whole := rules.ParseLenient(string(data), path, rules.HeaderVersion(string(data)) == 2)
	var fl fileLoad
	fl.invalid = bad
	for i, re := range bad {
		switch {
		case whole && i == len(bad)-1:
			fl.skipped = append(fl.skipped, fmt.Sprintf("Skipped unparseable rule file %s: %s", path, rulechain.ErrorText(re)))
			fl.parseFailed = true
		case re.RuleID == "":
			fl.skipped = append(fl.skipped, fmt.Sprintf("Skipped data block in %s: %s", path, rulechain.ErrorText(re)))
		default:
			fl.skipped = append(fl.skipped, fmt.Sprintf("Skipped rule %q in %s: %s", re.RuleID, path, rulechain.ErrorText(re)))
		}
	}
	for _, pr := range parsed {
		if pr.Ambient {
			continue
		}
		r, derr := parsedToDBFor(pr)
		if derr != nil {
			fl.skipped = append(fl.skipped, fmt.Sprintf("Skipped rule %q in %s: %v", pr.ID, path, derr))
			fl.skippedIDs = append(fl.skippedIDs, pr.ID)
			fl.invalid = append(fl.invalid, &rules.RuleError{
				File: path, Line: pr.StartLine, RuleID: pr.ID, Code: CodeRuleConvert,
				Message: derr.Error(), Hint: "fix the rule, then run ssg lint",
			})
			continue
		}
		fl.rules = append(fl.rules, r)
	}
	return fl
}

func LoadRulesFile(path string) ([]db.Rule, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	rows, err := LoadRulesTextRows(data, path)
	if err != nil {
		return nil, err
	}
	out := make([]db.Rule, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.Rule)
	}
	return out, nil
}

func LoadFileBacked() []db.Rule {
	var out []db.Rule
	out = append(out, LoadGatingRules(PolicyUserRulesDir(), false)...)
	out = append(out, LoadGatingRules(ProjectRulesDir(), false)...)
	return out
}

type Options struct {
	PreserveExisting     bool
	RefuseUnsafePatterns bool
	NoPrune              bool

	stamps map[string]string

	keepSources []string
	keepIDs     []string
}

func Reconcile(database *db.DB, scopeDirs []string) (Result, error) {
	return ReconcileWithOptions(database, scopeDirs, Options{})
}

func ReconcileWithOptions(database *db.DB, scopeDirs []string, opts Options) (Result, error) {
	if len(scopeDirs) == 0 {
		return ReconcileScoped(database, DefaultLoadDirs(), DefaultPruneScope(), opts)
	}
	return ReconcileScoped(database, scopeDirs, scopeDirs, opts)
}

func ReconcileScoped(database *db.DB, loadDirs, pruneScope []string, opts Options) (Result, error) {
	var stamps map[string]string
	if !opts.PreserveExisting && !opts.NoPrune {
		stamps = scopeFingerprints(nonFleetDirs(loadDirs))
	}
	ld := loadReconcileDirs(loadDirs, opts.RefuseUnsafePatterns)
	warnSkipped(ld.skipped)
	if len(ld.skipped) > 0 || len(ld.unknown.unread) > 0 {
		stamps = nil
	}
	opts.stamps = stamps
	opts.keepSources = ld.unknown.keep
	opts.keepIDs = ld.unknown.keepIDs
	res, err := reconcileRules(database, ld.fileRules, pruneScope, opts)
	res.FileErrors = ld.skipped
	res.Invalid = ld.invalid
	res.RefusedUnsafe = ld.refusedUnsafe
	if len(ld.refusedUnsafe) > 0 && database != nil {
		annotateRefusedUnsafe(database, &res, ld.refusedFiles)
	}
	for _, reason := range ld.bundleRejected {
		res.Rejected = append(res.Rejected, reason)
		countReject(&res, reason)
	}
	return res, err
}

func nonFleetDirs(loadDirs []string) []string {
	var out []string
	for _, d := range loadDirs {
		if !underFleetRoot(d) {
			out = append(out, d)
		}
	}
	return out
}

type reconcileLoad struct {
	fileRules      []db.Rule
	skipped        []string
	invalid        []*rules.RuleError
	bundleRejected []string
	refusedUnsafe  []string
	refusedFiles   []string
	unknown        rulesLoad
}

func loadReconcileDirs(loadDirs []string, refuseUnsafe bool) *reconcileLoad {
	ld := &reconcileLoad{}
	for _, d := range loadDirs {
		l := loadGatingRulesKeptOpts(d, refuseUnsafe)
		ld.refusedUnsafe = append(ld.refusedUnsafe, l.refusedUnsafe...)
		ld.refusedFiles = append(ld.refusedFiles, l.refusedFiles...)
		ld.fileRules = append(ld.fileRules, l.out...)
		ld.skipped = append(ld.skipped, l.skipped...)
		ld.invalid = append(ld.invalid, l.invalid...)
		ld.unknown.addUnknown(l)
		bundleRules, bundleErrs, rej, unloaded, bundleInvalid := loadFleetBundlesInvalid(d)
		ld.fileRules = append(ld.fileRules, bundleRules...)
		ld.skipped = append(ld.skipped, bundleErrs...)
		ld.invalid = append(ld.invalid, bundleInvalid...)
		ld.bundleRejected = append(ld.bundleRejected, rej...)
		ld.unknown.keep = append(ld.unknown.keep, unloaded...)
		ld.unknown.keep = append(ld.unknown.keep, previousVersionKeep(d, unloaded)...)
	}
	return ld
}

func annotateRefusedUnsafe(database *db.DB, res *Result, refusedFiles []string) {
	have := map[string]bool{}
	if rows, lerr := database.ListRules(context.Background()); lerr == nil {
		for _, r := range rows {
			if r.SourceFile != nil {
				have[*r.SourceFile] = true
			}
		}
	}
	for i := range res.RefusedUnsafe {
		if have[refusedFiles[i]] {
			res.RefusedUnsafe[i] += " [last-good rows kept]"
		} else {
			res.RefusedUnsafe[i] += " [no rows loaded for this file]"
		}
	}
}

func countReject(res *Result, reason string) {
	switch {
	case strings.Contains(reason, "sealed kernel rule"):
		res.RejectedKernel++
	case strings.Contains(reason, "file-backed ALLOW rejected"):
		res.RejectedAllow++
	}
}

func ReconcileRules(database *db.DB, fileRules []db.Rule, scopeDirs []string) (Result, error) {
	return reconcileRules(database, fileRules, scopeDirs, Options{})
}

func reconcileRules(database *db.DB, fileRules []db.Rule, scopeDirs []string, opts Options) (Result, error) {
	res := Result{}
	if database == nil {
		return res, fmt.Errorf("rulesync: database is nil")
	}
	ctx := context.Background()
	rows, lerr := database.ListRules(ctx)
	if lerr != nil {
		return res, lerr
	}
	plan := PlanReconcile(rows, fileRules, scopeDirs, PlanOptions{
		PreserveExisting: opts.PreserveExisting,
		NoPrune:          opts.NoPrune,
		KeepSources:      opts.keepSources,
		KeepRuleIDs:      opts.keepIDs,
	})
	warnKeptRows(plan.Kept)
	res.Rejected = plan.Rejected
	for _, reason := range plan.Rejected {
		countReject(&res, reason)
	}
	res.Warnings = append(res.Warnings, plan.Warnings...)

	if err := applyPlanTx(ctx, database, plan, opts.stamps); err != nil {
		return res, err
	}

	live := 0
	if rows, lerr := database.ListRules(ctx); lerr == nil {
		live = len(rows)
	}
	now := time.Now().UnixMilli()
	lastAppliedUnixMs.Store(now)
	res.Upserted = plan.FileUpserted
	res.Pruned = plan.Deletes
	res.AppliedUnixMs = now
	res.LiveCount = live
	return res, nil
}

func applyPlanTx(ctx context.Context, database *db.DB, plan Plan, stamps map[string]string) error {
	tx, terr := database.SQLDB().BeginTx(ctx, nil)
	if terr != nil {
		return terr
	}
	defer func() { _ = tx.Rollback() }()
	if err := applyPlanWrites(ctx, tx, plan, stamps); err != nil {
		return err
	}
	return tx.Commit()
}

func applyPlanWrites(ctx context.Context, tx *sql.Tx, plan Plan, stamps map[string]string) error {
	for _, id := range plan.Deletes {
		if _, err := tx.ExecContext(ctx, `DELETE FROM rules WHERE id = ?`, id); err != nil {
			return err
		}
	}
	for _, r := range plan.Upserts {
		if err := db.UpsertRuleTx(ctx, tx, r); err != nil {
			return err
		}
	}
	if len(stamps) > 0 {
		if err := writeScopeStampsTx(ctx, tx, stamps, time.Now().UnixMilli()); err != nil {
			return err
		}
	}
	return nil
}

func warnKeptRows(kept []string) {
	if len(kept) == 0 {
		return
	}
	warnRefusedOnce("keep:"+strings.Join(kept, ","), fmt.Sprintf(
		"kept %d rule rows of a rules file or dir that was refused or could not be read (not pruned): %s",
		len(kept), strings.Join(kept, ", ")))
}

func FileBackedIDs(database *db.DB) ([]string, error) {
	rows, err := database.SQLDB().QueryContext(context.Background(),
		`SELECT id FROM rules WHERE source_file IS NOT NULL AND source_file != ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func fleetOwnedIDs(rows []db.Rule) map[string]bool {
	return fleetOwnedIDsWith(rows, newFleetRootResolver())
}

func fleetOwnedIDsWith(rows []db.Rule, fleet *fleetRootResolver) map[string]bool {
	out := map[string]bool{}
	for _, r := range rows {
		if r.SourceFile == nil || *r.SourceFile == "" {
			continue
		}
		src := *r.SourceFile
		if !filepath.IsAbs(src) || !fleet.under(src) {
			continue
		}
		if _, serr := os.Stat(src); serr == nil {
			out[r.ID] = true
		}
	}
	return out
}

func FileBackedIDsInScope(database *db.DB, scopeDirs []string) ([]string, error) {
	rows, err := database.ListRules(context.Background())
	if err != nil {
		return nil, err
	}
	return fileBackedIDsInScopeRows(rows, scopeDirs), nil
}

func RuleFromBlock(block, sourceFile string) (db.Rule, error) {
	parsed, err := rules.ParseRulesText(block, sourceFile)
	if err != nil {
		return db.Rule{}, fmt.Errorf("parse rule block: %w", err)
	}
	if len(parsed) != 1 {
		return db.Rule{}, fmt.Errorf("rule block holds %d rules, want 1", len(parsed))
	}
	return parsedToDB(parsed[0])
}

func parsedToDB(pr rules.ParsedRule) (db.Rule, error) {
	groupsJSON, err := pr.GroupsJSON()
	if err != nil {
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
	if pr.SourceFile != "" {
		v := pr.SourceFile
		r.SourceFile = &v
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
