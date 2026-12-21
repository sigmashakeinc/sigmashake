package operators

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

type Role string

const (
	RoleViewer   Role = "viewer"
	RoleAuditor  Role = "auditor"
	RoleOperator Role = "operator"
	RoleAdmin    Role = "admin"
)

const (
	SourceLocal = "local"
	SourceFleet = "fleet"
)

func NormalizeSource(source string) string {
	if source == SourceFleet {
		return SourceFleet
	}
	return SourceLocal
}

const DefaultTTL = 30 * 24 * time.Hour

const MaxTTL = 365 * 24 * time.Hour

const (
	fileVersion  = 1
	tokenPrefix  = "ssg-op-v1"
	maxTokenLen  = 256
	recheckEvery = int64(time.Second)
	maxNameRunes = 64
	maxFileBytes = 1 << 20
)

var (
	ErrNotFound    = errors.New("operators: operator not found")
	ErrRevoked     = errors.New("operators: operator is revoked")
	ErrNameTaken   = errors.New("operators: an active operator has this name")
	ErrBadName     = errors.New("operators: name is empty, longer than 64 characters, or has a control or bidi format character")
	ErrBadRole     = errors.New("operators: unknown role")
	ErrTTLNegative = errors.New("operators: ttl must not be negative")
	ErrTTLTooLong  = errors.New("operators: ttl must not be more than 365 days")
)

var warnf = func(format string, a ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", a...)
}

var writeMu sync.Mutex

func ParseRole(s string) (Role, bool) {
	switch r := Role(s); r {
	case RoleViewer, RoleAuditor, RoleOperator, RoleAdmin:
		return r, true
	}
	return "", false
}

type Operator struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Role        Role   `json:"role"`
	Source      string `json:"source"`
	TokenSHA256 string `json:"token_sha256"`
	RoleEpoch   int    `json:"role_epoch"`
	CreatedAt   int64  `json:"created_at"`
	ExpiresAt   int64  `json:"expires_at"`
	RevokedAt   *int64 `json:"revoked_at"`
}

type file struct {
	Version   int        `json:"version"`
	Operators []Operator `json:"operators"`
}

type entry struct {
	op  Operator
	sum [sha256.Size]byte
}

func DefaultPath() string { return config.Path("operators.json") }

func active(op Operator, now time.Time) bool {
	if _, ok := ParseRole(string(op.Role)); !ok {
		return false
	}
	return op.RevokedAt == nil && now.UnixMilli() < op.ExpiresAt
}

func index(f file) (map[string]entry, error) {
	if f.Version != fileVersion {
		return nil, fmt.Errorf("unsupported version %d", f.Version)
	}
	byID := make(map[string]entry, len(f.Operators))
	seen := make(map[[sha256.Size]byte]string, len(f.Operators))
	for _, op := range f.Operators {
		e, err := newEntry(op)
		if err != nil {
			return nil, err
		}
		if _, dup := byID[op.ID]; dup {
			return nil, fmt.Errorf("duplicate id %q", op.ID)
		}
		if other, dup := seen[e.sum]; dup {
			return nil, fmt.Errorf("duplicate token hash for %q and %q", other, op.ID)
		}
		seen[e.sum] = op.ID
		byID[op.ID] = e
	}
	return byID, nil
}

func newEntry(op Operator) (entry, error) {
	op.Source = NormalizeSource(op.Source)
	e := entry{op: op}
	if op.ID == "" || strings.Contains(op.ID, ".") {
		return e, fmt.Errorf("bad id %q", op.ID)
	}
	if _, ok := ParseRole(string(op.Role)); !ok {
		return e, fmt.Errorf("unknown role %q for %q", op.Role, op.ID)
	}
	if !validName(op.Name) {
		return e, fmt.Errorf("bad name for %q", op.ID)
	}
	if op.RoleEpoch < 0 {
		return e, fmt.Errorf("bad role epoch for %q", op.ID)
	}
	raw, err := hex.DecodeString(op.TokenSHA256)
	if err != nil || len(raw) != sha256.Size {
		return e, fmt.Errorf("bad token hash for %q", op.ID)
	}
	copy(e.sum[:], raw)
	return e, nil
}

const (
	busyAttempts = 10
	busyWait     = 10 * time.Millisecond
)

func retryBusy[T any](fn func() (T, error)) (T, error) {
	v, err := fn()
	for i := 1; i < busyAttempts && fileBusy(err); i++ {
		time.Sleep(busyWait)
		v, err = fn()
	}
	return v, err
}

