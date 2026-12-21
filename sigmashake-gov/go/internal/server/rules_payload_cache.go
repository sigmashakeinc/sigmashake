package server

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
)

var rulesPayloadMaxBytes = 8 << 20

const (
	rulesPayloadMaxDirs = 8

	rulesViewFull    = ""
	rulesViewNetwork = "network"

	rulesNetworkGateFile = "network-gates.rules"
	rulesGateDomainsID   = "gate-unlisted-domains"
	rulesGateIPsID       = "gate-unlisted-ips"
)

const (
	rulesIPRegexPrefix       = "^https?://"
	rulesIPRegexSuffix       = "(?::[0-9]+)?(?:[/?#]|$)"
	rulesIPRegexSuffixLegacy = "(?:[:/?#]|$)"
)

type rulesFileSet struct {
	Content string        `json:"content"`
	File    string        `json:"file"`
	Rules   []rulesObject `json:"rules"`
}

type rulesPayload struct {
	Files    []string               `json:"files"`
	Invalid  []rulesync.InvalidRule `json:"invalid"`
	Rulesets []rulesFileSet         `json:"rulesets"`
}

type rulesPayloadEntry struct {
	key     string
	full    []byte
	network []byte
}

var rulesPayloadCache = struct {
	mu sync.Mutex
	m  map[string]*rulesPayloadEntry
}{m: map[string]*rulesPayloadEntry{}}

var rulesPayloadScans atomic.Int64

func resolveRulesView(view string) (string, string) {
	switch view {
	case "":
		return rulesViewFull, ""
	case rulesViewNetwork:
		return rulesViewNetwork, ""
	}
	return "", `Invalid view — must be "network" or empty.`
}

func rulesPayloadCacheReset() {
	rulesPayloadCache.mu.Lock()
	rulesPayloadCache.m = map[string]*rulesPayloadEntry{}
	rulesPayloadCache.mu.Unlock()
}

func rulesDBRowsHash(rows []db.Rule, haveDB bool) string {
	if !haveDB {
		return "nodb"
	}
	h := sha256.New()
	var n [8]byte
	str := func(s string) {
		binary.LittleEndian.PutUint64(n[:], uint64(len(s)))
		h.Write(n[:])
		h.Write([]byte(s))
	}
	ptr := func(p *string) {
		if p == nil {
			h.Write([]byte{0})
			return
		}
		h.Write([]byte{1})
		str(*p)
	}
	for _, row := range rows {
		str(row.ID)
		binary.LittleEndian.PutUint64(n[:], uint64(int64(row.Priority)))
		h.Write(n[:])
		str(row.Severity)
		str(row.Decision)
		str(row.Target)
		str(row.Groups)
		str(row.Message)
		ptr(row.Prompt)
		ptr(row.Substitute)
		ptr(row.Context)
		binary.LittleEndian.PutUint64(n[:], uint64(int64(row.Enabled)))
		h.Write(n[:])
		ptr(row.SourceFile)
		ptr(row.ExceptionsJSON)
		ptr(row.Category)
		ptr(row.Tags)
	}
	return "db" + hex.EncodeToString(h.Sum(nil)[:12])
}

func rulesPayloadLookup(root, key, view string) []byte {
	rulesPayloadCache.mu.Lock()
	defer rulesPayloadCache.mu.Unlock()
	e := rulesPayloadCache.m[root]
	if e == nil || e.key != key {
		return nil
	}
	if view == rulesViewNetwork {
		return e.network
	}
	return e.full
}

func rulesPayloadStore(root, key string, views map[string][]byte) {
	size := 0
	for _, b := range views {
		size += len(b)
	}
	if size > rulesPayloadMaxBytes {
		return
	}
	rulesPayloadCache.mu.Lock()
	defer rulesPayloadCache.mu.Unlock()
	e := rulesPayloadCache.m[root]
	if e == nil || e.key != key {
		if e == nil && len(rulesPayloadCache.m) >= rulesPayloadMaxDirs {
			rulesPayloadCache.m = map[string]*rulesPayloadEntry{}
		}
		e = &rulesPayloadEntry{key: key}
		rulesPayloadCache.m[root] = e
	}
	if b, ok := views[rulesViewFull]; ok {
		e.full = b
	}
	if b, ok := views[rulesViewNetwork]; ok {
		e.network = b
	}
	if len(e.full)+len(e.network) > rulesPayloadMaxBytes {
		delete(rulesPayloadCache.m, root)
	}
}

func (r *Router) rulesPayloadBytes(ctx context.Context, dir, view string) ([]byte, error) {
	fp, racy := rulesDirFingerprint(dir)
	racy = racy || rulesync.TouchesFleetRootResolved(dir)
	rows, haveDB := r.rulesListDB(ctx)
	key := fp + "|" + rulesDBRowsHash(rows, haveDB)
	root := rulesResolveRoot(dir)
	if !racy {
		if b := rulesPayloadLookup(root, key, view); b != nil {
			return b, nil
		}
	}

	views, err := rulesBuildViews(dir, rows, haveDB)
	if err != nil {
		return nil, err
	}

	if !racy {
		if fp2, racy2 := rulesDirFingerprint(dir); !racy2 && fp2 == fp {
			rulesPayloadStore(root, key, views)
		}
	}
	return views[view], nil
}

