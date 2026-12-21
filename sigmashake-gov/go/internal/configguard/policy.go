package configguard

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

type PolicyLevel string

const (
	LevelStrict PolicyLevel = "strict"

	LevelNormal PolicyLevel = "normal"

	LevelRelaxed PolicyLevel = "relaxed"

	LevelIgnore PolicyLevel = "ignore"
)

func isKnownLevel(l PolicyLevel) bool {
	switch l {
	case LevelStrict, LevelNormal, LevelRelaxed, LevelIgnore:
		return true
	}
	return false
}

func IsKnownLevel(l PolicyLevel) bool { return isKnownLevel(l) }

func HomeForPolicy() string {
	return config.Home()
}

type GlobOverride struct {
	Glob  string      `json:"glob"`
	Level PolicyLevel `json:"level"`
}

type Policy struct {
	DomainDefault PolicyLevel `json:"domainDefault"`

	KindOverrides map[string]PolicyLevel `json:"kindOverrides,omitempty"`

	GlobOverrides []GlobOverride `json:"globOverrides,omitempty"`

	IgnoreGlobs []string `json:"ignoreGlobs,omitempty"`

	RetentionDays int `json:"retentionDays,omitempty"`

	DebounceMS int64 `json:"debounceMS,omitempty"`

	SessionWindowMS int64 `json:"sessionWindowMS,omitempty"`
}

type policyFile struct {
	Config *Policy `json:"config,omitempty"`
	Memory *Policy `json:"memory,omitempty"`
}

func policyFilePath(home string) string {
	return filepath.Join(home, ".sigmashake", "configguard-policy.json")
}

var codeIgnoreGlobs = []string{
	"**/.sigmashake/configguard/**",
	"**/.sigmashake/memoryguard/**",
	"**/.git/worktrees/**",
}

func DefaultPolicy(domain Domain) Policy {
	p := Policy{
		DomainDefault:   LevelNormal,
		RetentionDays:   90,
		DebounceMS:      1500,
		SessionWindowMS: 30000,
		IgnoreGlobs:     append([]string(nil), codeIgnoreGlobs...),
	}

	if domain == DomainConfig {
		p.KindOverrides = map[string]PolicyLevel{
			string(KindHooks):           LevelStrict,
			string(KindMCP):             LevelStrict,
			string(KindKeybindings):     LevelStrict,
			string(KindSettingsRuntime): LevelRelaxed,
		}
	}

	return p
}

func (p Policy) LevelFor(absPath string, kind Kind) PolicyLevel {
	slashPath := filepath.ToSlash(absPath)

	for _, g := range codeIgnoreGlobs {
		if matchGlob(g, slashPath) {
			return LevelIgnore
		}
	}

	for _, g := range p.IgnoreGlobs {
		if matchGlob(g, slashPath) {
			return LevelIgnore
		}
	}

	for _, o := range p.GlobOverrides {
		if matchGlob(o.Glob, slashPath) {
			return o.Level
		}
	}

	if p.KindOverrides != nil {
		if lvl, ok := p.KindOverrides[string(kind)]; ok {
			return lvl
		}
	}

	if p.DomainDefault == "" {
		return LevelNormal
	}
	return p.DomainDefault
}

func (p Policy) ShouldWatch(absPath string, kind Kind) bool {
	return p.LevelFor(absPath, kind) != LevelIgnore
}

type Disposition struct {
	AutoAdvance bool

	Silent bool

	Open bool
}

func (p Policy) Disposition(sev Severity, lvl PolicyLevel, sessionActive bool) Disposition {
	if sev == SeverityCritical {
		return Disposition{Open: true}
	}

	autoAdvance := false
	switch lvl {
	case LevelNormal:
		autoAdvance = true
	case LevelRelaxed:
		return Disposition{AutoAdvance: true, Silent: true}
	case LevelStrict:
		autoAdvance = sessionActive
	case LevelIgnore:
		return Disposition{Open: true}
	}

	if autoAdvance {
		return Disposition{AutoAdvance: true}
	}
	return Disposition{Open: true}
}

