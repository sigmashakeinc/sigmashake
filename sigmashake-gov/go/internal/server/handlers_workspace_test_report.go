package server

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io/fs"
	"net/http"
	"path/filepath"
	"strings"
	"time"
)

func (r *Router) registerWorkspaceTestReport() {
	r.mux.HandleFunc("GET /api/json/workspace/test-report", r.handleJSONWorkspaceTestReport)
}

type wstrTestReportBundle struct {
	Slug        string          `json:"slug"`
	GeneratedAt int64           `json:"generatedAt"`
	Reports     json.RawMessage `json:"reports"`
	History     json.RawMessage `json:"history"`
}

func (r *Router) handleJSONWorkspaceTestReport(w http.ResponseWriter, req *http.Request) {
	var (
		handleErr error
	)
	defer func() {
		if handleErr != nil {
			msg := handleErr.Error()
			writeError(w, http.StatusBadRequest, msg)
		}
	}()

	root, err := miscResolveWorkspaceRoot(req.URL.Query().Get("root"))
	if err != nil {
		handleErr = err
		return
	}

	slug := strings.TrimSpace(req.URL.Query().Get("project"))
	if msg := wstrCheckProjectParam(slug); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}

	if !wstrProjectDirOK(root, slug) {
		writeError(w, http.StatusNotFound, "project not found")
		return
	}

	reportsMap := wstrCollectReports(root, slug)

	historyMap := wstrCollectHistory(root, slug)

	reportsJSON, err := json.Marshal(reportsMap)
	if err != nil {
		handleErr = err
		return
	}
	historyJSON, err := json.Marshal(historyMap)
	if err != nil {
		handleErr = err
		return
	}

	bundle := wstrTestReportBundle{
		Slug:        slug,
		GeneratedAt: time.Now().UnixMilli(),
		Reports:     json.RawMessage(reportsJSON),
		History:     json.RawMessage(historyJSON),
	}
	writeJSON(w, http.StatusOK, bundle)
}

func wstrCheckProjectParam(slug string) string {
	if slug == "" {
		return "project required"
	}
	if strings.Contains(slug, "/") || strings.Contains(slug, "\\") || strings.HasPrefix(slug, ".") {
		return "invalid project"
	}
	return ""
}

func wstrCollectReports(root, slug string) map[string]TlibTestRunReport {
	reportsMap := map[string]TlibTestRunReport{}
	for _, kf := range TlibAllKindReportFilenames() {
		if report := wstrReadReport(root, filepath.Join(slug, kf.Filename)); report != nil {
			reportsMap[kf.Kind] = *report
		}
	}
	return reportsMap
}

func wstrCollectHistory(root, slug string) map[string][]TlibTestHistoryEntry {
	historyMap := map[string][]TlibTestHistoryEntry{}
	for _, kf := range TlibAllKindHistoryFilenames() {
		entries := wstrReadHistory(root, slug, kf.Kind)
		if len(entries) > 0 {
			historyMap[kf.Kind] = entries
		}
	}
	return historyMap
}

const wstrReadCap = 8 << 20

func wstrProjectDirOK(root, slug string) bool {
	fi, err := safeStatUnderRoot(root, slug)
	return err == nil && fi.Mode()&fs.ModeSymlink == 0
}

func wstrReadHistory(root, slug string, kind TlibTestKindId) []TlibTestHistoryEntry {
	raw, err := safeReadUnderRoot(root, filepath.Join(slug, TlibHistoryFilenameForKind(kind)), wstrReadCap)
	if err != nil {
		return nil
	}
	var out []TlibTestHistoryEntry
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	for scanner.Scan() {
		trimmed := strings.TrimSpace(scanner.Text())
		if trimmed == "" {
			continue
		}
		var probe map[string]json.RawMessage
		if json.Unmarshal([]byte(trimmed), &probe) != nil || !tlibIsHistoryEntry(probe) {
			continue
		}
		var entry TlibTestHistoryEntry
		if json.Unmarshal([]byte(trimmed), &entry) == nil {
			out = append(out, entry)
		}
	}
	return out
}

func wstrReadReport(root, rel string) *TlibTestRunReport {
	raw, err := safeReadUnderRoot(root, rel, wstrReadCap)
	if err != nil {
		return nil
	}

	var probe map[string]json.RawMessage
	if json.Unmarshal(raw, &probe) != nil {
		return nil
	}
	if !wstrFieldStartsWith(probe, "summary", '{') || !wstrFieldStartsWith(probe, "cases", '[') {
		return nil
	}

	var report TlibTestRunReport
	if json.Unmarshal(raw, &report) != nil {
		return nil
	}

	if report.Cases == nil {
		report.Cases = []TlibTestCaseResult{}
	}
	if report.OutputTail == nil {
		report.OutputTail = []string{}
	}

	if report.GeneratedAt == 0 {
		if fi, err := safeStatUnderRoot(root, rel); err == nil {
			report.GeneratedAt = fi.ModTime().UnixMilli()
		}
	}

	return &report
}

func wstrFieldStartsWith(probe map[string]json.RawMessage, key string, first byte) bool {
	raw, has := probe[key]
	return has && len(raw) > 0 && raw[0] == first
}
