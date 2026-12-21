package auditcrypt

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
)

const Prefix = "ssgenc1."

const (
	kidLen    = 8
	keyLen    = 32
	nonceLen  = 12
	tagLen    = 16
	minRawLen = nonceLen + tagLen
	aadLabel  = "ssg-audit-sensitive-v1"
)

var enc = base64.RawURLEncoding.Strict()

var b64Val = func() (t [256]byte) {
	for i := range t {
		t[i] = 0xFF
	}
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	for i := 0; i < len(alphabet); i++ {
		t[alphabet[i]] = byte(i)
	}
	return t
}()

const bufKeepBytes = 1 << 16

var bufPool = sync.Pool{New: func() any {
	b := make([]byte, 0, 512)
	return &b
}}

func getBuf(n int) *[]byte {
	bp := bufPool.Get().(*[]byte)
	if cap(*bp) < n {
		*bp = make([]byte, 0, n)
	}
	return bp
}

func putBuf(bp *[]byte) {
	b := (*bp)[:cap(*bp)]
	for i := range b {
		b[i] = 0
	}
	if cap(b) > bufKeepBytes {
		return
	}
	*bp = b[:0]
	bufPool.Put(bp)
}

func decodeShaped(dst []byte, payload string) []byte {
	var acc uint32
	var bits uint
	for i := 0; i < len(payload); i++ {
		acc = acc<<6 | uint32(b64Val[payload[i]])
		bits += 6
		if bits >= 8 {
			bits -= 8
			dst = append(dst, byte(acc>>bits))
			acc &= 1<<bits - 1
		}
	}
	return dst
}

type Keyring struct {
	active string
	aeads  map[string]cipher.AEAD
	aads   map[string][]byte
}

func NewKeyring(active string, keys map[string][]byte) (*Keyring, error) {
	if !validKID(active) {
		return nil, errors.New("auditcrypt: invalid active kid")
	}
	aeads := make(map[string]cipher.AEAD, len(keys))
	aads := make(map[string][]byte, len(keys))
	for kid, key := range keys {
		if !validKID(kid) {
			return nil, errors.New("auditcrypt: invalid kid")
		}
		if len(key) != keyLen {
			return nil, fmt.Errorf("auditcrypt: key for kid %s must be %d bytes", kid, keyLen)
		}
		var k [keyLen]byte
		copy(k[:], key)
		block, err := aes.NewCipher(k[:])
		if err != nil {
			return nil, errors.New("auditcrypt: cipher init failed")
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return nil, errors.New("auditcrypt: gcm init failed")
		}
		aeads[kid] = aead
		aads[kid] = aad(kid)
	}
	if _, ok := aeads[active]; !ok {
		return nil, errors.New("auditcrypt: active kid not in keyring")
	}
	return &Keyring{active: active, aeads: aeads, aads: aads}, nil
}

func (k *Keyring) aadFor(kid string) []byte {
	if a, ok := k.aads[kid]; ok {
		return a
	}
	return aad(kid)
}

func (k *Keyring) ActiveID() string {
	if k == nil {
		return ""
	}
	return k.active
}

func (k *Keyring) Seal(plain string) (string, error) {
	if k == nil {
		return "", errors.New("auditcrypt: nil keyring")
	}
	aead := k.aeads[k.active]
	bp := getBuf(nonceLen + len(plain) + tagLen)
	defer putBuf(bp)
	buf := (*bp)[:nonceLen]
	if _, err := rand.Read(buf); err != nil {
		return "", errors.New("auditcrypt: nonce generation failed")
	}
	buf = append(buf, plain...)
	buf = aead.Seal(buf[:nonceLen], buf[:nonceLen], buf[nonceLen:], k.aadFor(k.active))
	var sb strings.Builder
	sb.Grow(len(Prefix) + kidLen + 1 + enc.EncodedLen(len(buf)))
	sb.WriteString(Prefix)
	sb.WriteString(k.active)
	sb.WriteByte('.')
	var chunk [sealEncChunkIn / 3 * 4]byte
	for len(buf) > 0 {
		n := min(len(buf), sealEncChunkIn)
		m := enc.EncodedLen(n)
		enc.Encode(chunk[:m], buf[:n])
		sb.Write(chunk[:m])
		buf = buf[n:]
	}
	return sb.String(), nil
}

const sealEncChunkIn = 576

func (k *Keyring) Open(s string) (string, bool) {
	if k == nil {
		return "", false
	}
	kid, payload, ok := shape(s)
	if !ok {
		return "", false
	}
	aead, ok := k.aeads[kid]
	if !ok {
		return "", false
	}
	bp := getBuf(len(payload) * 6 / 8)
	defer putBuf(bp)
	raw := decodeShaped((*bp)[:0], payload)
	plain, err := aead.Open(raw[nonceLen:nonceLen], raw[:nonceLen], raw[nonceLen:], k.aadFor(kid))
	if err != nil {
		return "", false
	}
	return string(plain), true
}

func IsCiphertext(s string) bool {
	_, _, ok := shape(s)
	return ok
}

func KeyIDOf(s string) (string, bool) {
	kid, _, ok := shape(s)
	return kid, ok
}

func shape(s string) (kid, payload string, ok bool) {
	if len(s) < len(Prefix)+kidLen+1 || !strings.HasPrefix(s, Prefix) {
		return "", "", false
	}
	rest := s[len(Prefix):]
	kid = rest[:kidLen]
	if !validKID(kid) || rest[kidLen] != '.' {
		return "", "", false
	}
	payload = rest[kidLen+1:]
	n := len(payload)
	if n%4 == 1 || n*6/8 < minRawLen {
		return "", "", false
	}
	for i := 0; i < n; i++ {
		if b64Val[payload[i]] == 0xFF {
			return "", "", false
		}
	}
	switch n % 4 {
	case 2:
		if b64Val[payload[n-1]]&0x0F != 0 {
			return "", "", false
		}
	case 3:
		if b64Val[payload[n-1]]&0x03 != 0 {
			return "", "", false
		}
	}
	return kid, payload, true
}

func parse(s string) (kid string, raw []byte, ok bool) {
	kid, payload, ok := shape(s)
	if !ok {
		return "", nil, false
	}
	raw, err := enc.DecodeString(payload)
	if err != nil || len(raw) < minRawLen || enc.EncodedLen(len(raw)) != len(payload) {
		return "", nil, false
	}
	return kid, raw, true
}

func validKID(kid string) bool {
	if len(kid) != kidLen {
		return false
	}
	for i := 0; i < len(kid); i++ {
		c := kid[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func aad(kid string) []byte {
	b := make([]byte, 0, len(aadLabel)+1+len(kid))
	b = append(b, aadLabel...)
	b = append(b, 0)
	return append(b, kid...)
}
