package server

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"sync"
	"time"
)

const (
	authSessionIdleLimit     = 30 * time.Minute
	authSessionAbsoluteLimit = 12 * time.Hour
	authSessionMax           = 64
	authCodeTTL              = 60 * time.Second
	authCodeMax              = 32

	authPrincipalOwner = "owner"

	authSessionIDPrefix = "ssg-sid1."
	authSessionCSRFPref = "ssg-csrf1."
	authCodePrefix      = "ssg-code1."
	authSecretBytes     = 32
)

var ErrCodeStoreFull = errors.New("session: exchange code store is full")

type authSessionKind int

const (
	authSessionKindCode authSessionKind = iota
	authSessionKindLegacy
)

type authSession struct {
	idHash     [sha256.Size]byte
	csrfHash   [sha256.Size]byte
	csrf       string
	principal  string
	kind       authSessionKind
	frame      bool
	created    time.Time
	lastActive time.Time
	restored   bool
}

type authCodeGrant struct {
	principal string
	next      string
	frame     bool
}

type authCodeEntry struct {
	grant   authCodeGrant
	expires time.Time
}

type authSessionStore struct {
	rand            io.Reader
	handoffDir      string
	now             func() time.Time
	sessions        map[[sha256.Size]byte]*authSession
	byCSRF          map[[sha256.Size]byte][sha256.Size]byte
	codes           map[[sha256.Size]byte]authCodeEntry
	epoch           uint64
	onHandoffRevoke func()
	mu              sync.Mutex
	expiry          bool
	handoffArmed    bool
	handoffRevoked  bool
}

func newAuthSessionStore() *authSessionStore {
	return &authSessionStore{
		now:      time.Now,
		rand:     rand.Reader,
		sessions: map[[sha256.Size]byte]*authSession{},
		byCSRF:   map[[sha256.Size]byte][sha256.Size]byte{},
		codes:    map[[sha256.Size]byte]authCodeEntry{},
	}
}

func (s *authSessionStore) secret(prefix string) (string, error) {
	var b [authSecretBytes]byte
	if _, err := io.ReadFull(s.rand, b[:]); err != nil {
		return "", err
	}
	return prefix + base64.RawURLEncoding.EncodeToString(b[:]), nil
}

func (sess *authSession) expired(now time.Time, expiry bool) bool {
	if !expiry {
		return false
	}
	if now.Sub(sess.created) >= authSessionAbsoluteLimit {
		return true
	}
	if sess.kind == authSessionKindLegacy {
		return false
	}
	return now.Sub(sess.lastActive) >= authSessionIdleLimit
}

func (s *authSessionStore) dropLocked(sess *authSession) {
	delete(s.byCSRF, sess.csrfHash)
	delete(s.sessions, sess.idHash)
}

func (s *authSessionStore) purgeSessionsLocked(now time.Time) {
	for _, sess := range s.sessions {
		if sess.expired(now, s.expiry) {
			s.dropLocked(sess)
		}
	}
}

func (s *authSessionStore) evictLeastActiveLocked() bool {
	var oldest *authSession
	for _, sess := range s.sessions {
		if oldest == nil || sess.lastActive.Before(oldest.lastActive) ||
			(sess.lastActive.Equal(oldest.lastActive) && sess.created.Before(oldest.created)) {
			oldest = sess
		}
	}
	if oldest != nil {
		s.dropLocked(oldest)
		return true
	}
	return false
}

func (s *authSessionStore) Create(principal string, kind authSessionKind, frame bool) (string, authSession, error) {
	id, sess, guard, err := s.create(principal, kind, frame)
	if guard != nil {
		guard()
	}
	return id, sess, err
}

func (s *authSessionStore) create(principal string, kind authSessionKind, frame bool) (string, authSession, func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, err := s.secret(authSessionIDPrefix)
	if err != nil {
		return "", authSession{}, nil, err
	}
	csrf, err := s.secret(authSessionCSRFPref)
	if err != nil {
		return "", authSession{}, nil, err
	}
	now := s.now()
	s.purgeSessionsLocked(now)
	var guard func()
	for len(s.sessions) >= authSessionMax {
		if s.evictLeastActiveLocked() {
			guard = s.revokedLocked()
		}
	}
	sess := &authSession{
		idHash:     sha256.Sum256([]byte(id)),
		csrfHash:   sha256.Sum256([]byte(csrf)),
		csrf:       csrf,
		principal:  principal,
		kind:       kind,
		frame:      frame,
		created:    now,
		lastActive: now,
	}
	s.sessions[sess.idHash] = sess
	s.byCSRF[sess.csrfHash] = sess.idHash
	return id, *sess, guard, nil
}

