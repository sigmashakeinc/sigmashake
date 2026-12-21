package server

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

const jsonGzipMinBytes = 8 * 1024

var jsonGzipPool = sync.Pool{
	New: func() any {
		zw, _ := gzip.NewWriterLevel(nil, gzip.BestSpeed)
		return zw
	},
}

func jsonGzipPeerIsLocal(req *http.Request) bool {
	if req.Header.Get("X-Forwarded-For") != "" {
		return false
	}
	return isLoopbackRemote(req.RemoteAddr)
}

func (rc *responseCapture) compressJSON(req *http.Request) {
	if rc.hijacked {
		return
	}
	if rc.code == http.StatusNotModified {
		rc.varyOnNotModified()
		return
	}
	if rc.code != http.StatusOK || len(rc.body) < jsonGzipMinBytes {
		return
	}
	if !rc.isGzipableJSON() {
		return
	}
	rc.header.Add("Vary", "Accept-Encoding")
	if !phostAcceptsGzip(req.Header.Get("Accept-Encoding")) || jsonGzipPeerIsLocal(req) {
		return
	}
	var buf bytes.Buffer
	zw := jsonGzipPool.Get().(*gzip.Writer)
	zw.Reset(&buf)
	_, werr := zw.Write(rc.body)
	cerr := zw.Close()
	jsonGzipPool.Put(zw)
	if werr != nil || cerr != nil {
		return
	}
	rc.body = buf.Bytes()
	rc.header.Set("Content-Encoding", "gzip")
	rc.header.Set("Content-Length", strconv.Itoa(len(rc.body)))
}

func (rc *responseCapture) isGzipableJSON() bool {
	ct, _, _ := strings.Cut(rc.header.Get("Content-Type"), ";")
	return strings.EqualFold(strings.TrimSpace(ct), "application/json") &&
		rc.header.Get("Content-Encoding") == "" && !hasStrongETag(rc.header.Get("ETag"))
}

func (rc *responseCapture) varyOnNotModified() {
	etag := rc.header.Get("ETag")
	if etag == "" || hasStrongETag(etag) {
		return
	}
	for _, v := range rc.header.Values("Vary") {
		for _, tok := range strings.Split(v, ",") {
			if tok = strings.TrimSpace(tok); tok == "*" || strings.EqualFold(tok, "Accept-Encoding") {
				return
			}
		}
	}
	rc.header.Add("Vary", "Accept-Encoding")
}

func hasStrongETag(etag string) bool {
	return etag != "" && !strings.HasPrefix(etag, "W/")
}
