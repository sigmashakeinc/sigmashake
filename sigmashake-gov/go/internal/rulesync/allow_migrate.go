package rulesync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/allowrule"
	"github.com/sigmashakeinc/ssg-go/internal/db"
)

type AllowMigration struct {
	IDs     []string
	Files   int
	Rows    int
	Skipped []string
}

var migrateRowHook func(id string)

type migratedFile struct {
	name    string
	migrate func(path string) ([]string, error)
}

var migratedFiles = []migratedFile{
	{"allowlist.rules", allowrule.MigrateAllowRulesFile},
	{"allowed-domains.rules", allowrule.MigrateAllowRulesFile},
	{"allowed-ips.rules", allowrule.MigrateAllowRulesFile},
	{allowrule.GateFileName, allowrule.MigrateGateRulesFile},
}

type migCondition struct {
	Field    string `json:"field"`
	Operator string `json:"operator"`
	Value    string `json:"value"`
	Negate   bool   `json:"negate"`
}

type migGroup struct {
	Conditions []migCondition `json:"conditions"`
}

func decodeMigGroups(groups string) ([]migGroup, error) {
	var out []migGroup
	if err := json.Unmarshal([]byte(groups), &out); err != nil {
		return nil, err
	}
	return out, nil
}

func firstURLRegex(gs []migGroup) (string, bool) {
	for _, g := range gs {
		for _, c := range g.Conditions {
			if c.Field == "input.url" && c.Operator == "REGEX" && !c.Negate {
				return c.Value, true
			}
		}
	}
	return "", false
}

func allowFileCheck(rulesDir, path string) (ok bool, why string) {
	fi, err := os.Lstat(path)
	if err != nil {
		return false, ""
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return false, path + " is a symlink"
	}
	if !fi.Mode().IsRegular() {
		return false, path + " is not a regular file"
	}
	dir, derr := filepath.EvalSymlinks(filepath.Clean(rulesDir))
	real, rerr := filepath.EvalSymlinks(filepath.Clean(path))
	if derr != nil || rerr != nil || filepath.Dir(real) != dir {
		return false, path + " does not resolve inside the rules dir"
	}
	return true, ""
}

func MigrateAllowlist(ctx context.Context, database *db.DB, rulesDir string, gateDirs ...string) (AllowMigration, error) {
	var res AllowMigration
	seen := map[string]bool{}
	migrated := map[string]bool{}
	errs := migrateAllowFiles(rulesDir, gateDirs, &res, seen, migrated)
	if database != nil {
		loadDirs := append([]string{rulesDir}, gateDirs...)
		errs = append(errs, migrateAllowRows(ctx, database, loadDirs, migrated, &res, seen)...)
	}

	for id := range seen {
		res.IDs = append(res.IDs, id)
	}
	sort.Strings(res.IDs)
	return res, errors.Join(errs...)
}

func migrateAllowFiles(rulesDir string, gateDirs []string, res *AllowMigration, seen, migrated map[string]bool) []error {
	var errs []error
	done := map[string]bool{cleanDirKey(rulesDir): true}
	if migrateFilesIn(rulesDir, migratedFiles, res, seen, migrated, &errs) {
		return errs
	}
	for _, dir := range gateDirs {
		key := cleanDirKey(dir)
		if dir == "" || done[key] {
			continue
		}
		done[key] = true
		if migrateFilesIn(dir, gateOnlyFiles, res, seen, migrated, &errs) {
			break
		}
	}
	return errs
}

var gateOnlyFiles = []migratedFile{{allowrule.GateFileName, allowrule.MigrateGateRulesFile}}

func cleanDirKey(dir string) string {
	if real, err := filepath.EvalSymlinks(filepath.Clean(dir)); err == nil {
		return real
	}
	return filepath.Clean(dir)
}

func fileKey(path string) string {
	key := filepath.Join(cleanDirKey(filepath.Dir(path)), filepath.Base(path))
	if foldsCase {
		return strings.ToLower(key)
	}
	return key
}

