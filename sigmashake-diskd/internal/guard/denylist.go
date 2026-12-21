package guard

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

var foldCase = runtime.GOOS == "windows"

const unavailableToken = "denylist-unavailable"

type Denylist struct {
	tokens []token
	scope  tempScope
}

type token struct {
	raw        string
	norm       string
	dir        bool
	tempExempt bool
}

const tempExemptPrefix = "@temp-exempt "

type tempScope struct {
	temps   []string
	protect []string
}

func norm(s string) string {
	if foldCase {
		return strings.ToLower(filepath.ToSlash(s))
	}
	return s
}

func LoadDenylist(path string) (*Denylist, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("denylist: %w", err)
	}
	return ParseDenylist(path, data)
}

func ParseDenylist(name string, data []byte) (*Denylist, error) {
	d := &Denylist{}
	exempt := map[string]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if raw, ok := strings.CutPrefix(line, tempExemptPrefix); ok {
			exempt[raw] = true
			continue
		}
		if strings.HasSuffix(line, "*") {
			d.tokens = append(d.tokens, token{raw: line, norm: norm(strings.TrimSuffix(line, "*"))})
			continue
		}
		d.tokens = append(d.tokens, token{
			raw:  line,
			norm: norm(line),
			dir:  strings.HasPrefix(line, "/") && !strings.HasSuffix(line, "/"),
		})
	}
	if len(d.tokens) == 0 {
		return nil, errors.New("denylist: " + name + " has no token")
	}
	for i := range d.tokens {
		d.tokens[i].tempExempt = exempt[d.tokens[i].raw]
	}
	return d, nil
}

func (d *Denylist) WithTempScope(protect, temps []string) *Denylist {
	if d == nil {
		return nil
	}
	c := &Denylist{tokens: d.tokens}
	if len(protect) == 0 {
		return c
	}
	var sc tempScope
	for _, p := range protect {
		n, ok := scopeDir(p)
		if !ok {
			return c
		}
		sc.protect = append(sc.protect, n)
	}
	for _, t := range temps {
		if n, ok := scopeDir(t); ok {
			if _, hit := c.Match(t); !hit {
				sc.temps = append(sc.temps, n)
			}
		}
	}
	c.scope = sc
	return c
}

func scopeDir(p string) (string, bool) {
	if p == "" || (!filepath.IsAbs(p) && !strings.HasPrefix(filepath.ToSlash(p), "/")) {
		return "", false
	}
	p = filepath.Clean(p)
	if filepath.Dir(p) == p {
		return "", false
	}
	return norm(p), true
}

func (s tempScope) exempts(p string) bool {
	if len(s.temps) == 0 || !plainPath(p) {
		return false
	}
	for _, r := range s.protect {
		if p == r || strings.HasPrefix(p, r+"/") {
			return false
		}
	}
	for _, r := range s.temps {
		if strings.HasPrefix(p, r+"/") {
			return true
		}
	}
	return false
}

func plainPath(p string) bool {
	if strings.Contains(p, "//") {
		return false
	}
	for _, e := range strings.Split(p, "/") {
		if e == "." || e == ".." {
			return false
		}
	}
	return true
}

func (d *Denylist) Match(path string) (string, bool) {
	if d == nil || len(d.tokens) == 0 {
		return unavailableToken, true
	}
	p := norm(path)
	for _, t := range d.tokens {
		if t.matches(p) && !(t.tempExempt && d.scope.exempts(p)) {
			return t.raw, true
		}
	}
	return "", false
}

func (t token) matches(p string) bool {
	if t.dir {
		return strings.Contains(p, t.norm+"/") || strings.HasSuffix(p, t.norm)
	}
	return strings.Contains(p, t.norm)
}
