package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/auditcrypt"
	"github.com/sigmashakeinc/ssg-go/internal/auditkeys"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/errlog"
)

const auditProtectTick = 60 * time.Second

var (
	auditScrubPoll       = 10 * time.Second
	auditProtectStopWait = 2 * time.Second
)

type auditBackoff interface {
	Ready() bool
	Fail() time.Duration
	Success()
}

type protectSealSigner struct{ s auditcrypt.SealSigner }

func (a protectSealSigner) Sign(msg []byte) []byte { return a.s.Sign(msg) }
func (a protectSealSigner) KeyID() string          { return a.s.KeyID }

type auditProtectLoop struct {
	db       *db.DB
	path     string
	load     func(context.Context) (*auditcrypt.Loaded, error)
	backoff  auditBackoff
	ticks    <-chan time.Time
	ticker   *time.Ticker
	stop     func() bool
	migrated <-chan struct{}

	cancel     context.CancelFunc
	done       chan struct{}
	stopOnce   sync.Once
	scrubPolls atomic.Int32

	stamp       auditkeys.Stamp
	loaded      bool
	failing     bool
	passFailing bool
	sealer      *auditSealer
}

func auditProtectConfigPath() string {
	if os.Getenv("SSG_DESKTOP") != "" {
		return config.Path("config.toml")
	}
	return filepath.Join(config.ProjectRoot(), ".sigmashake", "config.toml")
}

func (d *Daemon) startAuditProtect() {
	if d.database == nil || !auditkeys.ProtectionEnabled(auditProtectConfigPath()) {
		return
	}
	path := auditkeys.KeyfilePath()
	t := time.NewTicker(auditProtectTick)
	l := newAuditProtectSealed(d.database, path, auditkeys.NewManager().LoadOrCreate,
		auditkeys.NewBackoff(path), t.C, d.stopOnce.Load, d.deferredDone)
	l.ticker = t
	d.auditProtect.Store(l)
	if d.stopOnce.Load() {
		d.stopAuditProtect()
	}
}

func (d *Daemon) stopAuditProtect() {
	if l := d.auditProtect.Load(); l != nil {
		l.Stop(auditProtectStopWait)
	}
}

func newAuditProtect(database *db.DB, path string, load func(context.Context) (*auditcrypt.Loaded, error),
	backoff auditBackoff, ticks <-chan time.Time, daemonStop func() bool) *auditProtectLoop {
	return newAuditProtectSealed(database, path, load, backoff, ticks, daemonStop, nil)
}

func newAuditProtectSealed(database *db.DB, path string, load func(context.Context) (*auditcrypt.Loaded, error),
	backoff auditBackoff, ticks <-chan time.Time, daemonStop func() bool, migrated <-chan struct{}) *auditProtectLoop {
	ctx, cancel := context.WithCancel(context.Background())
	l := &auditProtectLoop{
		db: database, path: path, load: load, backoff: backoff, ticks: ticks,
		cancel: cancel, done: make(chan struct{}), migrated: migrated,
	}
	l.stop = func() bool { return ctx.Err() != nil || (daemonStop != nil && daemonStop()) }
	go l.run(ctx)
	return l
}

func (l *auditProtectLoop) Stop(wait time.Duration) {
	if l == nil {
		return
	}
	l.stopOnce.Do(func() {
		l.cancel()
		if l.ticker != nil {
			l.ticker.Stop()
		}
	})
	select {
	case <-l.done:
	case <-time.After(wait):
	}
}

func (l *auditProtectLoop) run(ctx context.Context) {
	defer close(l.done)
	defer func() {
		if l.sealer != nil {
			<-l.sealer.done
		}
	}()
	if !l.waitScrub(ctx) {
		return
	}
	l.step(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-l.ticks:
			l.step(ctx)
		}
	}
}

func (l *auditProtectLoop) waitScrub(ctx context.Context) bool {
	for {
		l.scrubPolls.Add(1)
		if done, err := l.db.AuditScrubDone(ctx); err == nil && done {
			return true
		}
		t := time.NewTimer(auditScrubPoll)
		select {
		case <-ctx.Done():
			t.Stop()
			return false
		case <-t.C:
		}
	}
}

func (l *auditProtectLoop) step(ctx context.Context) {
	_, changed := auditkeys.Changed(l.path, l.stamp)
	if (!l.loaded || changed || l.failing) && l.backoff.Ready() {
		l.tryLoad(ctx)
	}
	if l.loaded {
		l.pass(ctx)
	}
}

func (l *auditProtectLoop) tryLoad(ctx context.Context) {
	_, statErr := os.Stat(l.path)
	existed := statErr == nil
	loaded, err := l.load(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		delay := l.backoff.Fail()
		if !l.failing {
			l.failing = true
			errlog.Error("audit", "audit_key_unavailable",
				"provider", l.provider(), "reason", loadReason(err), "retry_in", delay.String())
		}
		return
	}
	l.backoff.Success()
	if l.failing {
		l.failing = false
		errlog.Info("audit", "audit_key_loaded")
	}
	if !existed && l.hasCiphertext(ctx) {
		errlog.Error("audit", "audit_keyring_missing_with_ciphertext")
	}
	applyProtectKeys(loaded)
	l.stamp, _ = auditkeys.Changed(l.path, auditkeys.Stamp{})
	l.loaded = true
	if l.sealer == nil && l.migrated != nil {
		l.sealer = startAuditSealer(ctx, l.db, l.migrated)
	}
}

func (l *auditProtectLoop) provider() string {
	if pub, err := auditcrypt.ReadPublic(l.path); err == nil && pub.Provider != "" {
		return pub.Provider
	}
	return "none"
}

func loadReason(err error) string {
	switch {
	case errors.Is(err, auditcrypt.ErrKEKUnavailable):
		return "unavailable"
	case errors.Is(err, auditcrypt.ErrKEKNotFound):
		return "kek_not_found"
	case errors.Is(err, auditcrypt.ErrKEKUnreachable):
		return "unreachable"
	case errors.Is(err, auditcrypt.ErrCreateForbidden):
		return "sandbox"
	case errors.Is(err, auditcrypt.ErrKeyringInvalid):
		return "invalid"
	}
	return "error"
}

func (l *auditProtectLoop) hasCiphertext(ctx context.Context) bool {
	var one int
	err := l.db.ReadSQLCtx(ctx).QueryRowContext(ctx,
		`SELECT 1 FROM audit_log WHERE substr(input, 1, ?) = ? LIMIT 1`,
		len(auditcrypt.Prefix), auditcrypt.Prefix).Scan(&one)
	return err == nil
}

func (l *auditProtectLoop) pass(ctx context.Context) {
	_, err := l.db.EncryptSensitivePass(ctx, l.stop)
	switch {
	case err == nil:
		l.passFailing = false
	case ctx.Err() != nil:
	case !l.passFailing:
		l.passFailing = true
		errlog.Error("audit", "audit_encrypt_pass_failed", "err", err.Error())
	}
}

func applyProtectKeys(loaded *auditcrypt.Loaded) {
	if s := loaded.SealSigner(); s.Sign != nil {
		db.SetAuditSigner(protectSealSigner{s: s})
	}
	pub := loaded.Public()
	if pub != nil {
		db.SetInputFPKey(pub.InputFPKey)
	}
	db.SetAuditEncryptWrites(pub == nil || pub.Encryption != auditcrypt.EncryptionOff)
	db.SetAuditKeyring(loaded.Keyring())
}
