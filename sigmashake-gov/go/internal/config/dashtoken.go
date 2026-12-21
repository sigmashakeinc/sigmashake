package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/secretstore"
)

const dashTokenAccount = "dashboard.token"

const DashTokenMaxAgeMs = int64(30 * 24 * 60 * 60 * 1000)

type DashTokenRecord struct {
	Token     string `json:"token"`
	CreatedAt int64  `json:"created_at"`
	Instance  string `json:"instance,omitempty"`
}

var (
	ErrNoDashboardToken  = errors.New("config: no dashboard token")
	ErrDashTokenInsecure = secretstore.ErrInsecureFile
)

var (
	dashTokenMode = secretstore.ModeFile
	dashTokenOpen = secretstore.Open
	dashTokenLogf = func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, format+"\n", args...)
	}
)

var dashTokenDegraded atomic.Bool

func DashTokenDegraded() bool { return dashTokenDegraded.Load() }

func DashboardTokenPath() string { return Path(dashTokenAccount) }

type DashTokenStore struct{ path string }

func DashTokenAt(path string) DashTokenStore { return DashTokenStore{path: path} }

func defaultDashToken() DashTokenStore { return DashTokenAt(DashboardTokenPath()) }

func (s DashTokenStore) isDefault() bool {
	return filepath.Clean(s.path) == filepath.Clean(DashboardTokenPath())
}

func (s DashTokenStore) fileItem() (secretstore.Store, secretstore.Item, error) {
	st, err := secretstore.Open(secretstore.ModeFile, filepath.Dir(s.path))
	if err != nil {
		return nil, secretstore.Item{}, err
	}
	it := secretstore.ItemDashboardToken
	it.Account = filepath.Base(s.path)
	return st, it, nil
}

func (s DashTokenStore) item() (secretstore.Store, secretstore.Item, error) {
	if !s.isDefault() {
		return s.fileItem()
	}
	st, err := dashTokenOpen(dashTokenMode, filepath.Dir(s.path))
	if err != nil {
		return nil, secretstore.Item{}, err
	}
	return st, secretstore.ItemDashboardToken, nil
}

func (s DashTokenStore) ReadRaw() ([]byte, error) {
	st, it, err := s.item()
	if err != nil {
		return nil, err
	}
	return readRawFrom(st, it)
}

func (s DashTokenStore) ReadFileOnly() ([]byte, error) {
	st, it, err := s.fileItem()
	if err != nil {
		return nil, err
	}
	return readRawFrom(st, it)
}

func readRawFrom(st secretstore.Store, it secretstore.Item) ([]byte, error) {
	raw, err := st.Get(it)
	if errors.Is(err, secretstore.ErrNotFound) {
		return nil, ErrNoDashboardToken
	}
	if err != nil {
		return nil, err
	}
	return raw, nil
}

func parseDashToken(raw []byte) (rec DashTokenRecord, legacy bool, err error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return DashTokenRecord{}, false, ErrNoDashboardToken
	}
	if json.Unmarshal([]byte(trimmed), &rec) == nil && rec.Token != "" {
		return rec, false, nil
	}
	return DashTokenRecord{Token: trimmed}, true, nil
}

func ParseDashTokenRaw(raw []byte) (DashTokenRecord, error) {
	rec, _, err := parseDashToken(raw)
	return rec, err
}

func EncodeDashTokenRecord(rec DashTokenRecord) []byte {
	b, _ := json.Marshal(rec)
	return b
}

func (s DashTokenStore) Read() (DashTokenRecord, error) {
	raw, err := s.ReadRaw()
	if err != nil {
		return DashTokenRecord{}, err
	}
	return ParseDashTokenRaw(raw)
}

func (s DashTokenStore) ReadFileOnlyRecord() (DashTokenRecord, error) {
	raw, err := s.ReadFileOnly()
	if err != nil {
		return DashTokenRecord{}, err
	}
	return ParseDashTokenRaw(raw)
}

func (s DashTokenStore) WriteRaw(raw []byte) error {
	st, it, err := s.item()
	if err != nil {
		return err
	}
	return st.Put(it, raw)
}

