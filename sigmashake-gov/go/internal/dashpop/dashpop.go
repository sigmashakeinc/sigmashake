package dashpop

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	HeaderName = "X-SSG-PoP"

	Version = "v1"

	MaxSkew = 60 * time.Second

	NonceWindow = 120 * time.Second

	nonceTTL = NonceWindow + time.Second

	NonceCacheMax = 8192

	NonceBytes = 16
	SigBytes   = 32

	maxHeaderLen = 256
	maxTsDigits  = 12

	keyContext   = "ssg-pop-key-v1"
	msgPrefix    = "ssg-pop-v1\n"
	proofPrefix  = "ssg-pop-proof-v1\n"
	defaultHTTPP = 80
)

var (
	ErrMalformed      = errors.New("dashpop: malformed header")
	ErrStaleTimestamp = errors.New("dashpop: timestamp outside the allowed window")
	ErrHostPort       = errors.New("dashpop: host port does not match the listener")
	ErrNoKey          = errors.New("dashpop: no key")
	ErrBadSignature   = errors.New("dashpop: bad signature")
	ErrReplay         = errors.New("dashpop: nonce replayed")
	ErrNonceCacheFull = errors.New("dashpop: nonce cache full")
)

var b64enc = base64.RawURLEncoding

func b64(b []byte) string { return b64enc.EncodeToString(b) }

func mac(key []byte, parts ...string) []byte {
	h := hmac.New(sha256.New, key)
	for _, p := range parts {
		h.Write([]byte(p))
	}
	return h.Sum(nil)
}

func DeriveKey(token []byte) []byte {
	return mac(token, keyContext)
}

func signingMessage(method, host, requestURI string, ts string, nonce string) string {
	return msgPrefix + method + "\n" + host + "\n" + requestURI + "\n" + ts + "\n" + nonce
}

func NewNonce() []byte {
	n := make([]byte, NonceBytes)
	if _, err := rand.Read(n); err != nil {
		panic("dashpop: crypto/rand: " + err.Error())
	}
	return n
}

func Sign(key []byte, method, host, requestURI string, ts int64, nonce []byte) string {
	tsText := strconv.FormatInt(ts, 10)
	nonceText := b64(nonce)
	sig := mac(key, signingMessage(method, host, requestURI, tsText, nonceText))
	return Version + ";ts=" + tsText + ";nonce=" + nonceText + ";sig=" + b64(sig)
}

func NewHeader(key []byte, method, host, requestURI string, now time.Time) (header, nonce string) {
	n := NewNonce()
	return Sign(key, method, host, requestURI, now.Unix(), n), b64(n)
}

func Proof(key []byte, nonce, host string) string {
	return b64(mac(key, proofPrefix+nonce+"\n"+host))
}

func CheckProof(key []byte, nonce, host, proof string) bool {
	want := Proof(key, nonce, host)
	return subtle.ConstantTimeCompare([]byte(want), []byte(proof)) == 1
}

type Result struct {
	Key      []byte
	KeyIndex int
	Nonce    string
	Ts       int64
}

type parsedHeader struct {
	ts        int64
	tsText    string
	nonceText string
	sig       []byte
}

func parseHeader(h string) (parsedHeader, bool) {
	var p parsedHeader
	if h == "" || len(h) > maxHeaderLen {
		return p, false
	}
	parts := strings.Split(h, ";")
	if len(parts) != 4 || parts[0] != Version {
		return p, false
	}
	tsText, ok := strings.CutPrefix(parts[1], "ts=")
	if !ok || tsText == "" || len(tsText) > maxTsDigits {
		return p, false
	}
	for i := 0; i < len(tsText); i++ {
		if tsText[i] < '0' || tsText[i] > '9' {
			return p, false
		}
	}
	ts, err := strconv.ParseInt(tsText, 10, 64)
	if err != nil || strconv.FormatInt(ts, 10) != tsText {
		return p, false
	}
	nonceText, ok := strings.CutPrefix(parts[2], "nonce=")
	if !ok {
		return p, false
	}
	nonce, err := b64enc.Strict().DecodeString(nonceText)
	if err != nil || len(nonce) != NonceBytes {
		return p, false
	}
	sigText, ok := strings.CutPrefix(parts[3], "sig=")
	if !ok {
		return p, false
	}
	sig, err := b64enc.Strict().DecodeString(sigText)
	if err != nil || len(sig) != SigBytes {
		return p, false
	}
	return parsedHeader{ts: ts, tsText: tsText, nonceText: nonceText, sig: sig}, true
}

