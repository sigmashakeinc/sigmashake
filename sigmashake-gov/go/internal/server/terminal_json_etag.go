package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
)

func jsonBodyETag(body []byte) string {
	sum := sha256.Sum256(body)
	return `"` + hex.EncodeToString(sum[:12]) + `"`
}

func writeJSONConditional(w http.ResponseWriter, req *http.Request, v, tagSource any) {
	body, err := jsonMarshal(v)
	if err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	tagBody := body
	if tagSource != nil {
		if tagBody, err = jsonMarshal(tagSource); err != nil {
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
	}
	writeConditionalBody(w, req, body, tagBody)
}

var jsonMarshal = json.Marshal

func writeJSONTagged(w http.ResponseWriter, req *http.Request, v any, tagOf func(body []byte) []byte) {
	body, err := jsonMarshal(v)
	if err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	tagBody := body
	if tagOf != nil {
		tagBody = tagOf(body)
	}
	writeConditionalBody(w, req, body, tagBody)
}

func writeConditionalBody(w http.ResponseWriter, req *http.Request, body, tagBody []byte) {
	etag := jsonBodyETag(tagBody)
	h := w.Header()
	h.Set("ETag", "W/"+etag)
	if h.Get("Cache-Control") == "" {
		h.Set("Cache-Control", "no-cache")
	}
	if attentionETagMatches(req.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

const etagTimeBucketMs = 60_000

var etagClockKeys = [][]byte{[]byte(`"generatedAt":`), []byte(`"lastCheckedAt":`)}

func etagSnapshotTagBody(body []byte) []byte {
	var out []byte
	last := 0
	for pos := 0; ; {
		at, klen := etagNextClockKey(body, pos)
		if at < 0 {
			break
		}
		start := at + klen
		end := etagDigitsEnd(body, start)
		pos = end
		if end == start || end-start > 18 {
			continue
		}
		ms, _ := strconv.ParseInt(string(body[start:end]), 10, 64)
		if out == nil {
			out = make([]byte, 0, len(body))
		}
		out = append(out, body[last:start]...)
		out = strconv.AppendInt(out, ms-ms%etagTimeBucketMs, 10)
		last = end
	}
	if out == nil {
		return body
	}
	return append(out, body[last:]...)
}

func etagNextClockKey(body []byte, pos int) (at, klen int) {
	at = -1
	for _, k := range etagClockKeys {
		if i := bytes.Index(body[pos:], k); i >= 0 && (at < 0 || pos+i < at) {
			at, klen = pos+i, len(k)
		}
	}
	return at, klen
}

func etagDigitsEnd(body []byte, start int) int {
	end := start
	for end < len(body) && body[end] >= '0' && body[end] <= '9' {
		end++
	}
	return end
}

func writeSnapshotConditional(w http.ResponseWriter, req *http.Request, body []byte) {
	writeConditionalBody(w, req, body, etagSnapshotTagBody(body))
}
