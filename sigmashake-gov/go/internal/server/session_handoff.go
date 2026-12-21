package server

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	sessionHandoffDirName      = "serve-handoff"
	sessionHandoffFileName     = "sessions.json"
	sessionHandoffVersion      = 1
	sessionHandoffMaxAge       = 2 * time.Minute
	sessionHandoffSkew         = 5 * time.Second
	sessionHandoffMaxBytes     = 128 << 10
	sessionHandoffLabel        = "ssg-session-handoff-v1"
	sessionHandoffMaxPrincipal = 128
	envSessionHandoffNonce     = "SSG_SESSION_HANDOFF_NONCE"
	sessionHandoffNonceBytes   = 16
	sessionHandoffExecWindow   = 10 * time.Second
)

var (
	errHandoffNone        = errors.New("no session handoff file")
	errHandoffUnsafe      = errors.New("session handoff file or directory is not private to this user")
	errHandoffStale       = errors.New("session handoff file is too old")
	errHandoffCorrupt     = errors.New("session handoff file is not valid")
	errHandoffToken       = errors.New("session handoff file does not match the owner token")
	errHandoffNonce       = errors.New("session handoff file does not belong to this exec")
	errHandoffUnsupported = errors.New("session handoff is not supported on this platform")
)

type handoffSession struct {
	IDHash     string    `json:"id_hash"`
	Principal  string    `json:"principal"`
	Kind       int       `json:"kind"`
	Created    time.Time `json:"created"`
	LastActive time.Time `json:"last_active"`
	Expires    time.Time `json:"expires"`
}

type handoffBody struct {
	V         int              `json:"v"`
	WrittenAt time.Time        `json:"written_at"`
	Nonce     string           `json:"nonce"`
	Sessions  []handoffSession `json:"sessions"`
}

type handoffEnvelope struct {
	Body string `json:"body"`
	MAC  string `json:"mac"`
}

func sessionHandoffKey(token string) []byte {
	m := hmac.New(sha256.New, []byte(token))
	_, _ = m.Write([]byte(sessionHandoffLabel))
	return m.Sum(nil)
}

func sessionHandoffMAC(token string, body []byte) []byte {
	m := hmac.New(sha256.New, sessionHandoffKey(token))
	_, _ = m.Write(body)
	return m.Sum(nil)
}

func newHandoffNonce() (string, error) {
	var b [sessionHandoffNonceBytes]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

var handoffNonceCaptured = struct {
	mu    sync.Mutex
	nonce string
}{}

func init() {
	captureHandoffNonce()
}

func captureHandoffNonce() {
	v := strings.TrimSpace(os.Getenv(envSessionHandoffNonce))
	_ = os.Unsetenv(envSessionHandoffNonce)
	handoffNonceCaptured.mu.Lock()
	handoffNonceCaptured.nonce = v
	handoffNonceCaptured.mu.Unlock()
}

func takeHandoffNonce() string {
	handoffNonceCaptured.mu.Lock()
	defer handoffNonceCaptured.mu.Unlock()
	v := handoffNonceCaptured.nonce
	handoffNonceCaptured.nonce = ""
	return v
}

func dropEnv(env []string, key string) []string {
	prefix := key + "="
	out := env[:0:0]
	for _, kv := range env {
		if !strings.HasPrefix(kv, prefix) {
			out = append(out, kv)
		}
	}
	return out
}

func sealSessionHandoff(token, nonce string, now time.Time, list []handoffSession) ([]byte, error) {
	body, err := json.Marshal(handoffBody{V: sessionHandoffVersion, WrittenAt: now.UTC(), Nonce: nonce, Sessions: list})
	if err != nil {
		return nil, err
	}
	return json.Marshal(handoffEnvelope{
		Body: base64.StdEncoding.EncodeToString(body),
		MAC:  hex.EncodeToString(sessionHandoffMAC(token, body)),
	})
}

func openSessionHandoff(token, nonce string, now, execAt time.Time, raw []byte) ([]handoffSession, error) {
	if len(raw) == 0 || len(raw) > sessionHandoffMaxBytes {
		return nil, errHandoffCorrupt
	}
	var env handoffEnvelope
	if err := strictJSON(raw, &env); err != nil {
		return nil, errHandoffCorrupt
	}
	body, err := base64.StdEncoding.DecodeString(env.Body)
	if err != nil {
		return nil, errHandoffCorrupt
	}
	mac, err := hex.DecodeString(env.MAC)
	if err != nil {
		return nil, errHandoffCorrupt
	}
	if !hmac.Equal(mac, sessionHandoffMAC(token, body)) {
		return nil, errHandoffToken
	}
	var b handoffBody
	if err := strictJSON(body, &b); err != nil || b.V != sessionHandoffVersion {
		return nil, errHandoffCorrupt
	}
	if len(nonce) < 2*sessionHandoffNonceBytes || len(b.Nonce) != len(nonce) || !hmac.Equal([]byte(b.Nonce), []byte(nonce)) {
		return nil, errHandoffNonce
	}
	if age := now.Sub(b.WrittenAt); age > sessionHandoffMaxAge || age < -sessionHandoffSkew {
		return nil, errHandoffStale
	}
	if execAt.IsZero() {
		return nil, errHandoffStale
	}
	if gap := execAt.Sub(b.WrittenAt); gap > sessionHandoffExecWindow || gap < -sessionHandoffSkew {
		return nil, errHandoffStale
	}
	if len(b.Sessions) > authSessionMax {
		return nil, errHandoffCorrupt
	}
	return b.Sessions, nil
}

func strictJSON(raw []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return errHandoffCorrupt
	}
	return nil
}

