package supplychain

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

const dsseMaxInput = 1 << 20

type Signature struct {
	KeyID string `json:"keyid"`
	Sig   string `json:"sig"`
}

type Envelope struct {
	PayloadType string      `json:"payloadType"`
	Payload     string      `json:"payload"`
	Signatures  []Signature `json:"signatures"`
}

type DetachedSig struct {
	PayloadType string `json:"payloadType"`
	KeyID       string `json:"keyid"`
	Sig         string `json:"sig"`
}

func PAE(payloadType string, body []byte) []byte {
	out := make([]byte, 0, len("DSSEv1 ")+len(payloadType)+len(body)+24)
	out = append(out, "DSSEv1 "...)
	out = strconv.AppendInt(out, int64(len(payloadType)), 10)
	out = append(out, ' ')
	out = append(out, payloadType...)
	out = append(out, ' ')
	out = strconv.AppendInt(out, int64(len(body)), 10)
	out = append(out, ' ')
	out = append(out, body...)
	return out
}

func SignEnvelope(payloadType string, body []byte, priv ed25519.PrivateKey, keyID string) Envelope {
	sig := ed25519.Sign(priv, PAE(payloadType, body))
	return Envelope{
		PayloadType: payloadType,
		Payload:     base64.StdEncoding.EncodeToString(body),
		Signatures: []Signature{{
			KeyID: keyID,
			Sig:   base64.StdEncoding.EncodeToString(sig),
		}},
	}
}

func OpenEnvelope(env Envelope, wantPayloadType, pubSPKIHex string) ([]byte, error) {
	pub, err := ParseEd25519SPKIHex(pubSPKIHex)
	if err != nil {
		return nil, err
	}
	if env.PayloadType != wantPayloadType {
		return nil, fmt.Errorf("dsse: payloadType %q does not match wanted %q", env.PayloadType, wantPayloadType)
	}
	body, err := dsseStrictB64(env.Payload)
	if err != nil {
		return nil, fmt.Errorf("dsse: payload: %w", err)
	}
	if len(env.Signatures) == 0 {
		return nil, errors.New("dsse: envelope has no signatures")
	}
	pae := PAE(env.PayloadType, body)
	for i, s := range env.Signatures {
		raw, err := dsseStrictB64(s.Sig)
		if err != nil {
			return nil, fmt.Errorf("dsse: signature %d: %w", i, err)
		}
		if len(raw) == ed25519.SignatureSize && ed25519.Verify(pub, pae, raw) {
			return body, nil
		}
	}
	return nil, errors.New("dsse: no signature verifies against the pinned public key")
}

func SignDetached(payloadType string, body []byte, priv ed25519.PrivateKey, keyID string) DetachedSig {
	sig := ed25519.Sign(priv, PAE(payloadType, body))
	return DetachedSig{
		PayloadType: payloadType,
		KeyID:       keyID,
		Sig:         base64.StdEncoding.EncodeToString(sig),
	}
}

func VerifyDetached(sig DetachedSig, wantPayloadType string, body []byte, pubSPKIHex string) error {
	pub, err := ParseEd25519SPKIHex(pubSPKIHex)
	if err != nil {
		return err
	}
	if sig.PayloadType != wantPayloadType {
		return fmt.Errorf("dsse: detached payloadType %q does not match wanted %q", sig.PayloadType, wantPayloadType)
	}
	raw, err := dsseStrictB64(sig.Sig)
	if err != nil {
		return fmt.Errorf("dsse: detached signature: %w", err)
	}
	if len(raw) != ed25519.SignatureSize || !ed25519.Verify(pub, PAE(wantPayloadType, body), raw) {
		return errors.New("dsse: detached signature does not verify against the pinned public key")
	}
	return nil
}

func ParseEd25519SPKIHex(spkiHex string) (ed25519.PublicKey, error) {
	der, err := hex.DecodeString(strings.TrimSpace(spkiHex))
	if err != nil {
		return nil, errors.New("dsse: public key is not valid hex")
	}
	parsed, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, errors.New("dsse: public key is not a valid SPKI")
	}
	pub, ok := parsed.(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("dsse: public key is not Ed25519")
	}
	return pub, nil
}

func PublicKeySPKIHex(pub ed25519.PublicKey) (string, error) {
	if len(pub) != ed25519.PublicKeySize {
		return "", errors.New("dsse: not an Ed25519 public key")
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return "", errors.New("dsse: cannot marshal public key")
	}
	return hex.EncodeToString(der), nil
}

func LoadEd25519PKCS8Hex(path string) (ed25519.PrivateKey, error) {
	raw, err := dsseReadFileCapped(path)
	if err != nil {
		return nil, err
	}
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return nil, errors.New("dsse: private key file is empty")
	}
	der, err := hex.DecodeString(text)
	if err != nil {
		return nil, errors.New("dsse: private key file is not valid hex")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return nil, errors.New("dsse: private key file is not a valid PKCS#8 key")
	}
	priv, ok := parsed.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("dsse: private key file is not an Ed25519 key")
	}
	return priv, nil
}

func FileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func ReadEnvelope(r io.Reader) (Envelope, error) {
	var env Envelope
	if err := dsseDecodeJSON(r, &env); err != nil {
		return Envelope{}, err
	}
	return env, nil
}

func ReadDetachedSig(r io.Reader) (DetachedSig, error) {
	var sig DetachedSig
	if err := dsseDecodeJSON(r, &sig); err != nil {
		return DetachedSig{}, err
	}
	return sig, nil
}

func dsseDecodeJSON(r io.Reader, v any) error {
	data, err := dsseReadCapped(r)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("dsse: invalid JSON: %w", err)
	}
	return nil
}

func dsseReadCapped(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, dsseMaxInput+1))
	if err != nil {
		return nil, err
	}
	if len(data) > dsseMaxInput {
		return nil, fmt.Errorf("dsse: input exceeds %d bytes", dsseMaxInput)
	}
	return data, nil
}

func dsseReadFileCapped(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return dsseReadCapped(f)
}

func dsseStrictB64(s string) ([]byte, error) {
	b, err := base64.StdEncoding.Strict().DecodeString(s)
	if err != nil {
		return nil, errors.New("invalid base64")
	}
	return b, nil
}
