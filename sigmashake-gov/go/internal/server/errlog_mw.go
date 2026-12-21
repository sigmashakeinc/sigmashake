package server

import (
	"bufio"
	"log"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/errlog"
)

func errlogMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		start := time.Now()
		sw := &errlogStatusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, req)
		if sw.status >= http.StatusInternalServerError {
			errlog.Error("http", "http_5xx",
				"method", req.Method,
				"path", redactCapPath(req.URL.Path),
				"status", sw.status,
				"dur_ms", time.Since(start).Milliseconds(),
			)
		}
	})
}

func newHTTPErrorLogger() *log.Logger {
	return slog.NewLogLogger(errlog.Handler(), slog.LevelError)
}

type errlogStatusWriter struct {
	http.ResponseWriter
	status int
}

func (w *errlogStatusWriter) note(code int) {
	if w.status != 0 {
		return
	}
	if code >= 100 && code < 200 && code != http.StatusSwitchingProtocols {
		return
	}
	w.status = code
}

func (w *errlogStatusWriter) WriteHeader(code int) {
	w.note(code)
	w.ResponseWriter.WriteHeader(code)
}

func (w *errlogStatusWriter) Write(b []byte) (int, error) {
	w.note(http.StatusOK)
	return w.ResponseWriter.Write(b)
}

func (w *errlogStatusWriter) Flush() {
	w.note(http.StatusOK)
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *errlogStatusWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hj, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, http.ErrNotSupported
	}
	conn, brw, err := hj.Hijack()
	if err == nil {
		w.note(http.StatusSwitchingProtocols)
	}
	return conn, brw, err
}

func (w *errlogStatusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
