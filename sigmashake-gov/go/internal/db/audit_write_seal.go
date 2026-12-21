package db

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"unicode/utf8"
	"unsafe"

	"github.com/sigmashakeinc/ssg-go/internal/auditcrypt"
)

var (
	auditEncryptWrites atomic.Bool
	inputFPKey         atomic.Pointer[[]byte]
	encryptFailures    atomic.Int64
)

func SetAuditEncryptWrites(on bool) { auditEncryptWrites.Store(on) }

func AuditEncryptWrites() bool { return auditEncryptWrites.Load() }

func SetInputFPKey(key []byte) {
	if len(key) == 0 {
		inputFPKey.Store(nil)
		return
	}
	k := append([]byte(nil), key...)
	inputFPKey.Store(&k)
}

func EncryptFailures() int64 { return encryptFailures.Load() }

func SealSensitive(s string) string {
	out, _ := sealSensitive(s)
	return out
}

func sealSensitive(s string) (string, bool) {
	if !auditEncryptWrites.Load() {
		return s, false
	}
	kr := auditKeyring.Load()
	if kr == nil || strings.HasPrefix(s, auditcrypt.Prefix) {
		return s, false
	}
	sealed, err := kr.Seal(s)
	if err != nil {
		encryptFailures.Add(1)
		return s, false
	}
	return sealed, true
}

func LoopGuardKey(tool, prepared string) string {
	_ = tool
	if cmd, ok := loopGuardKeyFast(prepared); ok {
		return cmd
	}
	return loopGuardKeyJSON(prepared)
}

func loopGuardKeyJSON(prepared string) string {
	var parsed struct {
		Command string `json:"command"`
	}
	if json.Unmarshal([]byte(prepared), &parsed) != nil {
		return ""
	}
	return parsed.Command
}

func loopGuardKeyFast(s string) (cmd string, ok bool) {
	if !json.Valid(unsafe.Slice(unsafe.StringData(s), len(s))) {
		return "", true
	}
	i := lgSkipSpace(s, 0)
	if i >= len(s) {
		return "", false
	}
	if s[i] != '{' {
		return "", true
	}
	i++
	seen := false
	for {
		i = lgSkipSpace(s, i)
		if i >= len(s) {
			return "", false
		}
		if s[i] == '}' {
			return cmd, true
		}
		if s[i] != '"' {
			return "", false
		}
		kstart := i + 1
		j := kstart
		for j < len(s) && s[j] != '"' {
			if s[j] == '\\' || s[j] >= utf8.RuneSelf {
				return "", false
			}
			j++
		}
		if j >= len(s) {
			return "", false
		}
		key := s[kstart:j]
		i = lgSkipSpace(s, j+1)
		if i >= len(s) || s[i] != ':' {
			return "", false
		}
		i = lgSkipSpace(s, i+1)
		if i >= len(s) {
			return "", false
		}
		if key == "command" {
			if seen {
				return "", false
			}
			seen = true
			switch s[i] {
			case '"':
				vstart := i + 1
				k := vstart
				for k < len(s) && s[k] != '"' {
					if s[k] == '\\' {
						return "", false
					}
					k++
				}
				if k >= len(s) || !utf8.ValidString(s[vstart:k]) {
					return "", false
				}
				cmd = s[vstart:k]
				i = k + 1
			case 'n':
				i = lgSkipValue(s, i)
			default:
				return "", true
			}
		} else {
			if len(key) == len("command") && strings.EqualFold(key, "command") {
				return "", false
			}
			i = lgSkipValue(s, i)
		}
		i = lgSkipSpace(s, i)
		if i >= len(s) {
			return "", false
		}
		if s[i] == ',' {
			i++
		}
	}
}

func lgSkipSpace(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
		i++
	}
	return i
}

func lgSkipString(s string, i int) int {
	for j := i + 1; j < len(s); j++ {
		switch s[j] {
		case '\\':
			j++
		case '"':
			return j + 1
		}
	}
	return len(s)
}

func lgSkipValue(s string, i int) int {
	switch s[i] {
	case '"':
		return lgSkipString(s, i)
	case '{', '[':
		depth := 0
		for j := i; j < len(s); j++ {
			switch s[j] {
			case '"':
				j = lgSkipString(s, j) - 1
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return j + 1
				}
			}
		}
		return len(s)
	}
	j := i
	for j < len(s) {
		switch s[j] {
		case ',', '}', ']', ' ', '\t', '\n', '\r':
			return j
		}
		j++
	}
	return j
}

