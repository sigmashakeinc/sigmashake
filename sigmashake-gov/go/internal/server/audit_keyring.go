package server

import (
	"context"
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

const auditKeyringTick = 60 * time.Second

type auditSealSigner struct{ s auditcrypt.SealSigner }

func (a auditSealSigner) Sign(msg []byte) []byte { return a.s.Sign(msg) }
func (a auditSealSigner) KeyID() string          { return a.s.KeyID }

type auditKeyringLoop struct {
	path    string
	cfgPath string
	load    func(context.Context) (*auditcrypt.Loaded, error)
	ticks   <-chan time.Time
	ticker  *time.Ticker
	backoff *auditkeys.Backoff
	ready   func() bool

	cancel   context.CancelFunc
	done     chan struct{}
	stopOnce sync.Once
	stopped  atomic.Bool

	stamp   auditkeys.Stamp
	loaded  bool
	failing bool
}

func auditKeyConfigPath() string {
	if os.Getenv("SSG_DESKTOP") != "" {
		return config.Path("config.toml")
	}
	return filepath.Join(config.ProjectRoot(), ".sigmashake", "config.toml")
}

func startServeAuditKeyring(restore func()) *auditKeyringLoop {
	t := time.NewTicker(auditKeyringTick)
	l := startAuditKeyring(auditkeys.KeyfilePath(), auditKeyConfigPath(),
		auditkeys.NewManager().LoadOnly, restore, t.C)
	l.ticker = t
	return l
}

func startAuditKeyring(path, cfgPath string, load func(context.Context) (*auditcrypt.Loaded, error),
	restore func(), ticks <-chan time.Time) *auditKeyringLoop {
	return startAuditKeyringReady(path, cfgPath, load, restore, ticks, nil)
}

func startAuditKeyringReady(path, cfgPath string, load func(context.Context) (*auditcrypt.Loaded, error),
	restore func(), ticks <-chan time.Time, ready func() bool) *auditKeyringLoop {
	ctx, cancel := context.WithCancel(context.Background())
	l := &auditKeyringLoop{
		path: path, cfgPath: cfgPath, load: load, ticks: ticks,
		backoff: auditkeys.NewBackoff(path), cancel: cancel, done: make(chan struct{}),
	}
	l.ready = ready
	if l.ready == nil {
		l.ready = l.backoff.Ready
	}
	if restore != nil {
		var first sync.Once
		db.OnAuditKeyringLoaded(func() {
			if !l.stopped.Load() {
				first.Do(restore)
			}
		})
	}
	go l.run(ctx)
	return l
}

func (l *auditKeyringLoop) Stop() {
	if l == nil {
		return
	}
	l.stopOnce.Do(func() {
		l.stopped.Store(true)
		l.cancel()
		if l.ticker != nil {
			l.ticker.Stop()
		}
	})
	<-l.done
}

func (l *auditKeyringLoop) run(ctx context.Context) {
	defer close(l.done)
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

func (l *auditKeyringLoop) step(ctx context.Context) {
	cur, changed := auditkeys.Changed(l.path, l.stamp)
	l.stamp = cur
	if !cur.Exists || (l.loaded && !changed && !l.failing) || !l.ready() {
		return
	}
	loaded, err := l.load(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		delay := l.backoff.Fail()
		if !l.failing {
			l.failing = true
			errlog.Error("audit", "audit_key_load_failed", "err", err.Error(), "retry_in", delay.String())
		}
		return
	}
	l.backoff.Success()
	if l.failing {
		l.failing = false
		errlog.Info("audit", "audit_key_loaded")
	}
	applyAuditKeys(loaded, l.cfgPath)
	l.loaded = true
}

func applyAuditKeys(loaded *auditcrypt.Loaded, cfgPath string) {
	if s := loaded.SealSigner(); s.Sign != nil {
		db.SetAuditSigner(auditSealSigner{s: s})
	}
	pub := loaded.Public()
	if pub != nil {
		db.SetInputFPKey(pub.InputFPKey)
	}
	db.SetAuditEncryptWrites(auditkeys.EncryptionWanted(cfgPath, pub))
	db.SetAuditKeyring(loaded.Keyring())
}