func rulesBuildViews(dir string, rows []db.Rule, haveDB bool) (map[string][]byte, error) {
	sets := rulesBuildFileSets(dir, rows, haveDB)
	invalid := rulesInvalidForAPI(dir, rulesync.ScanInvalid(dir))
	views := map[string][]byte{}
	for _, v := range []string{rulesViewFull, rulesViewNetwork} {
		p := rulesPayloadOf(sets, invalid)
		if v == rulesViewNetwork {
			p = rulesPayloadOf(rulesNetworkFileSets(sets), invalid)
		}
		b, err := json.Marshal(p)
		if err != nil {
			return nil, err
		}
		views[v] = b
	}
	return views, nil
}

func rulesPayloadOf(sets []rulesFileSet, invalid []rulesync.InvalidRule) rulesPayload {
	files := make([]string, 0, len(sets))
	for _, s := range sets {
		files = append(files, s.File)
	}
	if sets == nil {
		sets = []rulesFileSet{}
	}
	return rulesPayload{Files: files, Invalid: invalid, Rulesets: sets}
}

func rulesBuildFileSets(dir string, rows []db.Rule, haveDB bool) []rulesFileSet {
	files := rulesScanFiles(dir)

	byFile := map[string][]db.Rule{}
	if haveDB {
		byFile = handleJSONRulesIndex(dir, rows)
	}

	sets := make([]rulesFileSet, 0, len(files))
	for _, file := range files {
		fullPath := filepath.Join(dir, file)
		raw, _ := os.ReadFile(fullPath)
		content := string(raw)

		dbByID := map[string]db.Rule{}
		for _, row := range byFile[file] {
			dbByID[row.ID] = row
		}
		rulesPayloadScans.Add(1)
		scanned := rulesScanFileObjects(content, fullPath)
		objs := make([]rulesObject, 0, len(scanned))
		for _, sc := range scanned {
			if row, ok := dbByID[sc.ID]; ok {
				objs = append(objs, rulesObjectFromDB(row))
			} else {
				objs = append(objs, sc)
			}
		}
		sets = append(sets, rulesFileSet{Content: content, File: file, Rules: objs})
	}
	return sets
}

func rulesNetworkFileSets(sets []rulesFileSet) []rulesFileSet {
	out := make([]rulesFileSet, 0, 2)
	for _, s := range sets {
		kept := make([]rulesObject, 0, 4)
		for _, o := range s.Rules {
			if rulesNetworkRuleKept(o) {
				kept = append(kept, o)
			}
		}
		if len(kept) == 0 && s.File != rulesNetworkGateFile {
			continue
		}
		content := ""
		if s.File == rulesNetworkGateFile {
			content = s.Content
		}
		out = append(out, rulesFileSet{Content: content, File: s.File, Rules: kept})
	}
	return out
}

func rulesNetworkRuleKept(o rulesObject) bool {
	if o.ID == rulesGateDomainsID || o.ID == rulesGateIPsID {
		return true
	}
	if o.Target != "network" || strings.ToLower(o.Decision) != "allow" {
		return false
	}
	return rulesGroupsMayShowIP(o.Groups)
}

func rulesGroupsMayShowIP(groups []byte) bool {
	var gs []struct {
		Conditions []struct {
			Field    string `json:"field"`
			Operator string `json:"operator"`
			Value    string `json:"value"`
			Negate   bool   `json:"negate"`
		} `json:"conditions"`
	}
	if len(groups) == 0 {
		return false
	}
	if json.Unmarshal(groups, &gs) != nil {
		return true
	}
	for _, g := range gs {
		for _, c := range g.Conditions {
			if c.Negate || c.Field != "input.url" || c.Operator != "REGEX" {
				continue
			}
			if rulesIPRegexBodyMayBeAddress(c.Value) {
				return true
			}
		}
	}
	return false
}

func rulesIPRegexBodyMayBeAddress(v string) bool {
	body, ok := rulesIPRegexBody(v)
	if !ok || body == "" {
		return false
	}
	for i := 0; i < len(body); i++ {
		if !rulesIPAddrByte(body[i]) {
			return false
		}
	}
	return true
}

func rulesIPRegexBody(v string) (string, bool) {
	if !strings.HasPrefix(v, rulesIPRegexPrefix) {
		return "", false
	}
	switch {
	case strings.HasSuffix(v, rulesIPRegexSuffix):
		return v[len(rulesIPRegexPrefix) : len(v)-len(rulesIPRegexSuffix)], true
	case strings.HasSuffix(v, rulesIPRegexSuffixLegacy):
		return v[len(rulesIPRegexPrefix) : len(v)-len(rulesIPRegexSuffixLegacy)], true
	}
	return "", false
}

func rulesIPAddrByte(c byte) bool {
	switch {
	case c >= '0' && c <= '9', c >= 'a' && c <= 'f', c >= 'A' && c <= 'F':
		return true
	case c == '.' || c == ':' || c == '\\' || c == '[' || c == ']':
		return true
	}
	return false
}
