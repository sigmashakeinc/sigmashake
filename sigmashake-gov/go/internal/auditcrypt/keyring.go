package auditcrypt

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

var (
	ErrKEKNotFound     = errors.New("auditcrypt: key-encryption key not found")
	ErrKEKUnavailable  = errors.New("auditcrypt: key-encryption key store unavailable or locked")
	ErrKEKUnreachable  = errors.New("auditcrypt: key-encryption key store did not return the stored key")
	ErrKeyringInvalid  = errors.New("auditcrypt: keyring file invalid")
	ErrCreateForbidden = errors.New("auditcrypt: keyring creation not permitted in an app sandbox")
)

type KEKStore interface {
	Name() string
	Get(ctx context.Context, account string) ([]byte, error)
	Put(ctx context.Context, account string, secret []byte) error
	Delete(ctx context.Context, account string) error
}

type StoreResolver func(provider string) (KEKStore, error)

const (
	keyringVersion = 1
	EncryptionOn   = "on"
	EncryptionOff  = "off"

	dekWrapLabel  = "ssg-audit-dek-wrap-v1"
	sealWrapLabel = "ssg-audit-seal-wrap-v1"

	maxKeyringFile = 1 << 20
	lockStale      = 30 * time.Second
	lockPoll       = 10 * time.Millisecond
	sandboxEnv     = "APP_SANDBOX_CONTAINER_ID"
)

type keyFile struct {
	Version    int     `json:"version"`
	KEK        kekRef  `json:"kek"`
	Encryption string  `json:"encryption"`
	DEK        dekSet  `json:"dek"`
	Seal       sealSet `json:"seal"`
	InputFPKey string  `json:"input_fp_key"`
}

type kekRef struct {
	Provider string `json:"provider"`
	Account  string `json:"account"`
}

type dekSet struct {
	Active string     `json:"active"`
	Keys   []dekEntry `json:"keys"`
}

type dekEntry struct {
	KID     string `json:"kid"`
	Wrapped string `json:"wrapped"`
	Created string `json:"created"`
}

type sealSet struct {
	Active string      `json:"active"`
	Keys   []sealEntry `json:"keys"`
}

type sealEntry struct {
	KID         string `json:"kid"`
	WrappedSeed string `json:"wrapped_seed,omitempty"`
	Pub         string `json:"pub"`
	Created     string `json:"created"`
	Retired     string `json:"retired,omitempty"`
}

type Public struct {
	Provider   string
	Account    string
	Encryption string
	ActiveDEK  string
	DEKKids    []string
	SealActive string
	SealKeys   map[string]ed25519.PublicKey
	InputFPKey []byte
}

type SealSigner struct {
	Sign   func(msg []byte) []byte
	KeyID  string
	Public ed25519.PublicKey
}

type Loaded struct {
	ring   *Keyring
	signer SealSigner
	pub    *Public
}

func (l *Loaded) Keyring() *Keyring { return l.ring }

func (l *Loaded) SealSigner() SealSigner { return l.signer }

func (l *Loaded) Public() *Public { return l.pub }

func Load(ctx context.Context, path string, resolve StoreResolver) (*Loaded, error) {
	f, err := readKeyFile(path)
	if err != nil {
		return nil, err
	}
	return openWithStore(ctx, f, resolve)
}

func ReadPublic(path string) (*Public, error) {
	f, err := readKeyFile(path)
	if err != nil {
		return nil, err
	}
	return f.public()
}

func LoadOrCreate(ctx context.Context, path string, create KEKStore, resolve StoreResolver) (*Loaded, error) {
	exists, err := fileExists(path)
	if err != nil {
		return nil, err
	}
	if exists {
		return Load(ctx, path, resolve)
	}
	if os.Getenv(sandboxEnv) != "" {
		return nil, ErrCreateForbidden
	}
	if create == nil || create.Name() == "" {
		return nil, errors.New("auditcrypt: no store to create the keyring with")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("auditcrypt: keyring directory: %w", err)
	}
	release, appeared, err := acquireLock(ctx, path)
	if err != nil {
		return nil, err
	}
	if appeared {
		return Load(ctx, path, resolve)
	}
	defer release()
	if exists, err = fileExists(path); err != nil {
		return nil, err
	} else if exists {
		return Load(ctx, path, resolve)
	}
	return createKeyring(ctx, path, create, resolve)
}

