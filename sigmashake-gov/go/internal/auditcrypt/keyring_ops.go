package auditcrypt

import (
	"context"
	"crypto/ed25519"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

var (
	ErrPruneActive     = errors.New("auditcrypt: refusing to prune the active data key")
	ErrPruneReferenced = errors.New("auditcrypt: data key is still referenced by stored rows")
	ErrKIDNotFound     = errors.New("auditcrypt: data key not in keyring")
	ErrOldKEKRemains   = errors.New("auditcrypt: rewrap done, old key-encryption key not deleted")
)

const lockWait = 10 * time.Second

var replaceFile = os.Rename

func RotateDEK(ctx context.Context, path string, resolve StoreResolver) (string, error) {
	var kid string
	err := mutateKeyFile(ctx, path, func(f *keyFile) error {
		kek, _, err := kekFor(ctx, f, resolve)
		if err != nil {
			return err
		}
		defer zero(kek)
		dek, err := randBytes(keyLen)
		if err != nil {
			return err
		}
		defer zero(dek)
		for kid == "" || hasDEK(f, kid) {
			if kid, err = randKID(); err != nil {
				return err
			}
		}
		wrapped, err := wrap(kek, dekWrapLabel, kid, dek)
		if err != nil {
			return err
		}
		f.DEK.Keys = append(f.DEK.Keys, dekEntry{KID: kid, Wrapped: wrapped, Created: nowUTC()})
		f.DEK.Active = kid
		return nil
	})
	if err != nil {
		return "", err
	}
	return kid, nil
}

func RotateSeal(ctx context.Context, path string, resolve StoreResolver) (string, error) {
	var kid string
	err := mutateKeyFile(ctx, path, func(f *keyFile) error {
		kek, _, err := kekFor(ctx, f, resolve)
		if err != nil {
			return err
		}
		defer zero(kek)
		seed, err := randBytes(ed25519.SeedSize)
		if err != nil {
			return err
		}
		defer zero(seed)
		priv := ed25519.NewKeyFromSeed(seed)
		defer zero(priv)
		pub := priv.Public().(ed25519.PublicKey)
		if kid, err = sealKeyID(pub); err != nil {
			return err
		}
		wrapped, err := wrap(kek, sealWrapLabel, kid, seed)
		if err != nil {
			return err
		}
		now := nowUTC()
		for i := range f.Seal.Keys {
			if f.Seal.Keys[i].KID == f.Seal.Active {
				f.Seal.Keys[i].Retired = now
				f.Seal.Keys[i].WrappedSeed = ""
			}
		}
		f.Seal.Keys = append(f.Seal.Keys, sealEntry{
			KID:         kid,
			WrappedSeed: wrapped,
			Pub:         base64.StdEncoding.EncodeToString(pub),
			Created:     now,
		})
		f.Seal.Active = kid
		return nil
	})
	if err != nil {
		return "", err
	}
	return kid, nil
}

func RewrapKEK(ctx context.Context, path string, resolve StoreResolver, newStore KEKStore) error {
	if newStore == nil || newStore.Name() == "" {
		return errors.New("auditcrypt: no store to rewrap the keyring into")
	}
	var oldStore KEKStore
	var oldAccount, newAccount string
	err := mutateKeyFile(ctx, path, func(f *keyFile) error {
		oldKEK, store, err := kekFor(ctx, f, resolve)
		if err != nil {
			return err
		}
		defer zero(oldKEK)
		oldStore, oldAccount = store, f.KEK.Account

		newKEK, err := randBytes(keyLen)
		if err != nil {
			return err
		}
		defer zero(newKEK)
		acct, err := randBytes(8)
		if err != nil {
			return err
		}
		newAccount = "audit-kek-" + hex.EncodeToString(acct)
		if err := putVerified(ctx, newStore, newAccount, newKEK); err != nil {
			return err
		}
		if err := verifyViaResolver(ctx, resolve, newStore.Name(), newAccount, newKEK); err != nil {
			return err
		}
		for i := range f.DEK.Keys {
			e := &f.DEK.Keys[i]
			if e.Wrapped, err = rewrap(oldKEK, newKEK, dekWrapLabel, e.KID, e.Wrapped); err != nil {
				return err
			}
		}
		for i := range f.Seal.Keys {
			e := &f.Seal.Keys[i]
			if e.WrappedSeed == "" {
				continue
			}
			if e.WrappedSeed, err = rewrap(oldKEK, newKEK, sealWrapLabel, e.KID, e.WrappedSeed); err != nil {
				return err
			}
		}
		f.KEK = kekRef{Provider: newStore.Name(), Account: newAccount}
		_, err = openWithKEK(f, newKEK)
		return err
	})
	if err != nil {
		if newAccount != "" {
			_ = newStore.Delete(ctx, newAccount)
		}
		return err
	}
	if err := oldStore.Delete(ctx, oldAccount); err != nil {
		return fmt.Errorf("%w: %v", ErrOldKEKRemains, err)
	}
	return nil
}

func PruneDEK(ctx context.Context, path, kid string, referenced func(kid string) (int64, error)) error {
	return mutateKeyFile(ctx, path, func(f *keyFile) error {
		if kid == f.DEK.Active {
			return ErrPruneActive
		}
		idx := -1
		for i, e := range f.DEK.Keys {
			if e.KID == kid {
				idx = i
			}
		}
		if idx < 0 {
			return ErrKIDNotFound
		}
		if referenced == nil {
			return errors.New("auditcrypt: no reference check given, refusing to prune")
		}
		n, err := referenced(kid)
		if err != nil {
			return fmt.Errorf("auditcrypt: reference check failed, refusing to prune: %w", err)
		}
		if n != 0 {
			return fmt.Errorf("%w: %d rows use kid %s", ErrPruneReferenced, n, kid)
		}
		f.DEK.Keys = append(f.DEK.Keys[:idx:idx], f.DEK.Keys[idx+1:]...)
		return nil
	})
}

func SetEncryption(path string, on bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), lockWait)
	defer cancel()
	return mutateKeyFile(ctx, path, func(f *keyFile) error {
		f.Encryption = EncryptionOff
		if on {
			f.Encryption = EncryptionOn
		}
		return nil
	})
}

