package auditlog

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"sync"
	"time"
)

const GenesisHash = "0000000000000000000000000000000000000000000000000000000000000000"

const maxFieldBytes = 256

const maxLineBytes = 16 * 1024

type Record struct {
	Seq    uint64            `json:"seq"`
	At     string            `json:"at"`
	Event  string            `json:"event"`
	Fields map[string]string `json:"fields,omitempty"`
	Prev   string            `json:"prev"`
	Hash   string            `json:"hash"`
}

func hashOf(r Record) string {
	r.Hash = ""
	body, _ := json.Marshal(r)
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

type Log struct {
	mu       sync.Mutex
	path     string
	maxBytes int64
	seq      uint64
	prev     string
	openErr  error
	now      func() time.Time
}

func Open(path string, maxBytes int64) (*Log, error) {
	if maxBytes < 1024 {
		maxBytes = 1024
	}
	l := &Log{path: path, maxBytes: maxBytes, prev: GenesisHash, now: time.Now}
	res, err := Verify(path)
	switch {
	case err == nil:
		if res.Records > 0 {
			l.seq, l.prev = res.LastSeq, res.LastHash
		}
	case errors.Is(err, errUnreadable):
		return nil, err
	default:
		l.openErr = err
		if rerr := os.Rename(path, path+".broken"); rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
			return nil, fmt.Errorf("auditlog: move broken file: %w", rerr)
		}
		if aerr := l.Append("chain-broken", map[string]string{"error": err.Error()}); aerr != nil {
			return nil, aerr
		}
	}
	return l, nil
}

func (l *Log) Status() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.openErr
}

func (l *Log) Append(event string, fields map[string]string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	clean := make(map[string]string, len(fields))
	for k, v := range fields {
		clean[clip(k, 64)] = clip(v, maxFieldBytes)
	}
	rec := Record{
		Seq:    l.seq + 1,
		At:     l.now().UTC().Format(time.RFC3339Nano),
		Event:  clip(event, 64),
		Fields: clean,
		Prev:   l.prev,
	}
	rec.Hash = hashOf(rec)
	line, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("auditlog: marshal: %w", err)
	}
	line = append(line, '\n')

	if fi, serr := os.Stat(l.path); serr == nil && fi.Size()+int64(len(line)) > l.maxBytes {
		if rerr := os.Rename(l.path, l.path+".1"); rerr != nil {
			return fmt.Errorf("auditlog: rotate: %w", rerr)
		}
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("auditlog: open: %w", err)
	}
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return fmt.Errorf("auditlog: chmod: %w", err)
	}
	if _, err := f.Write(line); err != nil {
		_ = f.Close()
		return fmt.Errorf("auditlog: write: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("auditlog: close: %w", err)
	}
	l.seq, l.prev = rec.Seq, rec.Hash
	return nil
}

func clip(s string, n int) string {
	if len(s) > n {
		s = s[:n]
	}
	return strings.ToValidUTF8(s, "?")
}

type Result struct {
	Records  int
	LastSeq  uint64
	LastHash string
}

var errUnreadable = errors.New("auditlog: unreadable")

func Verify(path string) (Result, error) {
	var res Result
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return res, nil
	}
	if err != nil {
		return res, fmt.Errorf("%w: %v", errUnreadable, err)
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 4096), maxLineBytes)
	var prevHash string
	var prevSeq uint64
	line := 0
	for sc.Scan() {
		line++
		raw := bytes.TrimSpace(sc.Bytes())
		if len(raw) == 0 {
			return res, fmt.Errorf("auditlog: line %d: empty line", line)
		}
		var rec Record
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&rec); err != nil {
			return res, fmt.Errorf("auditlog: line %d: not a record: %v", line, err)
		}
		if want := hashOf(rec); rec.Hash != want {
			return res, fmt.Errorf("auditlog: line %d: hash mismatch (record was changed)", line)
		}
		if line > 1 {
			if rec.Prev != prevHash {
				return res, fmt.Errorf("auditlog: line %d: prev does not match the record before it (record removed or reordered)", line)
			}
			if rec.Seq != prevSeq+1 {
				return res, fmt.Errorf("auditlog: line %d: sequence %d follows %d (gap)", line, rec.Seq, prevSeq)
			}
		}
		prevHash, prevSeq = rec.Hash, rec.Seq
		res.Records++
	}
	if err := sc.Err(); err != nil {
		return res, fmt.Errorf("auditlog: line %d: %v", line+1, err)
	}
	res.LastSeq, res.LastHash = prevSeq, prevHash
	return res, nil
}