func LoadPolicy(domain Domain, home string) (Policy, error) {
	fpath := policyFilePath(home)
	data, err := os.ReadFile(fpath)
	if err != nil {
		if os.IsNotExist(err) {
			return DefaultPolicy(domain), nil
		}
		return DefaultPolicy(domain), nil
	}

	var pf policyFile
	if err := json.Unmarshal(data, &pf); err != nil {
		return DefaultPolicy(domain), fmt.Errorf("configguard: parse policy file %q: %w (using defaults)", fpath, err)
	}

	switch domain {
	case DomainMemory:
		if pf.Memory != nil {
			fillDefaults(pf.Memory)
			return *pf.Memory, nil
		}
	default:
		if pf.Config != nil {
			fillDefaults(pf.Config)
			return *pf.Config, nil
		}
	}
	return DefaultPolicy(domain), nil
}

var policyHardenFn = config.HardenFileACL

func SavePolicy(domain Domain, p Policy, home string) error {
	fpath := policyFilePath(home)
	_ = os.MkdirAll(filepath.Dir(fpath), 0o700)

	var pf policyFile
	if data, err := os.ReadFile(fpath); err == nil {
		_ = json.Unmarshal(data, &pf)
	}

	switch domain {
	case DomainMemory:
		pf.Memory = &p
	default:
		pf.Config = &p
	}

	data, err := json.MarshalIndent(pf, "", "  ")
	if err != nil {
		return fmt.Errorf("configguard: marshal policy: %w", err)
	}
	data = append(data, '\n')
	return config.AtomicWriteSecretWith(fpath, data, func(tmp string) error {
		return policyHardenFn(tmp)
	})
}

func fillDefaults(p *Policy) {
	if p.DomainDefault == "" {
		p.DomainDefault = LevelNormal
	}
	if p.RetentionDays == 0 {
		p.RetentionDays = 90
	}
	if p.DebounceMS == 0 {
		p.DebounceMS = 1500
	}
	if p.SessionWindowMS == 0 {
		p.SessionWindowMS = 30000
	}
	have := make(map[string]struct{}, len(p.IgnoreGlobs))
	for _, g := range p.IgnoreGlobs {
		have[g] = struct{}{}
	}
	for _, g := range codeIgnoreGlobs {
		if _, ok := have[g]; !ok {
			p.IgnoreGlobs = append(p.IgnoreGlobs, g)
		}
	}
}

func matchGlob(glob, target string) bool {
	glob = path.Clean(glob)
	target = path.Clean(target)

	return globMatch(glob, target)
}

func globMatch(pattern, name string) bool {
	for len(pattern) > 0 {
		var seg string
		seg, pattern, _ = strings.Cut(pattern, "/")

		if seg == "**" {
			if patternAllDoubleStar(pattern) {
				return true
			}
			return globMatchDoubleStar(pattern, name)
		}

		if name == "" {
			return false
		}
		var nameSeg string
		nameSeg, name, _ = strings.Cut(name, "/")

		ok, err := path.Match(seg, nameSeg)
		if err != nil || !ok {
			return false
		}
	}

	return name == ""
}

func globMatchDoubleStar(pattern, name string) bool {
	for {
		if globMatch(pattern, name) {
			return true
		}
		if name == "" {
			return false
		}
		var found bool
		_, name, found = strings.Cut(name, "/")
		if !found {
			return false
		}
	}
}

func patternAllDoubleStar(pattern string) bool {
	for len(pattern) > 0 {
		var seg string
		if i := strings.IndexByte(pattern, '/'); i >= 0 {
			seg = pattern[:i]
			pattern = pattern[i+1:]
		} else {
			seg = pattern
			pattern = ""
		}
		if seg != "**" {
			return false
		}
	}
	return true
}