func hostPort(host string) (int, bool) {
	if host == "" {
		return 0, false
	}
	var portText string
	hasPort := false
	if host[0] == '[' {
		end := strings.IndexByte(host, ']')
		if end < 2 {
			return 0, false
		}
		rest := host[end+1:]
		if rest != "" {
			if rest[0] != ':' {
				return 0, false
			}
			portText, hasPort = rest[1:], true
		}
	} else {
		switch strings.Count(host, ":") {
		case 0:
		case 1:
			i := strings.IndexByte(host, ':')
			if i == 0 {
				return 0, false
			}
			portText, hasPort = host[i+1:], true
		default:
			return 0, false
		}
	}
	if !hasPort {
		return defaultHTTPP, true
	}
	if portText == "" || len(portText) > 5 {
		return 0, false
	}
	for i := 0; i < len(portText); i++ {
		if portText[i] < '0' || portText[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(portText)
	if err != nil || n < 1 || n > 65535 {
		return 0, false
	}
	return n, true
}

type nonceEntry struct {
	nonce   string
	expires time.Time
}

type Verifier struct {
	mu    sync.Mutex
	seen  map[string]struct{}
	queue []nonceEntry
	head  int
}

func NewVerifier() *Verifier {
	return &Verifier{seen: make(map[string]struct{})}
}

func (v *Verifier) Len() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return len(v.seen)
}

func (v *Verifier) purge(now time.Time) {
	for v.head < len(v.queue) && !v.queue[v.head].expires.After(now) {
		delete(v.seen, v.queue[v.head].nonce)
		v.queue[v.head] = nonceEntry{}
		v.head++
	}
	if v.head > 0 && v.head == len(v.queue) {
		v.queue, v.head = v.queue[:0], 0
	} else if v.head >= 1024 && v.head*2 >= len(v.queue) {
		n := copy(v.queue, v.queue[v.head:])
		for i := n; i < len(v.queue); i++ {
			v.queue[i] = nonceEntry{}
		}
		v.queue, v.head = v.queue[:n], 0
	}
}

func (v *Verifier) Verify(header, method, host, requestURI string, localPort int, keys [][]byte, now time.Time) (Result, error) {
	p, ok := parseHeader(header)
	if !ok {
		return Result{}, ErrMalformed
	}
	if strings.ContainsRune(method, '\n') || strings.ContainsRune(host, '\n') || strings.ContainsRune(requestURI, '\n') {
		return Result{}, ErrMalformed
	}
	skew := now.Unix() - p.ts
	if skew > int64(MaxSkew/time.Second) || skew < -int64(MaxSkew/time.Second) {
		return Result{}, ErrStaleTimestamp
	}
	port, ok := hostPort(host)
	if !ok || port != localPort {
		return Result{}, ErrHostPort
	}

	msg := signingMessage(method, host, requestURI, p.tsText, p.nonceText)
	matched := -1
	var matchedKey []byte
	usable := 0
	for i, k := range keys {
		if len(k) == 0 {
			continue
		}
		usable++
		want := mac(k, msg)
		if hmac.Equal(want, p.sig) && matched < 0 {
			matched, matchedKey = i, k
		}
	}
	if usable == 0 {
		return Result{}, ErrNoKey
	}
	if matched < 0 {
		return Result{}, ErrBadSignature
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	v.purge(now)
	if _, dup := v.seen[p.nonceText]; dup {
		return Result{}, ErrReplay
	}
	if len(v.seen) >= NonceCacheMax {
		return Result{}, ErrNonceCacheFull
	}
	v.seen[p.nonceText] = struct{}{}
	v.queue = append(v.queue, nonceEntry{nonce: p.nonceText, expires: now.Add(nonceTTL)})
	return Result{Key: matchedKey, KeyIndex: matched, Nonce: p.nonceText, Ts: p.ts}, nil
}
