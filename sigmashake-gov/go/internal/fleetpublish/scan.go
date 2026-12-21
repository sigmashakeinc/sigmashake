package fleetpublish

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/sigmashakeinc/ssg-go/internal/synchash"
)

const autopilotRel = "autopilot.rules"

const maxRawFileBytes = 2 * synchash.DigestMaxFileBytes

type Finding struct {
	Path    string `json:"path"`
	Line    int    `json:"line"`
	Pattern string `json:"pattern"`
}

type InertRule struct {
	Path   string `json:"path"`
	Line   int    `json:"line"`
	RuleID string `json:"rule_id"`
}

type secretPattern struct {
	name string
	expr string
}

var secretPatterns = []secretPattern{
	{"jwt", `eyJ[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]*`},
	{"ssg_service_key", `\bssg_sa_[A-Za-z0-9_-]{8,}`},
	{"aws_access_key", `\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`},
	{"github_token", `\b(?:gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})`},
	{"anthropic_key", `\bsk-ant-[A-Za-z0-9_-]{10,}`},
	{"slack_token", `\bxox[abprs]-[A-Za-z0-9-]{10,}`},
	{"cloudflare_token", `\bcfut_[A-Za-z0-9]{20,}`},
	{"google_api_key", `\bAIza[0-9A-Za-z_-]{35}`},
	{"stripe_key", `\b[rs]k_live_[A-Za-z0-9]{16,}`},
	{"private_key", `-----BEGIN [A-Z ]*PRIVATE KEY-----`},
}

type compiledSecretPattern struct {
	name string
	re   *regexp.Regexp
}

var compiledSecrets = sync.OnceValue(func() []compiledSecretPattern {
	out := make([]compiledSecretPattern, len(secretPatterns))
	for i, p := range secretPatterns {
		out[i] = compiledSecretPattern{name: p.name, re: regexp.MustCompile(p.expr)}
	}
	return out
})

func ScanSecrets(path string, content []byte) []Finding {
	var out []Finding
	pats := compiledSecrets()
	for i, raw := range bytes.Split(content, []byte("\n")) {
		line := bytes.TrimSuffix(raw, []byte("\r"))
		if len(line) == 0 {
			continue
		}
		var hit []string
		for _, p := range pats {
			if p.re.Match(line) {
				hit = append(hit, p.name)
			}
		}
		sort.Strings(hit)
		for _, name := range hit {
			//goperf:ignore GP003 the finding count is unknown before the scan and is usually zero
			out = append(out, Finding{Path: path, Line: i + 1, Pattern: name})
		}
	}
	return out
}

var (
	ruleHeaderRe = sync.OnceValue(func() *regexp.Regexp {
		return regexp.MustCompile(`^[ \t]*rule[ \t]+([A-Za-z0-9_.:-]+)[ \t]*\{`)
	})
	allowLineRe = sync.OnceValue(func() *regexp.Regexp {
		return regexp.MustCompile(`^[ \t]*ALLOW[ \t]`)
	})
	relPathRe = sync.OnceValue(func() *regexp.Regexp {
		return regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*(/[A-Za-z0-9][A-Za-z0-9._-]*)*\.rules$`)
	})
)

func FindInertAllow(path string, content []byte) []InertRule {
	var out []InertRule
	current := ""
	for i, raw := range bytes.Split(content, []byte("\n")) {
		line := bytes.TrimSuffix(raw, []byte("\r"))
		if m := ruleHeaderRe().FindSubmatch(line); m != nil {
			current = string(m[1])
			continue
		}
		if current != "" && allowLineRe().Match(line) {
			out = append(out, InertRule{Path: path, Line: i + 1, RuleID: current})
		}
	}
	return out
}

func CollectFiles(sources []string) ([]synchash.File, error) {
	if len(sources) == 0 {
		return nil, &PublishError{Code: "no_sources", Local: true, Message: "no rule source directory is set"}
	}
	seen := map[string]string{}
	var files []synchash.File
	for _, src := range sources {
		if err := collectFilesSource(src, seen, &files); err != nil {
			return nil, err
		}
	}
	for _, f := range files {
		if !validRelPath(f.Path) {
			return nil, &PublishError{Code: "bad_path", Local: true, Message: "a rule file path is not accepted: " + f.Path}
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}

func collectFilesSource(src string, seen map[string]string, files *[]synchash.File) error {
	info, err := os.Stat(src)
	if err != nil || !info.IsDir() {
		return &PublishError{Code: "source_unreadable", Local: true, Message: "a rule source is not a readable directory"}
	}
	walkErr := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if skip, ret := hiddenEntry(src, p, d); skip {
			return ret
		}
		if notRulesFile(d) {
			return nil
		}
		return addRuleFile(src, p, d, seen, files)
	})
	if walkErr != nil {
		if pe, ok := walkErr.(*PublishError); ok {
			return pe
		}
		return &PublishError{Code: "source_unreadable", Local: true, Message: "a rule source could not be read"}
	}
	return nil
}

func hiddenEntry(src, p string, d fs.DirEntry) (skip bool, ret error) {
	if p != src && strings.HasPrefix(d.Name(), ".") {
		if d.IsDir() {
			return true, filepath.SkipDir
		}
		return true, nil
	}
	return false, nil
}

func notRulesFile(d fs.DirEntry) bool {
	return d.IsDir() || !d.Type().IsRegular() || !strings.HasSuffix(d.Name(), ".rules")
}

func addRuleFile(src, p string, d fs.DirEntry, seen map[string]string, files *[]synchash.File) error {
	rel, err := filepath.Rel(src, p)
	if err != nil {
		return err
	}
	rel = filepath.ToSlash(rel)
	if rel == autopilotRel {
		return nil
	}
	fi, err := d.Info()
	if err != nil {
		return err
	}
	if fi.Size() > maxRawFileBytes {
		return &PublishError{Code: "size_limit", Local: true, Message: "a rule file exceeds the size limit: " + rel}
	}
	if _, dup := seen[rel]; dup {
		return &PublishError{Code: "path_collision", Local: true, Message: "two sources hold the same relative path: " + rel}
	}
	body, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	seen[rel] = src
	*files = append(*files, synchash.File{Path: rel, Content: body})
	return nil
}

func validRelPath(p string) bool {
	return len(p) <= synchash.DigestMaxPathBytes && relPathRe().MatchString(p)
}