func createKeyring(ctx context.Context, path string, store KEKStore, resolve StoreResolver) (*Loaded, error) {
	kek, err := randBytes(keyLen)
	if err != nil {
		return nil, err
	}
	defer zero(kek)
	acct, err := randBytes(8)
	if err != nil {
		return nil, err
	}
	account := "audit-kek-" + hex.EncodeToString(acct)

	if err := store.Put(ctx, account, kek); err != nil {
		_ = store.Delete(ctx, account)
		return nil, fmt.Errorf("%w: put failed: %v", ErrKEKUnreachable, err)
	}
	back, err := store.Get(ctx, account)
	if err != nil {
		_ = store.Delete(ctx, account)
		return nil, fmt.Errorf("%w: read-back failed: %v", ErrKEKUnreachable, err)
	}
	same := subtle.ConstantTimeCompare(kek, back) == 1
	zero(back)
	if !same {
		_ = store.Delete(ctx, account)
		return nil, fmt.Errorf("%w: read-back differs", ErrKEKUnreachable)
	}

	f, err := newKeyFile(store.Name(), account, kek)
	if err != nil {
		_ = store.Delete(ctx, account)
		return nil, err
	}
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		_ = store.Delete(ctx, account)
		return nil, errors.New("auditcrypt: keyring encode failed")
	}
	data = append(data, '\n')
	if err := publishNew(path, data); err != nil {
		_ = store.Delete(ctx, account)
		if errors.Is(err, errKeyringExists) {
			return Load(ctx, path, resolve)
		}
		return nil, fmt.Errorf("auditcrypt: write keyring: %w", err)
	}
	return openWithKEK(f, kek)
}

func newKeyFile(provider, account string, kek []byte) (*keyFile, error) {
	now := time.Now().UTC().Format(time.RFC3339)

	dek, err := randBytes(keyLen)
	if err != nil {
		return nil, err
	}
	defer zero(dek)
	dekKID, err := randKID()
	if err != nil {
		return nil, err
	}
	wrappedDEK, err := wrap(kek, dekWrapLabel, dekKID, dek)
	if err != nil {
		return nil, err
	}

	seed, err := randBytes(ed25519.SeedSize)
	if err != nil {
		return nil, err
	}
	defer zero(seed)
	priv := ed25519.NewKeyFromSeed(seed)
	defer zero(priv)
	pub := priv.Public().(ed25519.PublicKey)
	sealKID, err := sealKeyID(pub)
	if err != nil {
		return nil, err
	}
	wrappedSeed, err := wrap(kek, sealWrapLabel, sealKID, seed)
	if err != nil {
		return nil, err
	}

	fp, err := randBytes(keyLen)
	if err != nil {
		return nil, err
	}
	defer zero(fp)

	return &keyFile{
		Version:    keyringVersion,
		KEK:        kekRef{Provider: provider, Account: account},
		Encryption: EncryptionOn,
		DEK: dekSet{
			Active: dekKID,
			Keys:   []dekEntry{{KID: dekKID, Wrapped: wrappedDEK, Created: now}},
		},
		Seal: sealSet{
			Active: sealKID,
			Keys: []sealEntry{{
				KID:         sealKID,
				WrappedSeed: wrappedSeed,
				Pub:         base64.StdEncoding.EncodeToString(pub),
				Created:     now,
			}},
		},
		InputFPKey: base64.StdEncoding.EncodeToString(fp),
	}, nil
}

func openWithStore(ctx context.Context, f *keyFile, resolve StoreResolver) (*Loaded, error) {
	if _, err := f.public(); err != nil {
		return nil, err
	}
	if resolve == nil {
		return nil, errors.New("auditcrypt: no store resolver")
	}
	store, err := resolve(f.KEK.Provider)
	if err != nil {
		return nil, fmt.Errorf("auditcrypt: resolve store %q: %w", f.KEK.Provider, err)
	}
	if store == nil {
		return nil, fmt.Errorf("%w: no store for provider %q", ErrKEKUnavailable, f.KEK.Provider)
	}
	kek, err := store.Get(ctx, f.KEK.Account)
	if err != nil {
		return nil, fmt.Errorf("auditcrypt: read key-encryption key: %w", err)
	}
	defer zero(kek)
	return openWithKEK(f, kek)
}

