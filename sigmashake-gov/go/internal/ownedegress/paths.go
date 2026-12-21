package ownedegress

import (
	"os"
	"path/filepath"
	"strings"
)

func safeAbsPrefixes() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	home = strings.TrimRight(filepath.ToSlash(filepath.Clean(home)), "/")
	if !strings.HasPrefix(home, "/") || home == "" {
		return nil
	}
	return []string{home + "/tmp/"}
}

func isDiscard(p string) bool {
	return p == "-" || p == "/dev/null"
}

func outPathReason(p string) string {
	if p == "" {
		return "the file path is empty"
	}
	if strings.ContainsAny(p, "$~") {
		return "the file path has a variable or a home mark"
	}
	rest := p
	if strings.HasPrefix(p, "/") {
		rest = ""
		found := false
		for _, prefix := range safeAbsPrefixes() {
			if strings.HasPrefix(p, prefix) {
				rest, found = p[len(prefix):], true
				break
			}
		}
		if !found {
			return "the file path is not in a directory that the grammar accepts"
		}
	}
	for _, component := range strings.Split(rest, "/") {
		if strings.HasPrefix(component, ".") {
			return "the file path has a component that starts with a dot"
		}
	}
	return ""
}

func urlNameReason(u string) string {
	rest := u
	if i := strings.Index(rest, "://"); i > 0 {
		rest = rest[i+3:]
	}
	path := ""
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		path = rest[i+1:]
	}
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	name := path[strings.LastIndexByte(path, '/')+1:]
	if strings.HasPrefix(name, ".") || strings.ContainsAny(name, "$~%") {
		return "the file name from the URL starts with a dot or is not plain: " + u
	}
	return ""
}

func writeOutReason(val string) string {
	if strings.Contains(strings.ToLower(val), "%output") || strings.Contains(val, "$") || strings.HasPrefix(val, "@") {
		return "the option -w has a value that can write a file"
	}
	return ""
}