func mutateKeyFile(ctx context.Context, path string, fn func(f *keyFile) error) error {
	release, err := lockKeyring(ctx, path)
	if err != nil {
		return err
	}
	defer release()
	f, err := readKeyFile(path)
	if err != nil {
		return err
	}
	if _, err := f.public(); err != nil {
		return err
	}
	if err := fn(f); err != nil {
		return err
	}
	if _, err := f.public(); err != nil {
		return err
	}
	return writeKeyFile(path, f)
}

func lockKeyring(ctx context.Context, path string) (func(), error) {
	lock := path + ".lock"
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(lock, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			fmt.Fprintf(f, "%d\n", os.Getpid())
			_ = f.Close()
			return func() { _ = os.Remove(lock) }, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, fmt.Errorf("auditcrypt: keyring lock: %w", err)
		}
		if fi, serr := os.Stat(lock); serr == nil && time.Since(fi.ModTime()) > lockStale {
			_ = os.Remove(lock)
			continue
		}
		t := time.NewTimer(lockPoll)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil, ctx.Err()
		case <-t.C:
		}
	}
}

func writeKeyFile(path string, f *keyFile) error {
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return errors.New("auditcrypt: keyring encode failed")
	}
	data = append(data, '\n')
	suffix, err := randBytes(6)
	if err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(path), filepath.Base(path)+".tmp-"+hex.EncodeToString(suffix))
	t, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("auditcrypt: write keyring: %w", err)
	}
	defer os.Remove(tmp)
	if _, err := t.Write(data); err != nil {
		_ = t.Close()
		return fmt.Errorf("auditcrypt: write keyring: %w", err)
	}
	if err := t.Sync(); err != nil {
		_ = t.Close()
		return fmt.Errorf("auditcrypt: write keyring: %w", err)
	}
	if err := t.Close(); err != nil {
		return fmt.Errorf("auditcrypt: write keyring: %w", err)
	}
	if err := replaceFile(tmp, path); err != nil {
		return fmt.Errorf("auditcrypt: write keyring: %w", err)
	}
	syncDir(filepath.Dir(path))
	return nil
}

func kekFor(ctx context.Context, f *keyFile, resolve StoreResolver) ([]byte, KEKStore, error) {
	if resolve == nil {
		return nil, nil, errors.New("auditcrypt: no store resolver")
	}
	store, err := resolve(f.KEK.Provider)
	if err != nil {
		return nil, nil, fmt.Errorf("auditcrypt: resolve store %q: %w", f.KEK.Provider, err)
	}
	if store == nil {
		return nil, nil, fmt.Errorf("%w: no store for provider %q", ErrKEKUnavailable, f.KEK.Provider)
	}
	kek, err := store.Get(ctx, f.KEK.Account)
	if err != nil {
		return nil, nil, fmt.Errorf("auditcrypt: read key-encryption key: %w", err)
	}
	if _, err := openWithKEK(f, kek); err != nil {
		zero(kek)
		return nil, nil, err
	}
	return kek, store, nil
}

func putVerified(ctx context.Context, store KEKStore, account string, kek []byte) error {
	if err := store.Put(ctx, account, kek); err != nil {
		return fmt.Errorf("%w: put failed: %v", ErrKEKUnreachable, err)
	}
	back, err := store.Get(ctx, account)
	if err != nil {
		return fmt.Errorf("%w: read-back failed: %v", ErrKEKUnreachable, err)
	}
	same := subtle.ConstantTimeCompare(kek, back) == 1
	zero(back)
	if !same {
		return fmt.Errorf("%w: read-back differs", ErrKEKUnreachable)
	}
	return nil
}

func verifyViaResolver(ctx context.Context, resolve StoreResolver, provider, account string, kek []byte) error {
	store, err := resolve(provider)
	if err != nil {
		return fmt.Errorf("%w: resolve new provider %q: %v", ErrKEKUnreachable, provider, err)
	}
	if store == nil {
		return fmt.Errorf("%w: no store resolves for new provider %q", ErrKEKUnreachable, provider)
	}
	back, err := store.Get(ctx, account)
	if err != nil {
		return fmt.Errorf("%w: read through resolver failed: %v", ErrKEKUnreachable, err)
	}
	same := subtle.ConstantTimeCompare(kek, back) == 1
	zero(back)
	if !same {
		return fmt.Errorf("%w: resolver does not reach the new key-encryption key", ErrKEKUnreachable)
	}
	return nil
}

func rewrap(oldKEK, newKEK []byte, label, kid, wrapped string) (string, error) {
	plain, err := unwrap(oldKEK, label, kid, wrapped)
	if err != nil {
		return "", err
	}
	defer zero(plain)
	return wrap(newKEK, label, kid, plain)
}

func hasDEK(f *keyFile, kid string) bool {
	for _, e := range f.DEK.Keys {
		if e.KID == kid {
			return true
		}
	}
	return false
}

func nowUTC() string { return time.Now().UTC().Format(time.RFC3339) }