func openWithKEK(f *keyFile, kek []byte) (*Loaded, error) {
	if len(kek) != keyLen {
		return nil, fmt.Errorf("%w: key-encryption key has the wrong length", ErrKeyringInvalid)
	}
	pub, err := f.public()
	if err != nil {
		return nil, err
	}

	keys := make(map[string][]byte, len(f.DEK.Keys))
	defer func() {
		for _, k := range keys {
			zero(k)
		}
	}()
	for _, e := range f.DEK.Keys {
		k, err := unwrap(kek, dekWrapLabel, e.KID, e.Wrapped)
		if err != nil {
			return nil, err
		}
		if len(k) != keyLen {
			zero(k)
			return nil, fmt.Errorf("%w: data key has the wrong length", ErrKeyringInvalid)
		}
		keys[e.KID] = k
	}
	ring, err := NewKeyring(f.DEK.Active, keys)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrKeyringInvalid, err)
	}

	var active *sealEntry
	for i := range f.Seal.Keys {
		if f.Seal.Keys[i].KID == f.Seal.Active {
			active = &f.Seal.Keys[i]
		}
	}
	seed, err := unwrap(kek, sealWrapLabel, active.KID, active.WrappedSeed)
	if err != nil {
		return nil, err
	}
	defer zero(seed)
	if len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("%w: seal seed has the wrong length", ErrKeyringInvalid)
	}
	priv := ed25519.NewKeyFromSeed(seed)
	derived := priv.Public().(ed25519.PublicKey)
	if !derived.Equal(pub.SealKeys[active.KID]) {
		zero(priv)
		return nil, fmt.Errorf("%w: seal seed does not match its public key", ErrKeyringInvalid)
	}
	signer := SealSigner{
		Sign:   func(msg []byte) []byte { return ed25519.Sign(priv, msg) },
		KeyID:  active.KID,
		Public: append(ed25519.PublicKey(nil), derived...),
	}
	return &Loaded{ring: ring, signer: signer, pub: pub}, nil
}

func (f *keyFile) public() (*Public, error) {
	bad := func(msg string) (*Public, error) {
		return nil, fmt.Errorf("%w: %s", ErrKeyringInvalid, msg)
	}
	if f.Version != keyringVersion {
		return bad("unsupported version")
	}
	if f.KEK.Provider == "" || f.KEK.Account == "" {
		return bad("kek provider or account missing")
	}
	if f.Encryption != EncryptionOn && f.Encryption != EncryptionOff {
		return bad("encryption must be on or off")
	}

	dekKids := make([]string, 0, len(f.DEK.Keys))
	seen := make(map[string]bool, len(f.DEK.Keys))
	for _, e := range f.DEK.Keys {
		if !validKID(e.KID) || seen[e.KID] || e.Wrapped == "" {
			return bad("data key entry invalid")
		}
		seen[e.KID] = true
		dekKids = append(dekKids, e.KID)
	}
	if !seen[f.DEK.Active] {
		return bad("active data key not in keyring")
	}
	sort.Strings(dekKids)

	seals := make(map[string]ed25519.PublicKey, len(f.Seal.Keys))
	var activeOK bool
	for _, e := range f.Seal.Keys {
		raw, err := base64.StdEncoding.DecodeString(e.Pub)
		if err != nil || len(raw) != ed25519.PublicKeySize {
			return bad("seal public key invalid")
		}
		pk := ed25519.PublicKey(raw)
		kid, err := sealKeyID(pk)
		if err != nil || kid != e.KID {
			return bad("seal kid does not match its public key")
		}
		if _, dup := seals[kid]; dup {
			return bad("duplicate seal kid")
		}
		seals[kid] = pk
		if kid == f.Seal.Active {
			if e.Retired != "" || e.WrappedSeed == "" {
				return bad("active seal key retired or without seed")
			}
			activeOK = true
		}
	}
	if !activeOK {
		return bad("active seal key not in keyring")
	}

	fp, err := base64.StdEncoding.DecodeString(f.InputFPKey)
	if err != nil || len(fp) != keyLen {
		return bad("input_fp_key invalid")
	}
	return &Public{
		Provider:   f.KEK.Provider,
		Account:    f.KEK.Account,
		Encryption: f.Encryption,
		ActiveDEK:  f.DEK.Active,
		DEKKids:    dekKids,
		SealActive: f.Seal.Active,
		SealKeys:   seals,
		InputFPKey: fp,
	}, nil
}

