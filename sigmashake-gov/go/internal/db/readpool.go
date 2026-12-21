package db

import (
	"context"
	"database/sql"
	"strings"
	"sync"
	"time"
)

const readPoolMaxConns = 4

const readPoolProbeTimeout = 5 * time.Second

var readPoolWaitCap = readPoolProbeTimeout + time.Second

const readPoolRetryAfter = 30 * time.Second

type readPool struct {
	mu       sync.Mutex
	db       *sql.DB
	lastTry  time.Time
	openDone chan struct{}
	now      func() time.Time
	openPool func(path string) (*sql.DB, bool)
	settled  bool
	closed   bool
	opening  bool
}

func (p *readPool) clock() time.Time {
	if p.now != nil {
		return p.now()
	}
	return time.Now()
}

func (d *DB) ReadSQL() *sql.DB {
	return d.readSQL(context.Background(), true)
}

func (d *DB) ReadSQLCtx(ctx context.Context) *sql.DB {
	return d.readSQL(ctx, false)
}

func (d *DB) readSQL(ctx context.Context, capWait bool) *sql.DB {
	p := &d.rp
	rd, open, wait := p.claim()
	if wait != nil {
		if capWait {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, readPoolWaitCap)
			defer cancel()
		}
		select {
		case <-wait:
			if rd = p.current(); rd != nil {
				return rd
			}
		case <-ctx.Done():
		}
		return d.sql
	}
	if open == nil {
		if rd != nil {
			return rd
		}
		return d.sql
	}
	rd, transient := open(d.path)
	if p.settle(rd, transient) {
		return rd
	}
	return d.sql
}

func (p *readPool) current() *sql.DB {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	return p.db
}

func (p *readPool) claim() (*sql.DB, func(string) (*sql.DB, bool), <-chan struct{}) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil, nil, nil
	}
	if p.db != nil {
		return p.db, nil, nil
	}
	if p.opening {
		return nil, nil, p.openDone
	}
	if p.settled {
		return nil, nil, nil
	}
	now := p.clock()
	if !p.lastTry.IsZero() && now.Sub(p.lastTry) < readPoolRetryAfter {
		return nil, nil, nil
	}
	p.lastTry = now
	p.opening = true
	p.openDone = make(chan struct{})
	if p.openPool != nil {
		return nil, p.openPool, nil
	}
	return nil, openReadPool, nil
}

func (p *readPool) settle(rd *sql.DB, transient bool) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.opening = false
	if p.openDone != nil {
		close(p.openDone)
		p.openDone = nil
	}
	if p.closed {
		if rd != nil {
			_ = rd.Close()
		}
		return false
	}
	p.db = rd
	p.settled = rd != nil || !transient
	return rd != nil
}

func (p *readPool) close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	if p.db == nil {
		return nil
	}
	err := p.db.Close()
	p.db = nil
	return err
}

func readPoolFile(path string) string {
	file := dsnFilePath(path)
	if file == "" || strings.HasPrefix(file, ":memory:") ||
		strings.Contains(path, "mode=memory") {
		return ""
	}
	return file
}

func openReadPool(path string) (*sql.DB, bool) {
	file := readPoolFile(path)
	if file == "" {
		return nil, false
	}
	rd, err := sql.Open(cryptDriverName, roDSN(file))
	if err != nil {
		return nil, true
	}
	rd.SetMaxOpenConns(readPoolMaxConns)
	rd.SetMaxIdleConns(readPoolMaxConns)

	ctx, cancel := context.WithTimeout(context.Background(), readPoolProbeTimeout)
	defer cancel()
	var mode string
	if err := rd.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err != nil {
		_ = rd.Close()
		return nil, true
	}
	if !strings.EqualFold(mode, "wal") {
		_ = rd.Close()
		return nil, false
	}
	return rd, false
}
