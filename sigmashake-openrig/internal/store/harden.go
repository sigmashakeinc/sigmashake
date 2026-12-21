package store

import (
	"path/filepath"
	"strings"
)

func icaclsArgs(dir, grantee string) []string {
	return []string{filepath.Clean(dir), "/inheritance:r", "/grant:r", grantee + ":(OI)(CI)F"}
}

func icaclsPath(env func(string) string) string {
	if root := env("SystemRoot"); root != "" {
		return filepath.Join(root, "System32", "icacls.exe")
	}
	return "icacls"
}

func isSID(s string) bool {
	rest, ok := strings.CutPrefix(s, "S-1-")
	if !ok {
		return false
	}
	for _, part := range strings.Split(rest, "-") {
		if part == "" {
			return false
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return false
			}
		}
	}
	return true
}

func granteeOf(sid string, env func(string) string) string {
	if isSID(sid) {
		return "*" + sid
	}
	user := env("USERNAME")
	if user == "" {
		return ""
	}
	if domain := env("USERDOMAIN"); domain != "" {
		return domain + `\` + user
	}
	return user
}

func hardenWith(dir, sid string, sidErr error, env func(string) string, run func(name string, args ...string) ([]byte, error), logf func(string, ...any)) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	if sidErr != nil {
		logf("store: no SID for the current user (%v), so the grant uses the user name", sidErr)
	} else if sid != "" && !isSID(sid) {
		logf("store: the SID of the current user is not valid, so the grant uses the user name")
	}
	grantee := granteeOf(sid, env)
	if grantee == "" {
		logf("store: no SID and no USERNAME, so the ACL of %s keeps the profile defaults", dir)
		return
	}
	if out, err := run(icaclsPath(env), icaclsArgs(dir, grantee)...); err != nil {
		logf("store: owner-only ACL for %s failed, the profile ACL still applies: %v: %s", dir, err, trimOut(out))
	}
}

func trimOut(out []byte) string {
	const max = 200
	if len(out) > max {
		out = out[:max]
	}
	return string(out)
}