func ReadInputFPKey(path string) ([]byte, error) {
	fh, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	bp := fpReadBufs.Get().(*[fpReadBufLen]byte)
	n, rerr := io.ReadFull(fh, bp[:])
	_ = fh.Close()
	release := func() {
		clear(bp[:n])
		fpReadBufs.Put(bp)
	}
	if rerr != nil && !errors.Is(rerr, io.EOF) && !errors.Is(rerr, io.ErrUnexpectedEOF) {
		release()
		return nil, rerr
	}
	if n == len(bp) {
		release()
		b, err := readKeyBytes(path)
		if err != nil {
			return nil, err
		}
		return inputFPKeyFromJSON(b)
	}
	b := bp[:n]
	if k, ok := scanInputFPKey(b); ok {
		release()
		return k, nil
	}
	k, err := inputFPKeyFromJSON(b)
	release()
	return k, err
}

const fpReadBufLen = 8192

var fpReadBufs = sync.Pool{New: func() any { return new([fpReadBufLen]byte) }}

var (
	keyVersion    = []byte("version")
	keyInputFPKey = []byte("input_fp_key")
)

func scanInputFPKey(b []byte) (key []byte, ok bool) {
	if !json.Valid(b) {
		return nil, false
	}
	i := jsonSkipSpace(b, 0)
	if i >= len(b) || b[i] != '{' {
		return nil, false
	}
	i++
	var verSeen, fpSeen bool
	var fpVal []byte
	for {
		i = jsonSkipSpace(b, i)
		if i >= len(b) {
			return nil, false
		}
		if b[i] == '}' {
			break
		}
		if b[i] == ',' {
			i++
			continue
		}
		if b[i] != '"' {
			return nil, false
		}
		ks := i + 1
		j := ks
		for j < len(b) && b[j] != '"' {
			if b[j] == '\\' || b[j] >= 0x80 {
				return nil, false
			}
			j++
		}
		if j >= len(b) {
			return nil, false
		}
		name := b[ks:j]
		i = jsonSkipSpace(b, j+1)
		if i >= len(b) || b[i] != ':' {
			return nil, false
		}
		i = jsonSkipSpace(b, i+1)
		if i >= len(b) {
			return nil, false
		}
		vs := i
		i = jsonSkipValue(b, i)
		val := b[vs:i]
		switch {
		case string(name) == "version":
			if verSeen || len(val) != 1 || val[0] != '1' {
				return nil, false
			}
			verSeen = true
		case string(name) == "input_fp_key":
			if fpSeen || len(val) < 2 || val[0] != '"' || val[len(val)-1] != '"' {
				return nil, false
			}
			fpSeen = true
			fpVal = val[1 : len(val)-1]
		default:
			if bytes.EqualFold(name, keyVersion) || bytes.EqualFold(name, keyInputFPKey) {
				return nil, false
			}
		}
	}
	if !verSeen || !fpSeen {
		return nil, false
	}
	if len(fpVal) != base64.StdEncoding.EncodedLen(keyLen) {
		return nil, false
	}
	var dst [keyLen + 1]byte
	n, err := base64.StdEncoding.Decode(dst[:], fpVal)
	if err != nil || n != keyLen {
		clear(dst[:])
		return nil, false
	}
	key = make([]byte, keyLen)
	copy(key, dst[:keyLen])
	clear(dst[:])
	return key, true
}

func jsonSkipSpace(b []byte, i int) int {
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\n' || b[i] == '\r') {
		i++
	}
	return i
}

func jsonSkipString(b []byte, i int) int {
	i++
	for i < len(b) && b[i] != '"' {
		if b[i] == '\\' {
			i++
		}
		i++
	}
	return min(i+1, len(b))
}

func jsonSkipValue(b []byte, i int) int {
	switch b[i] {
	case '"':
		return jsonSkipString(b, i)
	case '{', '[':
		depth := 0
		for i < len(b) {
			switch b[i] {
			case '"':
				i = jsonSkipString(b, i)
				continue
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return i + 1
				}
			}
			i++
		}
		return len(b)
	}
	for i < len(b) {
		switch b[i] {
		case ',', '}', ']', ' ', '\t', '\n', '\r':
			return i
		}
		i++
	}
	return i
}