const inputFPLabel = "ssg-input-fp-v1"

func InputFingerprint(key []byte, tool, prepared string) string {
	return inputFingerprintCmd(key, tool, LoopGuardKey(tool, prepared))
}

func inputFingerprintCmd(key []byte, tool, cmd string) string {
	if len(key) > sha256.BlockSize {
		m := hmac.New(sha256.New, key)
		m.Write([]byte(inputFPLabel))
		m.Write([]byte{0})
		m.Write([]byte(tool))
		m.Write([]byte{0})
		m.Write([]byte(cmd))
		return hex.EncodeToString(m.Sum(nil))[:32]
	}
	var ipad, opad [sha256.BlockSize]byte
	for i := range ipad {
		ipad[i], opad[i] = 0x36, 0x5c
	}
	for i, kb := range key {
		ipad[i] ^= kb
		opad[i] ^= kb
	}
	var stack [sha256.BlockSize + 192]byte
	msg := append(stack[:0], ipad[:]...)
	msg = append(msg, inputFPLabel...)
	msg = append(msg, 0)
	msg = append(msg, tool...)
	msg = append(msg, 0)
	msg = append(msg, cmd...)
	inner := sha256.Sum256(msg)
	var outer [sha256.BlockSize + sha256.Size]byte
	copy(outer[:], opad[:])
	copy(outer[sha256.BlockSize:], inner[:])
	mac := sha256.Sum256(outer[:])
	var out [32]byte
	hex.Encode(out[:], mac[:16])
	clear(msg)
	clear(stack[:])
	clear(ipad[:])
	clear(opad[:])
	clear(outer[:])
	return string(out[:])
}

const auditInsertFPSQL = `
INSERT INTO audit_log (
  id, tool, input, rule_id, decision, timestamp,
  duration_ns, signature, rules_evaluated, source, client,
  session_id, user_id, rule_source, rule_source_file,
  shadowed_rule_ids, adapter_version, client_ip, lines_added, lines_removed,
  adapter_origin, reason, input_fp
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`

var auditInsertOnceFPSQL = auditInsertFPSQL + " ON CONFLICT(id) DO NOTHING"

const auditArgsLen = 22

func sealAuditArgs(args []any, tool, prepared string) []any {
	if strings.HasPrefix(tool, "__") {
		return args
	}
	sealed, ok := sealSensitive(prepared)
	if !ok {
		return args
	}
	args[2] = sealed
	var fp any
	if key := inputFPKey.Load(); key != nil {
		if cmd := LoopGuardKey(tool, prepared); cmd != "" {
			fp = inputFingerprintCmd(*key, tool, cmd)
		}
	}
	return append(args, fp)
}

func (d *DB) execAuditFP(ctx context.Context, args []any) (*sql.Stmt, error) {
	stmt, err := d.acquireAuditFPStmt(ctx, nil)
	if err != nil {
		return nil, err
	}
	d.auditExecs.Add(1)
	_, err = stmt.ExecContext(ctx, args...)
	if err != nil && auditStmtNeedsReprepare(err) && d.auditFPStmt.CompareAndSwap(stmt, nil) {
		_ = stmt.Close()
	}
	return stmt, err
}

const auditFPAcquireTries = 8

const (
	auditFPRaceBeforeCAS = iota
	auditFPRaceAfterLostCAS
)

func (d *DB) acquireAuditFPStmt(ctx context.Context, race func(stage int)) (*sql.Stmt, error) {
	if stmt := d.auditFPStmt.Load(); stmt != nil {
		return stmt, nil
	}
	pctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), auditPrepareTimeout)
	fresh, err := d.sql.PrepareContext(pctx, auditInsertFPSQL)
	cancel()
	if err != nil {
		return nil, fmt.Errorf("db.execAuditFP: prepare: %w", err)
	}
	for i := 0; i < auditFPAcquireTries; i++ {
		if race != nil {
			race(auditFPRaceBeforeCAS)
		}
		if d.auditFPStmt.CompareAndSwap(nil, fresh) {
			return fresh, nil
		}
		if race != nil {
			race(auditFPRaceAfterLostCAS)
		}
		if cur := d.auditFPStmt.Load(); cur != nil {
			_ = fresh.Close()
			return cur, nil
		}
	}
	_ = fresh.Close()
	return nil, fmt.Errorf("db.execAuditFP: %w", errAuditNoStmt)
}

func (d *DB) closeAuditFPStmt() {
	if s := d.auditFPStmt.Swap(nil); s != nil {
		_ = s.Close()
	}
}
