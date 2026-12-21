package dashauth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"time"
)

const (
	HeaderName = "X-SSG-PoP"

	Version = "v1"

	NonceBytes = 16

	keyContext  = "ssg-pop-key-v1"
	msgPrefix   = "ssg-pop-v1\n"
	proofPrefix = "ssg-pop-proof-v1\n"
)

var ErrForeign = errors.New("dashauth: response proof does not match: foreign listener")

var b64enc = base64.RawURLEncoding

func b64(b []byte) string { return b64enc.EncodeToString(b) }

func mac(key []byte, parts ...string) []byte {
	h := hmac.New(sha256.New, key)
	for _, p := range parts {
		h.Write([]byte(p))
	}
	return h.Sum(nil)
}

func DeriveKey(token []byte) []byte { return mac(token, keyContext) }

func Sign(key []byte, method, host, requestURI string, ts int64, nonce []byte) string {
	tsText := strconv.FormatInt(ts, 10)
	nonceText := b64(nonce)
	sig := mac(key, msgPrefix+method+"\n"+host+"\n"+requestURI+"\n"+tsText+"\n"+nonceText)
	return Version + ";ts=" + tsText + ";nonce=" + nonceText + ";sig=" + b64(sig)
}

func Proof(key []byte, nonce, host string) string {
	return b64(mac(key, proofPrefix+nonce+"\n"+host))
}

type Signer struct {
	key   []byte
	now   func() time.Time
	nonce func() []byte
}

func NewSigner(token []byte) *Signer {
	return &Signer{key: DeriveKey(token), now: time.Now, nonce: randomNonce}
}

func randomNonce() []byte {
	n := make([]byte, NonceBytes)
	if _, err := rand.Read(n); err != nil {
		panic("dashauth: crypto/rand: " + err.Error())
	}
	return n
}

func (s *Signer) Header(method, host, requestURI string) (header, nonce string) {
	n := s.nonce()
	return Sign(s.key, method, host, requestURI, s.now().Unix(), n), b64(n)
}

func (s *Signer) SignRequest(req *http.Request) (nonce string) {
	host := req.Host
	if host == "" {
		host = req.URL.Host
	}
	header, nonce := s.Header(req.Method, host, req.URL.RequestURI())
	req.Header.Set(HeaderName, header)
	return nonce
}

func (s *Signer) VerifyProof(nonce, host, proof string) error {
	want := Proof(s.key, nonce, host)
	if subtle.ConstantTimeCompare([]byte(want), []byte(proof)) != 1 {
		return ErrForeign
	}
	return nil
}