func inputFPKeyFromJSON(b []byte) ([]byte, error) {
	var f struct {
		Version    int    `json:"version"`
		InputFPKey string `json:"input_fp_key"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%w: not valid JSON", ErrKeyringInvalid)
	}
	if f.Version != keyringVersion {
		return nil, fmt.Errorf("%w: unsupported version", ErrKeyringInvalid)
	}
	fp, err := base64.StdEncoding.DecodeString(f.InputFPKey)
	if err != nil || len(fp) != keyLen {
		return nil, fmt.Errorf("%w: input_fp_key invalid", ErrKeyringInvalid)
	}
	return fp, nil
}

func readKeyBytes(path string) ([]byte, error) {
	fh, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	fi, err := fh.Stat()
	if err != nil {
		return nil, err
	}
	if fi.Size() > maxKeyringFile {
		return nil, fmt.Errorf("%w: file too large", ErrKeyringInvalid)
	}
	b, err := io.ReadAll(io.LimitReader(fh, maxKeyringFile+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > maxKeyringFile {
		return nil, fmt.Errorf("%w: file too large", ErrKeyringInvalid)
	}
	return b, nil
}

func readKeyFile(path string) (*keyFile, error) {
	b, err := readKeyBytes(path)
	if err != nil {
		return nil, err
	}
	var f keyFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%w: not valid JSON", ErrKeyringInvalid)
	}
	return &f, nil
}

func fileExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return false, err
}

func acquireLock(ctx context.Context, path string) (release func(), appeared bool, err error) {
	lock := path + ".lock"
	for {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		if ok, err := fileExists(path); err != nil {
			return nil, false, err
		} else if ok {
			return nil, true, nil
		}
		f, err := os.OpenFile(lock, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			fmt.Fprintf(f, "%d\n", os.Getpid())
			_ = f.Close()
			return func() { _ = os.Remove(lock) }, false, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, false, fmt.Errorf("auditcrypt: keyring lock: %w", err)
		}
		if fi, serr := os.Stat(lock); serr == nil && time.Since(fi.ModTime()) > lockStale {
			_ = os.Remove(lock)
			continue
		}
		t := time.NewTimer(lockPoll)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil, false, ctx.Err()
		case <-t.C:
		}
	}
}

var errKeyringExists = errors.New("auditcrypt: keyring file already exists")

func publishNew(path string, data []byte) error {
	dir := filepath.Dir(path)
	suffix, err := randBytes(6)
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, filepath.Base(path)+".tmp-"+hex.EncodeToString(suffix))
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Link(tmp, path); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return errKeyringExists
		}
		if _, serr := os.Lstat(path); serr == nil {
			return errKeyringExists
		}
		if rerr := os.Rename(tmp, path); rerr != nil {
			return rerr
		}
	}
	syncDir(dir)
	return nil
}

func syncDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}

func wrap(kek []byte, label, kid string, plain []byte) (string, error) {
	aead, err := newGCM(kek)
	if err != nil {
		return "", err
	}
	buf := make([]byte, nonceLen, nonceLen+len(plain)+tagLen)
	if _, err := rand.Read(buf); err != nil {
		return "", errors.New("auditcrypt: nonce generation failed")
	}
	buf = aead.Seal(buf, buf[:nonceLen], plain, wrapAAD(label, kid))
	return base64.StdEncoding.EncodeToString(buf), nil
}

func unwrap(kek []byte, label, kid, wrapped string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(wrapped)
	if err != nil || len(raw) < minRawLen {
		return nil, fmt.Errorf("%w: wrapped key malformed", ErrKeyringInvalid)
	}
	aead, err := newGCM(kek)
	if err != nil {
		return nil, err
	}
	plain, err := aead.Open(nil, raw[:nonceLen], raw[nonceLen:], wrapAAD(label, kid))
	if err != nil {
		return nil, fmt.Errorf("%w: wrapped key does not authenticate under the key-encryption key", ErrKeyringInvalid)
	}
	return plain, nil
}

func newGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, errors.New("auditcrypt: cipher init failed")
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, errors.New("auditcrypt: gcm init failed")
	}
	return aead, nil
}

func wrapAAD(label, kid string) []byte {
	b := make([]byte, 0, len(label)+1+len(kid))
	b = append(b, label...)
	b = append(b, 0)
	return append(b, kid...)
}

func sealKeyID(pub ed25519.PublicKey) (string, error) {
	if len(pub) != ed25519.PublicKeySize {
		return "", errors.New("auditcrypt: seal public key encode failed")
	}
	var der [44]byte
	copy(der[:], ed25519SPKIPrefix)
	copy(der[len(ed25519SPKIPrefix):], pub)
	sum := sha256.Sum256(der[:])
	return hex.EncodeToString(sum[:]), nil
}

var ed25519SPKIPrefix = []byte{0x30, 0x2a, 0x30, 0x05, 0x06, 0x03, 0x2b, 0x65, 0x70, 0x03, 0x21, 0x00}

func randBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return nil, errors.New("auditcrypt: random generation failed")
	}
	return b, nil
}

func randKID() (string, error) {
	b, err := randBytes(kidLen / 2)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func zero(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
