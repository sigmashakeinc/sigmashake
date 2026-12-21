package server

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/tokenstore"
)

const terminalHomeTokenFullEvery = 30 * time.Minute

type terminalHomeTokenMark struct {
	Epoch  int64     `json:"epoch"`
	MaxID  int64     `json:"maxId"`
	FullAt time.Time `json:"fullAt"`
}

type terminalHomeTokenMemo struct {
	mu       sync.Mutex
	set      bool
	restored bool
	path     string
	loc      string
	mark     terminalHomeTokenMark
	byDay    map[string]int64
}

var terminalHomeTokens terminalHomeTokenMemo

type terminalHomeTokenStore interface {
	DBFilePath() string
	UsageRollupEpoch(ctx context.Context) (int64, error)
	EventsAfter(ctx context.Context, afterID int64) (tokenstore.EventsTail, error)
	MaxEventID(ctx context.Context) (int64, error)
	DailyTokens(ctx context.Context, fromMs int64, loc *time.Location) (map[string]int64, error)
}

func terminalHomeTokensReset() {
	terminalHomeTokens.mu.Lock()
	terminalHomeTokens.set = false
	terminalHomeTokens.restored = false
	terminalHomeTokens.byDay = nil
	terminalHomeTokens.mu.Unlock()
}

func terminalHomeLocSig(loc *time.Location, now time.Time) string {
	y := now.In(loc).Year()
	_, jan := time.Date(y, time.January, 1, 12, 0, 0, 0, loc).Zone()
	_, jul := time.Date(y, time.July, 1, 12, 0, 0, 0, loc).Zone()
	return fmt.Sprintf("%s|%d|%d", loc.String(), jan, jul)
}

func terminalHomeTokensRestore(path, locSig string, mark terminalHomeTokenMark, byDay map[string]int64) {
	m := &terminalHomeTokens
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.set {
		return
	}
	kept := make(map[string]int64, len(byDay))
	for day, n := range byDay {
		kept[day] = n
	}
	m.set, m.restored, m.path, m.loc, m.mark, m.byDay = true, true, path, locSig, mark, kept
}

func (m *terminalHomeTokenMemo) usable(path, locSig string, epoch int64, now time.Time) bool {
	if !m.set || m.path != path || m.loc != locSig || m.mark.Epoch != epoch {
		return false
	}
	age := now.Sub(m.mark.FullAt)
	return m.restored || (age >= 0 && age < terminalHomeTokenFullEvery)
}

func terminalHomeDayStart(t time.Time, loc *time.Location) time.Time {
	y, m, d := t.In(loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, loc)
}

func terminalHomeTokenRefreshFrom(now time.Time, loc *time.Location, tail tokenstore.EventsTail) time.Time {
	from := terminalHomeDayStart(now, loc).AddDate(0, 0, -1)
	if tail.Count > 0 {
		if late := terminalHomeDayStart(time.UnixMilli(tail.MinTs), loc); late.Before(from) {
			from = late
		}
	}
	return from
}

func terminalHomeTokenDays(ctx context.Context, store terminalHomeTokenStore, now time.Time, loc *time.Location) (map[string]int64, terminalHomeTokenMark, error) {
	m := &terminalHomeTokens
	m.mu.Lock()
	defer m.mu.Unlock()
	path, locSig := store.DBFilePath(), terminalHomeLocSig(loc, now)
	epoch, err := store.UsageRollupEpoch(ctx)
	if err != nil {
		return nil, terminalHomeTokenMark{}, err
	}
	usable := m.usable(path, locSig, epoch, now)
	var maxID, fromMs int64
	fromKey := ""
	if usable {
		tail, err := store.EventsAfter(ctx, m.mark.MaxID)
		if err != nil {
			return nil, terminalHomeTokenMark{}, err
		}
		from := terminalHomeTokenRefreshFrom(now, loc, tail)
		fromMs, fromKey, maxID = from.UnixMilli(), terminalHomeDayKey(from), tail.MaxID
	} else {
		maxID, err = store.MaxEventID(ctx)
		if err != nil {
			return nil, terminalHomeTokenMark{}, err
		}
	}
	fresh, err := store.DailyTokens(ctx, fromMs, loc)
	if err != nil {
		return nil, terminalHomeTokenMark{}, err
	}
	byDay, fullAt := fresh, now
	if usable {
		byDay = terminalHomeTokenMerge(m.byDay, fresh, fromKey)
		fullAt = m.mark.FullAt
		maxID = max(maxID, m.mark.MaxID)
	}
	mark := terminalHomeTokenMark{Epoch: epoch, MaxID: maxID, FullAt: fullAt}
	m.set, m.restored, m.path, m.loc, m.mark, m.byDay = true, false, path, locSig, mark, byDay
	out := make(map[string]int64, len(byDay))
	for day, n := range byDay {
		out[day] = n
	}
	return out, mark, nil
}

func terminalHomeTokenMerge(kept, fresh map[string]int64, fromKey string) map[string]int64 {
	out := make(map[string]int64, len(kept)+len(fresh))
	for day, n := range kept {
		if day < fromKey {
			out[day] = n
		}
	}
	for day, n := range fresh {
		out[day] = n
	}
	return out
}