func migrateFilesIn(dir string, files []migratedFile, res *AllowMigration, seen, migrated map[string]bool, errs *[]error) (stop bool) {
	if TouchesFleetRootResolved(dir) {
		res.Skipped = append(res.Skipped, dir+" touches the fleet rules root")
		return false
	}
	for _, f := range files {
		path := filepath.Join(dir, f.name)
		ok, why := allowFileCheck(dir, path)
		if !ok {
			if why != "" {
				res.Skipped = append(res.Skipped, why)
			}
			continue
		}
		ids, err := f.migrate(path)
		if err != nil {
			*errs = append(*errs, fmt.Errorf("migrate %s: %w", path, err))
			if errors.Is(err, allowrule.ErrLockTimeout) {
				return true
			}
			continue
		}
		migrated[fileKey(path)] = true
		res.Files += len(ids)
		for _, id := range ids {
			seen[id] = true
		}
	}
	return false
}

func migrateAllowRows(ctx context.Context, database *db.DB, loadDirs []string, migrated map[string]bool, res *AllowMigration, seen map[string]bool) []error {
	rows, err := database.ListRules(ctx)
	if err != nil {
		return []error{fmt.Errorf("list rules: %w", err)}
	}
	gate := func(row db.Rule) (db.Rule, bool, error) {
		if !gateRowSourceMigrated(row, loadDirs, migrated) {
			return db.Rule{}, false, nil
		}
		return rewrittenGateRow(row)
	}
	var errs []error
	for _, row := range rows {
		for _, rewrite := range []func(db.Rule) (db.Rule, bool, error){rewrittenAllowRow, gate} {
			if err := migrateRow(ctx, database, row, rewrite, res, seen); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errs
}

func legacyRowMatcher(row db.Rule, have []migGroup) func(legacy string) bool {
	return func(legacy string) bool {
		legacyRow, err := RuleFromBlock(legacy, "")
		if err != nil || legacyRow.Decision != row.Decision || legacyRow.Target != row.Target {
			return false
		}
		want, err := decodeMigGroups(legacyRow.Groups)
		return err == nil && reflect.DeepEqual(want, have)
	}
}

func rewrittenAllowRow(row db.Rule) (current db.Rule, ok bool, err error) {
	if !allowrule.IsManagedAllowID(row.ID) || row.Severity != "info" {
		return db.Rule{}, false, nil
	}
	have, err := decodeMigGroups(row.Groups)
	if err != nil {
		return db.Rule{}, false, nil
	}
	urlRegex, found := firstURLRegex(have)
	if !found {
		return db.Rule{}, false, nil
	}
	_, text, ok := allowrule.RewriteLegacyAllowRule(row.ID, urlRegex, row.Priority, row.Enabled == 1, row.Message, legacyRowMatcher(row, have))
	if !ok {
		return db.Rule{}, false, nil
	}
	current, err = RuleFromBlock(text, "")
	if err != nil {
		return db.Rule{}, false, fmt.Errorf("render %s: %w", row.ID, err)
	}
	return current, true, nil
}

func migrateRow(ctx context.Context, database *db.DB, row db.Rule, rewrite func(db.Rule) (db.Rule, bool, error), res *AllowMigration, seen map[string]bool) error {
	currentRow, ok, err := rewrite(row)
	if err != nil || !ok {
		return err
	}
	if migrateRowHook != nil {
		migrateRowHook(row.ID)
	}
	upd, err := database.SQLDB().ExecContext(ctx,
		`UPDATE rules SET groups = ?, target = ? WHERE id = ? AND groups = ? AND target = ? AND enabled = ? AND priority = ? AND COALESCE(decision, '') = ? AND COALESCE(message, '') = ?`,
		currentRow.Groups, currentRow.Target, row.ID, row.Groups, row.Target, row.Enabled, row.Priority, row.Decision, row.Message)
	if err != nil {
		return fmt.Errorf("update %s: %w", row.ID, err)
	}
	if n, _ := upd.RowsAffected(); n != 1 {
		return nil
	}
	res.Rows++
	seen[row.ID] = true
	return nil
}