func (h handoffSession) session(now time.Time, expiry bool) (authSession, bool) {
	var sess authSession
	raw, err := hex.DecodeString(h.IDHash)
	if err != nil || len(raw) != sha256.Size {
		return sess, false
	}
	copy(sess.idHash[:], raw)
	if h.Principal == "" || len(h.Principal) > sessionHandoffMaxPrincipal {
		return sess, false
	}
	for i := 0; i < len(h.Principal); i++ {
		if h.Principal[i] < 0x20 || h.Principal[i] == 0x7f {
			return sess, false
		}
	}
	kind := authSessionKind(h.Kind)
	if kind != authSessionKindCode && kind != authSessionKindLegacy {
		return sess, false
	}
	if h.Created.IsZero() || h.Created.After(now.Add(sessionHandoffSkew)) || h.LastActive.Before(h.Created) {
		return sess, false
	}
	created := h.Created
	if h.Expires.After(created.Add(authSessionAbsoluteLimit)) {
		return sess, false
	}
	if expiry && h.Expires.Before(created.Add(authSessionAbsoluteLimit)) {
		created = h.Expires.Add(-authSessionAbsoluteLimit)
	}
	last := h.LastActive
	if last.After(now) {
		last = now
	}
	sess.principal, sess.kind, sess.created, sess.lastActive = h.Principal, kind, created, last
	if expiry && (sess.expired(now, true) || !now.Before(h.Expires)) {
		return sess, false
	}
	return sess, true
}

func (s *authSessionStore) armHandoff(onRevoke func()) []handoffSession {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.purgeSessionsLocked(s.now())
	s.handoffArmed, s.handoffRevoked, s.onHandoffRevoke = true, false, onRevoke
	out := make([]handoffSession, 0, len(s.sessions))
	for _, sess := range s.sessions {
		if sess.frame {
			continue
		}
		out = append(out, handoffSession{
			IDHash:     hex.EncodeToString(sess.idHash[:]),
			Principal:  sess.principal,
			Kind:       int(sess.kind),
			Created:    sess.created.UTC(),
			LastActive: sess.lastActive.UTC(),
			Expires:    sess.created.Add(authSessionAbsoluteLimit).UTC(),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].IDHash < out[j].IDHash })
	return out
}

func (s *authSessionStore) handoffWasRevoked() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.handoffRevoked
}

func (s *authSessionStore) disarmHandoff() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handoffArmed, s.handoffRevoked, s.onHandoffRevoke = false, false, nil
}