func (s *authSessionStore) liveLocked(idHash [sha256.Size]byte) *authSession {
	sess := s.sessions[idHash]
	if sess == nil {
		return nil
	}
	if sess.expired(s.now(), s.expiry) {
		s.dropLocked(sess)
		return nil
	}
	return sess
}

func (s *authSessionStore) Lookup(id string) (authSession, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess := s.liveLocked(sha256.Sum256([]byte(id)))
	if sess == nil {
		return authSession{}, false
	}
	return *sess, true
}

func (s *authSessionStore) LookupByCSRF(csrf string) (authSession, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idHash, ok := s.byCSRF[sha256.Sum256([]byte(csrf))]
	if !ok {
		return authSession{}, false
	}
	sess := s.liveLocked(idHash)
	if sess == nil {
		return authSession{}, false
	}
	return *sess, true
}

func (s *authSessionStore) Touch(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess := s.liveLocked(sha256.Sum256([]byte(id)))
	if sess == nil {
		return false
	}
	sess.lastActive = s.now()
	return true
}

func (s *authSessionStore) TouchByCSRF(csrf string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	idHash, ok := s.byCSRF[sha256.Sum256([]byte(csrf))]
	if !ok {
		return false
	}
	sess := s.liveLocked(idHash)
	if sess == nil {
		return false
	}
	sess.lastActive = s.now()
	return true
}

func (s *authSessionStore) Revoke(id string) bool {
	ok, guard := s.revoke(id)
	if guard != nil {
		guard()
	}
	return ok
}

func (s *authSessionStore) revoke(id string) (bool, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess := s.sessions[sha256.Sum256([]byte(id))]
	if sess == nil {
		return false, nil
	}
	s.dropLocked(sess)
	return true, s.revokedLocked()
}

func (s *authSessionStore) RevokeOperator(principal string) int {
	n, guard := s.revokeOperator(principal)
	if guard != nil {
		guard()
	}
	return n
}

func (s *authSessionStore) revokeOperator(principal string) (int, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, sess := range s.sessions {
		if sess.principal == principal {
			s.dropLocked(sess)
			n++
		}
	}
	if n == 0 {
		return 0, nil
	}
	return n, s.revokedLocked()
}

func (s *authSessionStore) RevokeAll() uint64 {
	epoch, guard := s.revokeAll()
	if guard != nil {
		guard()
	}
	return epoch
}

func (s *authSessionStore) revokeAll() (uint64, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions = map[[sha256.Size]byte]*authSession{}
	s.byCSRF = map[[sha256.Size]byte][sha256.Size]byte{}
	s.codes = map[[sha256.Size]byte]authCodeEntry{}
	s.epoch++
	return s.epoch, s.revokedLocked()
}

func (s *authSessionStore) Epoch() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.epoch
}

func (s *authSessionStore) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.purgeSessionsLocked(s.now())
	return len(s.sessions)
}

func (s *authSessionStore) IssueCode(grant authCodeGrant) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for h, c := range s.codes {
		if !now.Before(c.expires) {
			delete(s.codes, h)
		}
	}
	if len(s.codes) >= authCodeMax {
		return "", ErrCodeStoreFull
	}
	code, err := s.secret(authCodePrefix)
	if err != nil {
		return "", err
	}
	s.codes[sha256.Sum256([]byte(code))] = authCodeEntry{grant: grant, expires: now.Add(authCodeTTL)}
	return code, nil
}

func (s *authSessionStore) RedeemCode(code string) (authCodeGrant, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := sha256.Sum256([]byte(code))
	c, ok := s.codes[h]
	if !ok {
		return authCodeGrant{}, false
	}
	delete(s.codes, h)
	if !s.now().Before(c.expires) {
		return authCodeGrant{}, false
	}
	return c.grant, true
}
