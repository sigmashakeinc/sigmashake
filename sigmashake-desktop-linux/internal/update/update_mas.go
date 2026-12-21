//go:build mas

package update

import (
	"context"
	"errors"
	"time"
)

type Updater struct{}

func SetAudit(func(event, severity string, fields map[string]string)) {}

func NewUpdater(ctx context.Context, handles interface{ GetDashboardPort() int }, ssgPath, version string, onReady func(version string)) *Updater {
	return &Updater{}
}

func (u *Updater) SetDaemonTokenFunc(fn func() string) {}

func (u *Updater) SetNoticeHandler(fn func(Notice) bool) {}

func (u *Updater) Start() {}

func (u *Updater) ApplyUpdate() error { return nil }

func ApplyStagedUpdateIfReady(currentVersion string) (bool, error) { return false, nil }

type RollbackResult struct {
	Restored        bool
	PreviousVersion string
	RetainedBinary  string
	RecordedAt      time.Time
}

var ErrNoRollbackPoint = errors.New("desktop rollback is not supported in the Mac App Store build; the App Store owns updates and rollbacks")

func RollbackCheck() (RollbackResult, error) { return RollbackResult{}, ErrNoRollbackPoint }

func RollbackRun() (RollbackResult, error) { return RollbackResult{}, ErrNoRollbackPoint }