func (s *authSessionStore) revokedLocked() func() {
	if !s.handoffArmed {
		return nil
	}
	s.handoffRevoked = true
	return s.onHandoffRevoke
}

func (s *authSessionStore) importHandoff(list []handoffSession) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.purgeSessionsLocked(now)
	kept := 0
	for _, h := range list {
		if len(s.sessions) >= authSessionMax {
			break
		}
		sess, ok := h.session(now, s.expiry)
		if !ok {
			continue
		}
		if _, dup := s.sessions[sess.idHash]; dup {
			continue
		}
		csrf, err := s.secret(authSessionCSRFPref)
		if err != nil {
			continue
		}
		sess.csrf, sess.csrfHash, sess.restored = csrf, sha256.Sum256([]byte(csrf)), true
		s.sessions[sess.idHash] = &sess
		s.byCSRF[sess.csrfHash] = sess.idHash
		kept++
	}
	return kept
}

func sessionHandoffFilePath(dir string) string {
	return filepath.Join(dir, sessionHandoffFileName)
}

func removeSessionHandoff(dir string) {
	if dir == "" {
		return
	}
	_ = os.Remove(sessionHandoffFilePath(dir))
}

var handoffWrite = writeSessionHandoff

func (r *Router) armSessionHandoff() string {
	if r == nil || r.sessions == nil || r.sessions.handoffDir == "" {
		return ""
	}
	token := r.ownerToken()
	if token == "" {
		return ""
	}
	dir := r.sessions.handoffDir
	list := r.sessions.armHandoff(func() { removeSessionHandoff(dir) })
	if len(list) == 0 {
		r.sessions.disarmHandoff()
		removeSessionHandoff(dir)
		return ""
	}
	nonce, err := newHandoffNonce()
	var raw []byte
	if err == nil {
		raw, err = sealSessionHandoff(token, nonce, r.sessions.now(), list)
	}
	if err == nil {
		err = handoffWrite(dir, raw)
	}
	if err != nil {
		r.sessions.disarmHandoff()
		removeSessionHandoff(dir)
		fmt.Fprintf(reexecLogOut, "[serve] sessions: handoff not written, sessions end with this image: %v\n", err)
		return ""
	}
	if r.sessions.handoffWasRevoked() {
		removeSessionHandoff(dir)
		return ""
	}
	fmt.Fprintf(reexecLogOut, "[serve] sessions: %d handed to the successor\n", len(list))
	return nonce
}

func (r *Router) discardSessionHandoff() {
	if r == nil || r.sessions == nil || r.sessions.handoffDir == "" {
		return
	}
	r.sessions.disarmHandoff()
	removeSessionHandoff(r.sessions.handoffDir)
}

func (r *Router) restoreSessionHandoffAtBoot() int {
	var execAt time.Time
	if reexecAtPeek > 0 {
		execAt = time.Unix(0, reexecAtPeek)
	}
	return r.restoreSessionHandoff(os.Getenv(envServeReexec) == "1", takeHandoffNonce(), execAt)
}

func (r *Router) restoreSessionHandoff(reexecBoot bool, nonce string, execAt time.Time) int {
	if r == nil || r.sessions == nil || r.sessions.handoffDir == "" {
		return 0
	}
	now := r.sessions.now()
	raw, err := takeSessionHandoff(r.sessions.handoffDir)
	if err != nil {
		if !errors.Is(err, errHandoffNone) && !errors.Is(err, errHandoffUnsupported) {
			fmt.Fprintf(reexecLogOut, "[serve] sessions: handoff ignored: %v\n", err)
		}
		return 0
	}
	if !reexecBoot {
		return 0
	}
	token := r.ownerToken()
	if token == "" {
		return 0
	}
	list, err := openSessionHandoff(token, nonce, now, execAt, raw)
	if err != nil {
		fmt.Fprintf(reexecLogOut, "[serve] sessions: handoff ignored: %v\n", err)
		return 0
	}
	n := r.sessions.importHandoff(list)
	fmt.Fprintf(reexecLogOut, "[serve] sessions: restored %d of %d after the reexec\n", n, len(list))
	return n
}
