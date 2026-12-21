package auditkeys

import (
	"bufio"
	"os"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/auditcrypt"
)

const protectDefault = false

func ProtectionEnabled(cfgPath string) bool {
	return protectDefault || configProtectionOn(cfgPath)
}

func EncryptionWanted(cfgPath string, pub *auditcrypt.Public) bool {
	if !ProtectionEnabled(cfgPath) {
		return false
	}
	return pub == nil || pub.Encryption != auditcrypt.EncryptionOff
}

func configProtectionOn(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	cur := ""
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			cur = strings.TrimSpace(line[1 : len(line)-1])
			continue
		}
		if eq := strings.IndexByte(line, '='); cur == "audit" && eq >= 0 &&
			strings.TrimSpace(line[:eq]) == "protection" && unquote(line[eq+1:]) == "on" {
			return true
		}
	}
	return false
}

func unquote(raw string) string {
	v := strings.TrimSpace(raw)
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') {
		if j := strings.IndexByte(v[1:], v[0]); j >= 0 {
			return v[1 : 1+j]
		}
	}
	if i := strings.IndexByte(v, '#'); i >= 0 {
		v = v[:i]
	}
	return strings.TrimSpace(v)
}
