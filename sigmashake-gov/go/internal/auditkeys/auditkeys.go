package auditkeys

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/auditcrypt"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/secretstore"
)

const Service = "com.sigmashake.ssg.audit-kek"

var ErrSandboxNoCreate = auditcrypt.ErrCreateForbidden

var opTimeout = 5 * time.Second

func KeyfilePath() string { return config.Path("keys", "audit-keyring.json") }

type Manager struct {
	Path string
	open func(secretstore.Mode) (secretstore.Store, error)
}

func NewManager() *Manager {
	p := KeyfilePath()
	home := filepath.Dir(p)
	return &Manager{
		Path: p,
		open: func(mode secretstore.Mode) (secretstore.Store, error) {
			if noKeychain() && mode != secretstore.ModeFile {
				return nil, fmt.Errorf("%w: keychain disabled by environment", auditcrypt.ErrKEKUnavailable)
			}
			return secretstore.Open(mode, home)
		},
	}
}

func noKeychain() bool {
	return os.Getenv("SSG_NO_KEYCHAIN") != "" || os.Getenv("SIGMASHAKE_TEST_DIR") != ""
}

func (m *Manager) Resolver() auditcrypt.StoreResolver { return m.resolve }

func (m *Manager) resolve(provider string) (auditcrypt.KEKStore, error) {
	mode := secretstore.Mode(provider)
	if mode != secretstore.ModeFile && mode != secretstore.ModeKeychain {
		return nil, fmt.Errorf("%w: unknown key store provider %q", auditcrypt.ErrKEKUnavailable, provider)
	}
	st, err := m.open(mode)
	if err != nil {
		return nil, mapErr(err)
	}
	return &kekAdapter{name: provider, st: st}, nil
}

func (m *Manager) CreateStore() (auditcrypt.KEKStore, error) {
	if os.Getenv("APP_SANDBOX_CONTAINER_ID") != "" {
		return nil, ErrSandboxNoCreate
	}
	mode := secretstore.ModeAuto
	if noKeychain() {
		mode = secretstore.ModeFile
	}
	st, err := m.open(mode)
	if err != nil {
		return nil, mapErr(err)
	}
	if mode == secretstore.ModeAuto {
		name := st.Backend()
		if name != secretstore.BackendFile && name != secretstore.BackendKeychain {
			return nil, fmt.Errorf("%w: no usable key store", auditcrypt.ErrKEKUnavailable)
		}
		if st, err = m.open(secretstore.Mode(name)); err != nil {
			return nil, mapErr(err)
		}
		return &kekAdapter{name: name, st: st}, nil
	}
	return &kekAdapter{name: string(mode), st: st}, nil
}

func (m *Manager) LoadOnly(ctx context.Context) (*auditcrypt.Loaded, error) {
	ctx, cancel := context.WithTimeout(ctx, opTimeout)
	defer cancel()
	return auditcrypt.Load(ctx, m.Path, m.resolve)
}

func (m *Manager) LoadOrCreate(ctx context.Context) (*auditcrypt.Loaded, error) {
	if _, err := os.Stat(m.Path); err == nil {
		return m.LoadOnly(ctx)
	}
	create, err := m.CreateStore()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 3*opTimeout)
	defer cancel()
	return auditcrypt.LoadOrCreate(ctx, m.Path, create, m.resolve)
}

func (m *Manager) DeleteKEK(ctx context.Context) error {
	pub, err := auditcrypt.ReadPublic(m.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	store, err := m.resolve(pub.Provider)
	if err != nil {
		return err
	}
	return store.Delete(ctx, pub.Account)
}