func readCapped(path string) ([]byte, error) {
	fh, err := retryBusy(func() (*os.File, error) { return os.Open(path) })
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	data, err := io.ReadAll(io.LimitReader(fh, maxFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxFileBytes {
		return nil, fmt.Errorf("file is larger than %d bytes", maxFileBytes)
	}
	return data, nil
}

func readFile(path string) (file, error) {
	data, err := readCapped(path)
	if errors.Is(err, os.ErrNotExist) {
		return file{Version: fileVersion}, nil
	}
	if err != nil {
		return file{}, err
	}
	if !utf8.Valid(data) {
		return file{}, errors.New("bad name or field: the file is not valid UTF-8")
	}
	var f file
	if err := json.Unmarshal(data, &f); err != nil {
		return file{}, fmt.Errorf("parse: %w", err)
	}
	if _, err := index(f); err != nil {
		return file{}, err
	}
	return f, nil
}

func writeFile(path string, f file) error {
	data, err := json.MarshalIndent(f, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".operators-*.tmp")
	if err != nil {
		return err
	}
	if err := protect(tmp.Name()); err != nil {
		warnf("operators: could not restrict %s to the owner: %v", tmp.Name(), err)
	}
	_, werr := tmp.Write(data)
	serr := tmp.Sync()
	cerr := tmp.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := renameFile(tmp.Name(), path); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	syncDir(filepath.Dir(path))
	return nil
}

func update(path string, fn func(*file) error) error {
	writeMu.Lock()
	defer writeMu.Unlock()
	return lockedUpdate(path, fn)
}

func lockedUpdate(path string, fn func(*file) error) error {
	release, err := lockExclusive(path + ".lock")
	if err != nil {
		return err
	}
	defer release()
	f, err := readFile(path)
	if err != nil {
		return err
	}
	normalizeSources(&f)
	if err := fn(&f); err != nil {
		return err
	}
	if _, err := index(f); err != nil {
		return err
	}
	return writeFile(path, f)
}

func find(f *file, id string) int {
	for i := range f.Operators {
		if f.Operators[i].ID == id {
			return i
		}
	}
	return -1
}

func randString(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func tokenFor(id string) (token, hash string) {
	token = tokenPrefix + "." + id + "." + randString(32)
	sum := sha256.Sum256([]byte(token))
	return token, hex.EncodeToString(sum[:])
}

func checkTTL(ttl time.Duration) error {
	if ttl < 0 {
		return ErrTTLNegative
	}
	if ttl > MaxTTL {
		return ErrTTLTooLong
	}
	return nil
}

func expiry(now time.Time, ttl time.Duration) int64 {
	if ttl == 0 {
		ttl = DefaultTTL
	}
	return now.Add(ttl).UnixMilli()
}

func isBidiFormat(r rune) bool {
	return (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) ||
		r == 0x200E || r == 0x200F
}

func validName(name string) bool {
	if !utf8.ValidString(name) {
		return false
	}
	n := utf8.RuneCountInString(name)
	if n == 0 || n > maxNameRunes {
		return false
	}
	return !strings.ContainsFunc(name, func(r rune) bool {
		return unicode.IsControl(r) || isBidiFormat(r)
	})
}

func Mint(path, name string, role Role, ttl time.Duration, now time.Time) (Operator, string, error) {
	if err := checkTTL(ttl); err != nil {
		return Operator{}, "", err
	}
	name = strings.TrimSpace(name)
	if !validName(name) {
		return Operator{}, "", ErrBadName
	}
	if _, ok := ParseRole(string(role)); !ok {
		return Operator{}, "", ErrBadRole
	}
	id := "op_" + randString(12)
	token, hash := tokenFor(id)
	op := Operator{
		ID: id, Name: name, Role: role, Source: SourceLocal,
		TokenSHA256: hash, CreatedAt: now.UnixMilli(), ExpiresAt: expiry(now, ttl),
	}
	err := update(path, func(f *file) error {
		for _, o := range f.Operators {
			if o.Name == name && active(o, now) {
				return ErrNameTaken
			}
		}
		f.Operators = append(f.Operators, op)
		return nil
	})
	if err != nil {
		return Operator{}, "", err
	}
	return op, token, nil
}

func Revoke(path, id string, now time.Time) error {
	return update(path, func(f *file) error {
		i := find(f, id)
		if i < 0 {
			return ErrNotFound
		}
		if f.Operators[i].RevokedAt == nil {
			ms := now.UnixMilli()
			f.Operators[i].RevokedAt = &ms
		}
		return nil
	})
}

func Rotate(path, id string, ttl time.Duration, now time.Time) (Operator, string, error) {
	if err := checkTTL(ttl); err != nil {
		return Operator{}, "", err
	}
	var op Operator
	var token string
	err := update(path, func(f *file) error {
		i := find(f, id)
		if i < 0 {
			return ErrNotFound
		}
		if f.Operators[i].RevokedAt != nil {
			return ErrRevoked
		}
		var hash string
		token, hash = tokenFor(id)
		f.Operators[i].TokenSHA256 = hash
		f.Operators[i].ExpiresAt = expiry(now, ttl)
		op = f.Operators[i]
		return nil
	})
	if err != nil {
		return Operator{}, "", err
	}
	return op, token, nil
}

func normalizeSources(f *file) {
	for i := range f.Operators {
		f.Operators[i].Source = NormalizeSource(f.Operators[i].Source)
	}
}

func SetRole(path, id string, role Role) error {
	if _, ok := ParseRole(string(role)); !ok {
		return ErrBadRole
	}
	return update(path, func(f *file) error {
		i := find(f, id)
		if i < 0 {
			return ErrNotFound
		}
		f.Operators[i].Role = role
		f.Operators[i].RoleEpoch++
		return nil
	})
}

func List(path string) ([]Operator, error) {
	f, err := readFile(path)
	if err != nil {
		return nil, err
	}
	normalizeSources(&f)
	return f.Operators, nil
}

func (s *Store) List() ([]Operator, error) { return List(s.path) }

type Store struct {
	path       string
	logf       func(string, ...any)
	lastCheck  atomic.Int64
	mu         sync.RWMutex
	info       os.FileInfo
	ops        map[string]entry
	gen        uint64
	loadFailed bool
}

func Open(path string, logf func(string, ...any)) *Store {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	s := &Store{path: path, logf: logf}
	info, _ := os.Stat(path)
	s.load(info)
	return s
}

func (s *Store) load(info os.FileInfo) {
	s.info = info
	s.ops = nil
	s.loadFailed = false
	s.gen++
	f, err := readFile(s.path)
	if err == nil {
		s.ops, err = index(f)
	}
	if err == nil {
		s.logOddSources(f)
	}
	if err != nil {
		s.ops = nil
		s.loadFailed = true
		if fileBusy(err) {
			s.info = nil
		}
		s.logf("operators: %s ignored, zero named operators: %v", s.path, err)
	}
}

func (s *Store) logOddSources(f file) {
	for _, op := range f.Operators {
		if op.Source != "" && NormalizeSource(op.Source) != op.Source {
			s.logf("operators: %s: operator %q has source %q, loaded as %q", s.path, op.ID, op.Source, SourceLocal)
		}
	}
}

func (s *Store) Generation() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.gen
}

func (s *Store) LoadFailed() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.loadFailed
}

func (s *Store) unchanged(cur os.FileInfo) bool {
	if cur == nil || s.info == nil {
		return cur == s.info
	}
	return os.SameFile(s.info, cur) && s.info.ModTime().Equal(cur.ModTime()) &&
		s.info.Size() == cur.Size()
}

func (s *Store) refresh(now time.Time) {
	n := now.UnixNano()
	last := s.lastCheck.Load()
	if n-last < recheckEvery || !s.lastCheck.CompareAndSwap(last, n) {
		return
	}
	cur, _ := retryBusy(func() (os.FileInfo, error) { return os.Stat(s.path) })
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.unchanged(cur) {
		s.load(cur)
	}
}

func (s *Store) Lookup(token string, now time.Time) (Operator, bool) {
	id, ok := parseToken(token)
	if !ok {
		return Operator{}, false
	}
	s.refresh(now)
	s.mu.RLock()
	e, found := s.ops[id]
	s.mu.RUnlock()
	if !found {
		return Operator{}, false
	}
	got := sha256.Sum256([]byte(token))
	if subtle.ConstantTimeCompare(got[:], e.sum[:]) != 1 || !active(e.op, now) {
		return Operator{}, false
	}
	return e.op, true
}

func (s *Store) ActiveWithRole(role Role, now time.Time) []Operator {
	s.refresh(now)
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Operator
	for _, e := range s.ops {
		if e.op.Role == role && active(e.op, now) {
			out = append(out, e.op)
		}
	}
	return out
}

func (s *Store) Active(id string, now time.Time) (Operator, bool) {
	s.refresh(now)
	s.mu.RLock()
	e, found := s.ops[id]
	s.mu.RUnlock()
	if !found || !active(e.op, now) {
		return Operator{}, false
	}
	return e.op, true
}

func (s *Store) ActiveCount(now time.Time) int {
	s.refresh(now)
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := 0
	for _, e := range s.ops {
		if active(e.op, now) {
			n++
		}
	}
	return n
}

func parseToken(token string) (string, bool) {
	if len(token) > maxTokenLen {
		return "", false
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] != tokenPrefix || parts[1] == "" || parts[2] == "" {
		return "", false
	}
	return parts[1], true
}