func (s DashTokenStore) Write(rec DashTokenRecord) error {
	return s.WriteRaw(EncodeDashTokenRecord(rec))
}

func (s DashTokenStore) Remove() error {
	var errs []error
	st, it, err := s.item()
	if err != nil {
		errs = append(errs, err)
	} else if derr := st.Delete(it); derr != nil {
		errs = append(errs, derr)
	}
	if err != nil || st.Backend() != secretstore.BackendFile {
		if fst, fit, ferr := s.fileItem(); ferr != nil {
			errs = append(errs, ferr)
		} else if derr := fst.Delete(fit); derr != nil {
			errs = append(errs, derr)
		}
	}
	return errors.Join(errs...)
}

func (s DashTokenStore) LoadOrGenerate() (rec DashTokenRecord, degraded bool) {
	now := time.Now().UnixMilli()
	raw, err := s.ReadRaw()
	switch {
	case err == nil:
		if got, ok := s.usable(raw, now); ok {
			s.setDegraded(false)
			return got, false
		}
	case errors.Is(err, ErrNoDashboardToken):
	default:
		return s.ephemeral(now, err)
	}
	rec = DashTokenRecord{Token: newDashUUID(), CreatedAt: now, Instance: newDashUUID()}
	if werr := s.Write(rec); werr != nil {
		return s.ephemeral(now, werr)
	}
	s.setDegraded(false)
	return rec, false
}

func (s DashTokenStore) usable(raw []byte, now int64) (DashTokenRecord, bool) {
	rec, legacy, err := parseDashToken(raw)
	if err != nil {
		return DashTokenRecord{}, false
	}
	if legacy {
		rec = DashTokenRecord{Token: rec.Token, CreatedAt: now, Instance: newDashUUID()}
		_ = s.Write(rec)
		return rec, true
	}
	if now-rec.CreatedAt >= DashTokenMaxAgeMs {
		return DashTokenRecord{}, false
	}
	if rec.Instance == "" {
		rec.Instance = newDashUUID()
		_ = s.Write(rec)
	}
	return rec, true
}

func (s DashTokenStore) ephemeral(now int64, cause error) (DashTokenRecord, bool) {
	s.setDegraded(true)
	dashTokenLogf("ssg: the dashboard token store failed (%v); this serve runs on an ephemeral in-memory token", cause)
	return DashTokenRecord{Token: newDashUUID(), CreatedAt: now, Instance: newDashUUID()}, true
}

func (s DashTokenStore) setDegraded(v bool) {
	if s.isDefault() {
		dashTokenDegraded.Store(v)
	}
}

func NewDashTokenRecord(now time.Time, instance string) DashTokenRecord {
	if instance == "" {
		instance = newDashUUID()
	}
	return DashTokenRecord{Token: newDashUUID(), CreatedAt: now.UnixMilli(), Instance: instance}
}

func newDashUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(fmt.Sprintf("config: dashboard token uuid: crypto/rand failed: %v", err))
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%s-%s-%s-%s-%s",
		hex.EncodeToString(b[0:4]), hex.EncodeToString(b[4:6]), hex.EncodeToString(b[6:8]),
		hex.EncodeToString(b[8:10]), hex.EncodeToString(b[10:16]))
}

func ReadDashboardToken() (DashTokenRecord, error) { return defaultDashToken().Read() }

func ReadDashboardTokenRaw() ([]byte, error) { return defaultDashToken().ReadRaw() }

func ReadDashboardTokenFileOnly() (DashTokenRecord, error) {
	return defaultDashToken().ReadFileOnlyRecord()
}

func ReadDashboardTokenFileOnlyRaw() ([]byte, error) { return defaultDashToken().ReadFileOnly() }

func WriteDashboardToken(rec DashTokenRecord) error { return defaultDashToken().Write(rec) }

func WriteDashboardTokenRaw(raw []byte) error { return defaultDashToken().WriteRaw(raw) }

func RemoveDashboardToken() error { return defaultDashToken().Remove() }

func LoadOrGenerateDashboardToken() (DashTokenRecord, bool) {
	return defaultDashToken().LoadOrGenerate()
}
