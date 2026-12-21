package errlog

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/secretmask"
)

const (
	DefaultMaxBytes int64 = 10 << 20
	MaxAttrBytes          = 2048

	truncMark = "...[cut]"
)

var (
	current  atomic.Pointer[slog.Handler]
	activeMu sync.Mutex
	active   *rotWriter
)

func Init(path string, maxBytes int64) error {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return config.ErrWithoutPath(err)
	}
	w := &rotWriter{path: path, max: maxBytes}
	if err := w.open(); err != nil {
		return config.ErrWithoutPath(err)
	}
	h := slog.Handler(slog.NewJSONHandler(w, &slog.HandlerOptions{
		Level:       slog.LevelInfo,
		ReplaceAttr: replaceAttr,
	}))
	activeMu.Lock()
	old := active
	active = w
	current.Store(&h)
	activeMu.Unlock()
	if old != nil {
		old.close()
	}
	w.warnHarden()
	return nil
}

func Close() {
	activeMu.Lock()
	old := active
	active = nil
	current.Store(nil)
	activeMu.Unlock()
	if old != nil {
		old.close()
	}
}

func Error(component, msg string, attrs ...any) { write(slog.LevelError, component, msg, attrs) }

func Warn(component, msg string, attrs ...any) { write(slog.LevelWarn, component, msg, attrs) }

func Info(component, msg string, attrs ...any) { write(slog.LevelInfo, component, msg, attrs) }

func write(level slog.Level, component, msg string, attrs []any) {
	hp := current.Load()
	if hp == nil || !(*hp).Enabled(context.Background(), level) {
		return
	}
	r := slog.NewRecord(time.Now(), level, msg, 0)
	r.AddAttrs(slog.String("component", component))
	r.Add(attrs...)
	_ = (*hp).Handle(context.Background(), r)
}

func Handler() slog.Handler { return dynHandler{} }

type dynHandler struct {
	ops []func(slog.Handler) slog.Handler
}

func (d dynHandler) resolve() slog.Handler {
	hp := current.Load()
	if hp == nil {
		return nil
	}
	h := *hp
	for _, op := range d.ops {
		h = op(h)
	}
	return h
}

func (d dynHandler) Enabled(ctx context.Context, l slog.Level) bool {
	hp := current.Load()
	return hp != nil && (*hp).Enabled(ctx, l)
}

func (d dynHandler) Handle(ctx context.Context, r slog.Record) error {
	if h := d.resolve(); h != nil {
		return h.Handle(ctx, r)
	}
	return nil
}

func (d dynHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	ops := append(append([]func(slog.Handler) slog.Handler(nil), d.ops...),
		func(h slog.Handler) slog.Handler { return h.WithAttrs(attrs) })
	return dynHandler{ops: ops}
}

func (d dynHandler) WithGroup(name string) slog.Handler {
	ops := append(append([]func(slog.Handler) slog.Handler(nil), d.ops...),
		func(h slog.Handler) slog.Handler { return h.WithGroup(name) })
	return dynHandler{ops: ops}
}

func replaceAttr(groups []string, a slog.Attr) slog.Attr {
	v := a.Value.Resolve()
	if len(groups) == 0 {
		if _, ok := v.Any().(slog.Level); ok && a.Key == slog.LevelKey && v.Kind() == slog.KindAny {
			return a
		}
		if a.Key == slog.TimeKey && v.Kind() == slog.KindTime {
			return a
		}
	}
	switch v.Kind() {
	case slog.KindString:
		a.Value = slog.StringValue(clean(v.String()))
	case slog.KindAny:
		a.Value = slog.StringValue(clean(fmt.Sprintf("%+v", v.Any())))
	case slog.KindGroup:
		a.Value = v
	default:
		a.Value = v
	}
	return a
}

func clean(s string) string {
	s = secretmask.Mask(s)
	if len(s) <= MaxAttrBytes {
		return s
	}
	keep := MaxAttrBytes - len(truncMark)
	for keep > 0 && !utf8.RuneStart(s[keep]) {
		keep--
	}
	return s[:keep] + truncMark
}

type rotWriter struct {
	mu        sync.Mutex
	path      string
	max       int64
	f         *os.File
	size      int64
	hardenErr error
}

func (w *rotWriter) open() error {
	f, err := os.OpenFile(w.path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_ = f.Chmod(0o600)
	if err := config.HardenFileACL(w.path); err != nil {
		w.hardenErr = err
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}
	w.f, w.size = f, fi.Size()
	return nil
}

func (w *rotWriter) warnHarden() {
	w.mu.Lock()
	err := w.hardenErr
	w.hardenErr = nil
	w.mu.Unlock()
	if err != nil {
		Warn("errlog", config.HardenWarning(w.path, err))
	}
}

func (w *rotWriter) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f != nil {
		_ = w.f.Close()
		w.f = nil
	}
}

func (w *rotWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		if err := w.open(); err != nil {
			return 0, err
		}
	}
	if w.size > 0 && w.size+int64(len(p)) > w.max {
		if err := w.rotate(); err != nil {
			return 0, err
		}
	}
	n, err := w.f.Write(p)
	w.size += int64(n)
	return n, err
}

func (w *rotWriter) rotate() error {
	_ = w.f.Close()
	w.f = nil
	old := w.path + ".1"
	_ = os.Remove(old)
	if err := os.Rename(w.path, old); err != nil {
		return err
	}
	_ = os.Chmod(old, 0o600)
	return w.open()
}
