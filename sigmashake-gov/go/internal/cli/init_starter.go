package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/allowrule"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
)

var initStarterPriorHashes = map[string][]string{
	"agent-safety-baseline.rules": {
		"2b0c29da77bf033a09d22fe5db97d02e368fd525a477b4584365d2932ea3ea34",
		"6912e0f19338e831ade9dc502bd22917a86eae15d2c8403dd074c5182fbf43b4",
		"b8c51249318481abb744871c771492036e597142b232c6d750358a10268c40d1",
		"f8988295601ab0300fed103b6d15505d60806a8e65d1d843eeb2db11b0509c29",
	},
}

func initStarterIsPrior(name string, data []byte) bool {
	hashes := initStarterPriorHashes[filepath.Base(name)]
	if len(hashes) == 0 {
		return false
	}
	sum := sha256.Sum256(data)
	got := hex.EncodeToString(sum[:])
	for _, h := range hashes {
		if h == got {
			return true
		}
	}
	return false
}

func initIsRuleBody(path string) bool { return strings.HasSuffix(path, ".rules") }

func initStarterBackup(path string, data []byte) (string, error) {
	for i := 0; i < 100; i++ {
		cand := path + ".bak"
		if i > 0 {
			cand = fmt.Sprintf("%s.bak%d", path, i)
		}
		f, err := os.OpenFile(cand, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, werr := f.Write(data)
		if cerr := f.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			return "", werr
		}
		return cand, nil
	}
	return "", errors.New("no free backup name")
}

func initStarterRefreshPrior(full, content string) (bak string, refreshed bool, err error) {
	if _, listed := initStarterPriorHashes[filepath.Base(full)]; !listed {
		return "", false, nil
	}
	existing, readErr := os.ReadFile(full)
	if readErr != nil || string(existing) == content || !initStarterIsPrior(full, existing) {
		return "", false, nil
	}
	bak, err = initStarterBackup(full, existing)
	if err != nil {
		return "", false, fmt.Errorf("backup of %s failed (replace aborted to avoid data loss): %w", full, err)
	}
	if err = atomicWrite(full, content); err != nil {
		return bak, false, err
	}
	return bak, true, nil
}

const initStarterPendingName = "starter-pending.json"

type initStarterPendingEntry struct {
	Dir           string `json:"dir"`
	NoRules       bool   `json:"no_rules,omitempty"`
	NoSelfProtect bool   `json:"no_self_protect,omitempty"`
}

type initStarterPendingFile struct {
	Projects []initStarterPendingEntry `json:"projects"`
}

func initStarterPendingPath() string { return config.Path(initStarterPendingName) }

func initStarterPendingRead() initStarterPendingFile {
	var p initStarterPendingFile
	raw, err := os.ReadFile(initStarterPendingPath())
	if err != nil {
		return p
	}
	if json.Unmarshal(raw, &p) != nil {
		return initStarterPendingFile{}
	}
	return p
}

func initStarterPendingWrite(p initStarterPendingFile) error {
	path := initStarterPendingPath()
	if len(p.Projects) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return allowrule.WriteFileAtomic(path, append(raw, '\n'), 0o600)
}

func initStarterPendingWithout(projects []initStarterPendingEntry, dir string) []initStarterPendingEntry {
	kept := projects[:0:0]
	for _, old := range projects {
		if old.Dir != dir {
			kept = append(kept, old)
		}
	}
	return kept
}

func initStarterPendingClear(dir string) {
	p := initStarterPendingRead()
	kept := initStarterPendingWithout(p.Projects, dir)
	if len(kept) == len(p.Projects) {
		return
	}
	_ = initStarterPendingWrite(initStarterPendingFile{Projects: kept})
}

func initStarterRuleFiles(noRules, noSelfProtect bool) []initScaffoldFile {
	var out []initScaffoldFile
	for _, f := range initScaffoldFileList(&initFlags{noRules: noRules, noSelfProtect: noSelfProtect}) {
		if initIsRuleBody(f.path) {
			out = append(out, f)
		}
	}
	return out
}

func initStarterWriteRules(dir string, noRules, noSelfProtect bool, w io.Writer) error {
	befores := map[string]manifestSnapshot{}
	var touches []manifestTouch
	var firstErr error
	for _, file := range initStarterRuleFiles(noRules, noSelfProtect) {
		full := filepath.Join(dir, file.path)
		befores[full] = snapshotForManifest(full)
		touches = append(touches, manifestTouch{path: full, source: "core", summary: "Starter rules"})
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			firstErr = errors.Join(firstErr, err)
			continue
		}
		if bak, ok, err := initStarterRefreshPrior(full, file.content); err != nil {
			firstErr = errors.Join(firstErr, err)
			continue
		} else if ok {
			fmt.Fprintf(w, "Backed up %s -> %s\nRefreshed: %s\n", file.path, filepath.Base(bak), file.path)
			continue
		}
		action, err := initWriteScaffoldFile(full, file.content, false)
		if err != nil {
			firstErr = errors.Join(firstErr, err)
			continue
		}
		if action == "created" {
			fmt.Fprintf(w, "Created: %s\n", file.path)
		}
	}
	appendInstallManifest(dir, Version, befores, touches)
	return firstErr
}

func initStarterInstallPending(w io.Writer) {
	p := initStarterPendingRead()
	if len(p.Projects) == 0 {
		return
	}
	var left []initStarterPendingEntry
	for _, e := range p.Projects {
		if !filepath.IsAbs(e.Dir) {
			continue
		}
		if st, err := os.Stat(filepath.Join(e.Dir, ".sigmashake")); err != nil || !st.IsDir() {
			continue
		}
		if err := initStarterWriteRules(e.Dir, e.NoRules, e.NoSelfProtect, w); err != nil {
			fmt.Fprintf(w, "Starter rules: could not finish in %s: %v. Run: ssg init --force\n", e.Dir, err)
			left = append(left, e)
			continue
		}
		initSeedProjectRulesDB(e.Dir, w)
		fmt.Fprintf(w, "Starter rules installed in %s.\n", e.Dir)
	}
	if err := initStarterPendingWrite(initStarterPendingFile{Projects: left}); err != nil {
		fmt.Fprintf(w, "Starter rules: could not update the pending marker: %v\n", err)
	}
}

func initSeedProjectRulesDB(dir string, w io.Writer) {
	database, err := db.Open(config.DBPath())
	if err != nil {
		fmt.Fprintf(w, "Starter rules: could not open the rules database: %v. Run: ssg rule sync\n", err)
		return
	}
	defer database.Close()
	scope := []string{filepath.Join(dir, initDefaultRulesDir)}
	res, err := rulesync.ReconcileWithOptions(database, scope, rulesync.Options{PreserveExisting: true, NoPrune: true})
	if err != nil {
		fmt.Fprintf(w, "Starter rules: could not seed the rules database: %v. Run: ssg rule sync\n", err)
		return
	}
	if res.Upserted > 0 {
		fmt.Fprintf(w, "Rules are live: seeded %d rule(s) into the governance database.\n", res.Upserted)
	}
}

func initStarterNames() []string {
	return []string{"security.rules", "agent-safety-baseline.rules", initSelfProtectionFilename}
}

func doctorStarterParseFailed(rulesDir string) bool {
	if rulesDir == "" {
		return false
	}
	for _, name := range initStarterNames() {
		full := filepath.Join(rulesDir, name)
		if _, err := os.Stat(full); err != nil {
			continue
		}
		if len(lintFile(full).Errors) > 0 {
			return true
		}
	}
	return false
}
