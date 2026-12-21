package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/allowrule"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

func (r *Router) registerMisc() {
	r.mux.HandleFunc("GET /api/support/diagnostics", r.handleSupportDiagnostics)
	r.mux.HandleFunc("POST /api/support/feedback", r.handleSupportFeedback)
	r.mux.HandleFunc("GET /api/json/workflows", r.handleJSONWorkflows)
	r.mux.HandleFunc("GET /api/json/workflows/{id}", r.handleJSONWorkflowRun)
	r.mux.HandleFunc("GET /api/json/config/export", r.handleJSONConfigExport)
	r.mux.HandleFunc("POST /api/json/config/import", r.handleJSONConfigImport)
	r.mux.HandleFunc("GET /api/json/inspector-targets", r.handleJSONInspectorTargets)
	r.mux.HandleFunc("POST /api/json/pick-dir", r.handleJSONPickDir)
	r.mux.HandleFunc("GET /api/json/monorepo/graph", r.handleJSONMonorepoGraph)
	r.mux.HandleFunc("POST /api/json/uninstall-everything", r.handleJSONUninstallEverything)
}

func miscDirName(p string) string { return filepath.Dir(p) }

func miscReadFile(path string) (string, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	return string(data), true
}

func miscPlatform() string {
	if runtime.GOOS == "windows" {
		return "win32"
	}
	return runtime.GOOS
}

func miscArch() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x64"
	case "386":
		return "ia32"
	default:
		return runtime.GOARCH
	}
}

type miscAuditEventSlim struct {
	ID        string  `json:"id"`
	Tool      string  `json:"tool"`
	Decision  string  `json:"decision"`
	RuleID    *string `json:"rule_id"`
	Timestamp int64   `json:"timestamp"`
	Client    *string `json:"client"`
}

type miscFindingSlim struct {
	ID        string  `json:"id"`
	Tool      string  `json:"tool"`
	Input     *string `json:"input"`
	Decision  string  `json:"decision"`
	RuleID    *string `json:"rule_id"`
	Timestamp int64   `json:"timestamp"`
}

type miscRuleSlim struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	Enabled    bool    `json:"enabled"`
	SourceFile *string `json:"source_file"`
}

type miscDiagnosticsBundle struct {
	SchemaVersion     int                  `json:"schema_version"`
	CollectedAt       int64                `json:"collected_at"`
	AppVersion        string               `json:"app_version"`
	Platform          string               `json:"platform"`
	Arch              string               `json:"arch"`
	ElectrobunChannel string               `json:"electrobun_channel"`
	ActiveRoute       string               `json:"active_route"`
	LastAuditEvents   []miscAuditEventSlim `json:"last_audit_events"`
	LastFindings      []miscFindingSlim    `json:"last_findings"`
	RuleSummary       []miscRuleSlim       `json:"rule_summary"`
	ErrorContext      map[string]string    `json:"error_context"`
}

func (r *Router) handleSupportDiagnostics(w http.ResponseWriter, req *http.Request) {
	activeRoute := req.URL.Query().Get("route")
	if activeRoute == "" {
		activeRoute = "/"
	}
	channel := req.Header.Get("X-SigmaShake-Channel")
	if channel == "" {
		channel = "web"
	}
	bundle := r.miscCollectDiagnostics(req.Context(), activeRoute, channel, false)
	writeJSON(w, http.StatusOK, bundle)
}

func (r *Router) miscCollectDiagnostics(ctx context.Context, activeRoute, channel string, redactFindings bool) miscDiagnosticsBundle {
	bundle := miscDiagnosticsBundle{
		SchemaVersion:     1,
		CollectedAt:       time.Now().UnixMilli(),
		AppVersion:        r.version,
		Platform:          miscPlatform(),
		Arch:              miscArch(),
		ElectrobunChannel: channel,
		ActiveRoute:       activeRoute,
		LastAuditEvents:   []miscAuditEventSlim{},
		LastFindings:      []miscFindingSlim{},
		RuleSummary:       []miscRuleSlim{},
		ErrorContext:      nil,
	}
	if r.db == nil {
		return bundle
	}
	sdb := r.db.SQLDB()
	if sdb == nil {
		return bundle
	}

	bundle.LastAuditEvents = miscLastAuditEvents(ctx, sdb)

	bundle.LastFindings = miscLastFindings(ctx, sdb)

	bundle.RuleSummary = r.miscRuleSummary(ctx)

	_ = redactFindings
	return bundle
}

func miscLastAuditEvents(ctx context.Context, sdb *sql.DB) []miscAuditEventSlim {
	out := []miscAuditEventSlim{}
	rows, err := sdb.QueryContext(ctx,
		`SELECT id, tool, decision, rule_id, timestamp, client
		 FROM audit_log ORDER BY rowid DESC LIMIT 50`)
	if err != nil {
		return out
	}
	for rows.Next() {
		var (
			id, tool, decision string
			ruleID, client     *string
			ts                 int64
		)
		if err := rows.Scan(&id, &tool, &decision, &ruleID, &ts, &client); err == nil {
			out = append(out, miscAuditEventSlim{
				ID: id, Tool: tool, Decision: decision, RuleID: ruleID, Timestamp: ts, Client: client,
			})
		}
	}
	_ = rows.Close()
	return out
}

func miscLastFindings(ctx context.Context, sdb *sql.DB) []miscFindingSlim {
	out := []miscFindingSlim{}
	rows, err := sdb.QueryContext(ctx,
		`SELECT id, tool, input, decision, rule_id, timestamp
		 FROM audit_log
		 WHERE decision IN ('block','deny','blocked','denied')
		 ORDER BY rowid DESC LIMIT 20`)
	if err != nil {
		return out
	}
	for rows.Next() {
		var (
			id, tool, decision string
			input, ruleID      *string
			ts                 int64
		)
		if err := rows.Scan(&id, &tool, &input, &decision, &ruleID, &ts); err == nil {
			out = append(out, miscFindingSlim{
				ID: id, Tool: tool, Input: miscRedactedInput(input), Decision: decision, RuleID: ruleID, Timestamp: ts,
			})
		}
	}
	_ = rows.Close()
	return out
}

func miscRedactedInput(input *string) *string {
	if input == nil {
		return nil
	}
	s := *input
	if len(s) > 500 {
		s = s[:500]
	}
	s = miscRedactString(s)
	return &s
}

func (r *Router) miscRuleSummary(ctx context.Context) []miscRuleSlim {
	out := []miscRuleSlim{}
	rules, err := r.db.ListRules(ctx)
	if err != nil {
		return out
	}
	limit := len(rules)
	if limit > 100 {
		limit = 100
	}
	for i := 0; i < limit; i++ {
		ru := rules[i]
		var src *string
		if ru.SourceFile != nil {
			p := miscRedactPath(*ru.SourceFile)
			src = &p
		}
		out = append(out, miscRuleSlim{
			ID:         ru.ID,
			Name:       ru.ID,
			Enabled:    ru.Enabled != 0,
			SourceFile: src,
		})
	}
	return out
}

const miscMaxFieldLen = 500

var (
	miscReJWT   = lazyRe(`eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]*`)
	miscReToken = lazyRe(`\b(ssg_[A-Za-z0-9]{8,}|ssk_[A-Za-z0-9_]{8,}|github_pat_[A-Za-z0-9_]{20,}|gho_[A-Za-z0-9]{8,}|ghp_[A-Za-z0-9]{8,}|glpat-[A-Za-z0-9_-]{8,}|xox[baprs]-[A-Za-z0-9-]{10,}|AKIA[0-9A-Z]{16})`)
	miscReUUID  = lazyRe(`\b[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}\b`)
	miscReEmail = lazyRe(`\b[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}\b`)
	miscReIPv4  = lazyRe(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	miscReIPv6  = lazyRe(`\b(?:[0-9a-fA-F]{1,4}:){2,7}[0-9a-fA-F]{1,4}\b`)
)

var miscHomeReCompiles atomic.Int64

const miscHomeReMax = 16

type miscHomeKey struct{ home, goos string }

var (
	miscHomeReMu    sync.Mutex
	miscHomeReCache = map[miscHomeKey]*regexp.Regexp{}
)

func miscHomeRegexp(home, goos string) *regexp.Regexp {
	key := miscHomeKey{home, goos}
	miscHomeReMu.Lock()
	defer miscHomeReMu.Unlock()
	if re, ok := miscHomeReCache[key]; ok {
		return re
	}
	win := goos == "windows"
	var pat strings.Builder
	if win || goos == "darwin" {
		pat.WriteString("(?i)")
	}
	for _, c := range home {
		if win && (c == '/' || c == '\\') {
			pat.WriteString(`[/\\]`)
			continue
		}
		pat.WriteString(regexp.QuoteMeta(string(c)))
	}
	miscHomeReCompiles.Add(1)
	re, err := regexp.Compile(pat.String())
	if err != nil {
		re = nil
	}
	if len(miscHomeReCache) >= miscHomeReMax {
		miscHomeReCache = map[miscHomeKey]*regexp.Regexp{}
	}
	miscHomeReCache[key] = re
	return re
}

func miscRedactHome(s, home, goos string) string {
	seps := "/"
	if goos == "windows" {
		seps = `/\`
	}
	home = strings.TrimRight(home, seps)
	if home == "" || home == "~" {
		return s
	}
	re := miscHomeRegexp(home, goos)
	if re == nil {
		return s
	}
	var out strings.Builder
	last, pos := 0, 0
	for pos <= len(s) {
		m := re.FindStringIndex(s[pos:])
		if m == nil {
			break
		}
		start, end := pos+m[0], pos+m[1]
		if miscNameContinues(s[end:]) {
			_, size := utf8.DecodeRuneInString(s[start:])
			pos = start + size
			continue
		}
		out.WriteString(s[last:start])
		out.WriteString("~")
		last, pos = end, end
		if m[0] == m[1] {
			pos++
		}
	}
	out.WriteString(s[last:])
	return out.String()
}

func miscNameContinues(rest string) bool {
	name := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_' || r == '-' }
	r0, size := utf8.DecodeRuneInString(rest)
	if size == 0 {
		return false
	}
	if name(r0) {
		return true
	}
	if r0 != '.' {
		return false
	}
	r1, size1 := utf8.DecodeRuneInString(rest[size:])
	return size1 > 0 && name(r1)
}

func miscRedactString(value string) string {
	return miscRedactStringOS(value, runtime.GOOS)
}

func miscRedactStringOS(value, goos string) string {
	homes := make([]string, 0, 2)
	for _, env := range []string{"HOME", "USERPROFILE"} {
		home := os.Getenv(env)
		if strings.TrimRight(home, `/\`) == "/root" {
			continue
		}
		homes = append(homes, home)
	}
	sort.SliceStable(homes, func(i, j int) bool {
		return len(strings.TrimRight(homes[i], `/\`)) > len(strings.TrimRight(homes[j], `/\`))
	})
	s := value
	for _, home := range homes {
		s = miscRedactHome(s, home, goos)
	}
	return miscRedactSecrets(s)
}

func miscRedactSecrets(value string) string {
	s := value
	s = miscReJWT().ReplaceAllString(s, "[REDACTED_JWT]")
	s = miscReToken().ReplaceAllString(s, "[REDACTED_TOKEN]")
	s = miscReUUID().ReplaceAllString(s, "[REDACTED_UUID]")
	s = miscReEmail().ReplaceAllString(s, "[REDACTED_EMAIL]")
	s = miscReIPv4().ReplaceAllStringFunc(s, func(m string) string {
		if m == "127.0.0.1" || m == "0.0.0.0" {
			return m
		}
		return "[REDACTED_IP]"
	})
	s = miscReIPv6().ReplaceAllStringFunc(s, func(m string) string {
		if m == "0:0:0:0:0:0:0:1" {
			return m
		}
		return "[REDACTED_IP]"
	})
	if r := []rune(s); len(r) > miscMaxFieldLen {
		return string(r[:miscMaxFieldLen]) + "…"
	}
	return s
}

var miscReUserPath = lazyRe(`(?i)(?:(?:/Users/|/home/|[a-z]:[/\\]Users[/\\])[^/\\\r\n]+|^(?:[a-z]:)?/root)([/\\]|$)`)

func miscHomePrefixRe(home string) *regexp.Regexp {
	home = strings.TrimRight(home, `/\`)
	if home == "" || home == "~" {
		return nil
	}
	parts := strings.FieldsFunc(home, func(c rune) bool { return c == '/' || c == '\\' })
	for i, p := range parts {
		parts[i] = regexp.QuoteMeta(p)
	}
	lead := ""
	if home[0] == '/' || home[0] == '\\' {
		lead = `[/\\]`
	}
	re, err := regexp.Compile(`(?i)^` + lead + strings.Join(parts, `[/\\]`) + `([/\\]|$)`)
	if err != nil {
		return nil
	}
	return re
}

func miscRedactPath(value string) string {
	s := value
	for _, env := range []string{"HOME", "USERPROFILE"} {
		if re := miscHomePrefixRe(os.Getenv(env)); re != nil {
			s = re.ReplaceAllString(s, "~${1}")
		}
	}
	return miscRedactSecrets(miscReUserPath().ReplaceAllString(s, "~${1}"))
}

const (
	supportMaxImages   = 5
	supportHTTPTimeout = 20 * time.Second
)

var supportMaxImageSize int64 = 8 * 1024 * 1024

var supportAllowedImagePrefixes = []string{
	"image/png", "image/jpeg", "image/webp", "image/gif", "image/heic",
}

var (
	supportValidCategories = map[string]bool{
		"incident": true, "issue": true, "question": true, "feature_request": true,
	}
	supportValidSeverities = map[string]bool{
		"p1": true, "p2": true, "p3": true, "p4": true,
	}
	supportEmailRE = lazyRe(`^[^\s@]+@[^\s@]+\.[^\s@]{2,}$`)
)

type supportImage struct {
	name  string
	mime  string
	bytes []byte
}

type supportFeedbackRecord struct {
	TicketID     string   `json:"ticket_id"`
	CreatedAt    int64    `json:"created_at"`
	Forwarded    bool     `json:"forwarded"`
	Category     string   `json:"category"`
	Severity     string   `json:"severity"`
	Subject      string   `json:"subject"`
	Description  string   `json:"description"`
	ContactEmail string   `json:"contact_email"`
	Route        string   `json:"route"`
	ImageNames   []string `json:"image_names"`
	ContextJSON  string   `json:"context_json"`
}

func supportFeedbackLogPath() string { return config.Path("support-feedback.jsonl") }

func supportAPIBaseURL() string {
	return strings.TrimRight(strings.TrimSpace(os.Getenv("SSG_SUPPORT_API_URL")), "/")
}

func supportResolveAuthToken() string {
	if envKey := os.Getenv("SSG_API_KEY"); envKey != "" {
		return envKey
	}
	data, err := os.ReadFile(config.Path("hosts.toml"))
	if err != nil {
		return ""
	}
	return supportParseHostsCreds(string(data)).pick()
}

type supportHostCreds struct {
	ssoToken, oauthToken, apiKey, ssoExpiresAt string
}

func supportParseHostsCreds(data string) supportHostCreds {
	var c supportHostCreds
	inSection := false
	for _, rawLine := range strings.Split(data, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			end := strings.IndexByte(line, ']')
			if end < 0 {
				continue
			}
			inSection = strings.TrimSpace(line[1:end]) == "hub"
			continue
		}
		if !inSection {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq < 0 {
			continue
		}
		c.set(strings.TrimSpace(line[:eq]), supportParseTOMLValue(strings.TrimSpace(line[eq+1:])))
	}
	return c
}

func (c *supportHostCreds) set(key, val string) {
	switch key {
	case "sso_token":
		c.ssoToken = val
	case "oauth_token":
		c.oauthToken = val
	case "api_key":
		c.apiKey = val
	case "sso_expires_at":
		c.ssoExpiresAt = val
	}
}

func (c supportHostCreds) pick() string {
	if c.ssoToken != "" && !supportSSOExpired(c.ssoExpiresAt) {
		return c.ssoToken
	}
	if c.oauthToken != "" {
		return c.oauthToken
	}
	return c.apiKey
}

func supportSSOExpired(ssoExpiresAt string) bool {
	if ssoExpiresAt == "" {
		return false
	}
	exp, perr := strconv.ParseInt(ssoExpiresAt, 10, 64)
	return perr == nil && time.Now().UnixMilli() > exp
}

func supportParseTOMLValue(raw string) string {
	if len(raw) >= 2 && (raw[0] == '"' || raw[0] == '\'') {
		quote := raw[0]
		if end := strings.IndexByte(raw[1:], quote); end >= 0 {
			return raw[1 : 1+end]
		}
	}
	if hash := strings.IndexByte(raw, '#'); hash >= 0 {
		raw = raw[:hash]
	}
	return strings.TrimSpace(raw)
}

func supportIsAllowedImageMime(mime string) bool {
	for _, p := range supportAllowedImagePrefixes {
		if strings.HasPrefix(mime, p) {
			return true
		}
	}
	return false
}

func supportLocalTicketID() string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return "local-" + strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return "local-" + hex.EncodeToString(b)
}

func supportWriteFeedbackRecord(rec supportFeedbackRecord) {
	p := supportFeedbackLogPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return
	}
	line, err := json.Marshal(rec)
	if err != nil {
		return
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(line, '\n'))
}

func (r *Router) supportForwardFeedback(ctx context.Context, fields map[string]string, images []supportImage, token string) (status int, ticketID, message, errMsg string) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range fields {
		_ = mw.WriteField(k, v)
	}
	for _, img := range images {
		part, perr := mw.CreateFormFile("images", img.name)
		if perr == nil {
			_, _ = part.Write(img.bytes)
		}
	}
	_ = mw.Close()

	url := supportAPIBaseURL() + "/user/tickets/multipart"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, &body)
	if err != nil {
		return 0, "", "", err.Error()
	}
	httpReq.Header.Set("Content-Type", mw.FormDataContentType())
	httpReq.Header.Set("Authorization", "Bearer "+token)
	httpReq.Header.Set("User-Agent", "ssg/"+r.version)

	client := &http.Client{Timeout: supportHTTPTimeout}
	resp, err := client.Do(httpReq)
	if err != nil {
		return 0, "", "", err.Error()
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var parsed map[string]any
	_ = json.Unmarshal(raw, &parsed)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := parsed["error"].(string)
		if msg == "" {
			msg = "support worker returned " + strconv.Itoa(resp.StatusCode)
		}
		return resp.StatusCode, "", "", msg
	}
	tid, _ := parsed["ticket_id"].(string)
	msg, _ := parsed["message"].(string)
	return resp.StatusCode, tid, msg, ""
}

func (r *Router) handleSupportFeedback(w http.ResponseWriter, req *http.Request) {
	contentType := req.Header.Get("Content-Type")
	if !strings.Contains(contentType, "multipart/form-data") {
		writeError(w, http.StatusUnsupportedMediaType, "Expected multipart/form-data")
		return
	}

	if err := req.ParseMultipartForm(48 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "Could not parse multipart body")
		return
	}

	form := supportReadFeedbackForm(req)
	if msg := supportValidateFeedbackForm(form); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}

	images, imgStatus, imgMsg := supportCollectImages(req)
	if imgMsg != "" {
		writeError(w, imgStatus, imgMsg)
		return
	}

	channel := req.Header.Get("X-SigmaShake-Channel")
	if channel == "" {
		channel = "web"
	}
	contextJSON := "{}"
	bundle := r.miscCollectDiagnostics(req.Context(), form.activeRoute, channel, true)
	if b, err := json.Marshal(bundle); err == nil {
		contextJSON = string(b)
	}

	imageNames := make([]string, 0, len(images))
	for _, img := range images {
		imageNames = append(imageNames, img.name)
	}
	rec := supportFeedbackRecord{
		CreatedAt:    time.Now().UnixMilli(),
		Category:     form.category,
		Severity:     form.severity,
		Subject:      form.subject,
		Description:  form.description,
		ContactEmail: form.contactEmail,
		Route:        form.activeRoute,
		ImageNames:   imageNames,
		ContextJSON:  contextJSON,
	}
	r.supportDeliverFeedback(w, req, rec, images)
}

type supportFeedbackForm struct {
	category, severity, subject, description, contactEmail, activeRoute string
}

func supportReadFeedbackForm(req *http.Request) supportFeedbackForm {
	f := supportFeedbackForm{
		category:     strings.TrimSpace(req.FormValue("category")),
		severity:     strings.TrimSpace(req.FormValue("severity")),
		subject:      strings.TrimSpace(req.FormValue("subject")),
		description:  strings.TrimSpace(req.FormValue("description")),
		contactEmail: strings.TrimSpace(req.FormValue("contact_email")),
		activeRoute:  strings.TrimSpace(req.FormValue("route")),
	}
	if f.category == "" {
		f.category = "question"
	}
	if f.severity == "" {
		f.severity = "p3"
	}
	if f.activeRoute == "" {
		f.activeRoute = "/"
	}
	return f
}

func supportValidateFeedbackForm(f supportFeedbackForm) string {
	if f.subject == "" || len([]rune(f.subject)) > 200 {
		return "subject must be 1–200 characters"
	}
	if dl := len([]rune(f.description)); dl < 10 || dl > 10_000 {
		return "description must be 10–10000 characters"
	}
	if !supportValidCategories[f.category] {
		return "Invalid category"
	}
	if !supportValidSeverities[f.severity] {
		return "Invalid severity"
	}
	if len(f.contactEmail) > 254 || !supportEmailRE().MatchString(f.contactEmail) {
		return "Valid contact_email required"
	}
	return ""
}

func supportCollectImages(req *http.Request) ([]supportImage, int, string) {
	var images []supportImage
	if req.MultipartForm == nil {
		return images, 0, ""
	}
	for _, fh := range req.MultipartForm.File["images"] {
		if fh.Size == 0 {
			continue
		}
		img, status, msg := supportReadImage(fh, len(images))
		if msg != "" {
			return nil, status, msg
		}
		images = append(images, img)
	}
	return images, 0, ""
}

func supportReadImage(fh *multipart.FileHeader, have int) (supportImage, int, string) {
	if have >= supportMaxImages {
		return supportImage{}, http.StatusBadRequest, "Maximum 5 images allowed"
	}
	if fh.Size > supportMaxImageSize {
		return supportImage{}, http.StatusBadRequest, `Image "` + fh.Filename + `" exceeds 8 MiB`
	}
	mime := fh.Header.Get("Content-Type")
	if mime == "" {
		mime = "application/octet-stream"
	}
	if !supportIsAllowedImageMime(mime) {
		return supportImage{}, http.StatusUnsupportedMediaType, `File "` + fh.Filename + `" is not an allowed image type`
	}
	file, oerr := fh.Open()
	if oerr != nil {
		return supportImage{}, http.StatusBadRequest, `Could not read image "` + fh.Filename + `"`
	}
	data, rerr := io.ReadAll(io.LimitReader(file, supportMaxImageSize+1))
	_ = file.Close()
	if rerr != nil {
		return supportImage{}, http.StatusBadRequest, `Could not read image "` + fh.Filename + `"`
	}
	return supportImage{name: fh.Filename, mime: mime, bytes: data}, 0, ""
}

func supportStoreLocal(rec supportFeedbackRecord) string {
	rec.TicketID = supportLocalTicketID()
	rec.Forwarded = false
	supportWriteFeedbackRecord(rec)
	return rec.TicketID
}

func (r *Router) supportDeliverFeedback(w http.ResponseWriter, req *http.Request, rec supportFeedbackRecord, images []supportImage) {
	token := supportResolveAuthToken()
	if token == "" || supportAPIBaseURL() == "" {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":        true,
			"ticket_id": supportStoreLocal(rec),
			"message":   "Feedback recorded locally. Nothing was sent.",
		})
		return
	}

	fields := map[string]string{
		"subject":       rec.Subject,
		"category":      rec.Category,
		"severity":      rec.Severity,
		"body_md":       rec.Description,
		"contact_email": rec.ContactEmail,
		"context_json":  rec.ContextJSON,
	}
	status, ticketID, message, errMsg := r.supportForwardFeedback(req.Context(), fields, images, token)

	switch {
	case status >= 200 && status < 300:
		rec.TicketID = ticketID
		rec.Forwarded = true
		supportWriteFeedbackRecord(rec)
		writeJSON(w, http.StatusCreated, map[string]any{
			"ok":        true,
			"ticket_id": ticketID,
			"message":   message,
		})
	case status >= 400 && status < 500, status == 503:
		supportStoreLocal(rec)
		writeJSON(w, status, map[string]any{"ok": false, "error": errMsg})
	default:
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":        true,
			"ticket_id": supportStoreLocal(rec),
			"message":   "Feedback recorded locally; support is unreachable right now. It is not sent automatically later, so please send it again.",
		})
	}
}

type miscWorkflowSummary struct {
	Name        string `json:"name"`
	GateCount   int    `json:"gateCount"`
	Description string `json:"description"`
	Valid       bool   `json:"valid"`
}

type miscWorkflowRunSummary struct {
	ID           string  `json:"id"`
	WorkflowName string  `json:"workflowName"`
	StartedAt    int64   `json:"startedAt"`
	FinishedAt   *int64  `json:"finishedAt"`
	Status       string  `json:"status"`
	Trigger      *string `json:"trigger"`
	GateCount    int     `json:"gateCount"`
}

type miscWorkflowGateRecord struct {
	ID         string `json:"id"`
	RunID      string `json:"runId"`
	GateID     string `json:"gateId"`
	StartedAt  int64  `json:"startedAt"`
	FinishedAt int64  `json:"finishedAt"`
	ExitCode   *int64 `json:"exitCode"`
	Decision   string `json:"decision"`
	Command    string `json:"command"`
	StdoutTail string `json:"stdoutTail"`
	StderrTail string `json:"stderrTail"`
}

type miscWorkflowRunRecord struct {
	ID           string                   `json:"id"`
	WorkflowName string                   `json:"workflowName"`
	StartedAt    int64                    `json:"startedAt"`
	FinishedAt   *int64                   `json:"finishedAt"`
	Status       string                   `json:"status"`
	Trigger      *string                  `json:"trigger"`
	Gates        []miscWorkflowGateRecord `json:"gates"`
}

func (r *Router) handleJSONWorkflows(w http.ResponseWriter, req *http.Request) {
	dir := miscFindWorkflowsDir()
	summaries := miscLoadWorkflowSummaries(dir)
	runs := r.miscListWorkflowRuns(req.Context(), 50)

	var dirField any
	if dir == "" {
		dirField = nil
	} else {
		dirField = dir
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"dir":       dirField,
		"workflows": summaries,
		"runs":      runs,
	})
}

func (r *Router) handleJSONWorkflowRun(w http.ResponseWriter, req *http.Request) {
	id := strings.TrimSpace(req.PathValue("id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, "missing id")
		return
	}
	if r.db == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	rec, err := r.miscGetWorkflowRun(req.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if rec == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func miscFindWorkflowsDir() string {
	cwd, err := os.Getwd()
	if err != nil {
		return ""
	}
	resolved, _ := filepath.Abs(cwd)

	if root := miscGitRoot(resolved); root != "" {
		if found := miscWalkUpForWorkflows(root); found != "" {
			return found
		}
	}

	return miscWalkUpForWorkflows(resolved)
}

func miscWalkUpForWorkflows(start string) string {
	cur := start
	for {
		candidate := filepath.Join(cur, ".sigmashake", "workflows")
		if fi, statErr := os.Stat(candidate); statErr == nil && fi.IsDir() {
			return candidate
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return ""
		}
		cur = parent
	}
}

func miscGitRoot(dir string) string {
	cur := dir
	for {
		if _, err := os.Stat(filepath.Join(cur, ".git")); err == nil {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return ""
		}
		cur = parent
	}
}

func miscLoadWorkflowSummaries(dir string) []miscWorkflowSummary {
	out := []miscWorkflowSummary{}
	if dir == "" {
		return out
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	var files []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if strings.HasSuffix(e.Name(), ".workflow") {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)
	for _, f := range files {
		name := strings.TrimSuffix(f, ".workflow")
		body, ok := miscReadFile(filepath.Join(dir, f))
		if !ok {
			out = append(out, miscWorkflowSummary{Name: name, GateCount: 0, Description: "", Valid: false})
			continue
		}
		gates, desc := miscParseWorkflowLite(body)
		out = append(out, miscWorkflowSummary{
			Name:        name,
			GateCount:   gates,
			Description: desc,
			Valid:       strings.TrimSpace(body) != "",
		})
	}
	return out
}

func miscParseWorkflowLite(body string) (gateCount int, description string) {
	for _, raw := range strings.Split(body, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if line == "[[gate]]" || line == "[[gates]]" {
			gateCount++
			continue
		}
		if description == "" && strings.HasPrefix(line, "description") {
			if v, ok := miscDescriptionValue(line); ok {
				description = v
			}
		}
	}
	return gateCount, description
}

func miscDescriptionValue(line string) (string, bool) {
	eq := strings.IndexByte(line, '=')
	if eq < 0 {
		return "", false
	}
	v := strings.TrimSpace(line[eq+1:])
	if len(v) >= 2 {
		v = miscStripDescriptionQuotes(v)
	}
	return v, true
}

func miscStripDescriptionQuotes(v string) string {
	q := v[0]
	if q == '"' || q == '\'' {
		if end := strings.LastIndexByte(v, q); end > 0 {
			return v[1:end]
		}
		return v
	}
	if hash := strings.IndexByte(v, '#'); hash >= 0 {
		return strings.TrimSpace(v[:hash])
	}
	return v
}

func (r *Router) miscListWorkflowRuns(ctx context.Context, limit int) []miscWorkflowRunSummary {
	out := []miscWorkflowRunSummary{}
	if r.db == nil {
		return out
	}
	sdb := r.db.SQLDB()
	if sdb == nil {
		return out
	}
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	rows, err := sdb.QueryContext(ctx, `
		SELECT r.id, r.workflow_name, r.started_at, r.finished_at, r.status, r.trigger,
		       (SELECT COUNT(*) FROM workflow_gate_runs g WHERE g.run_id = r.id) AS gate_count
		FROM workflow_runs r
		ORDER BY r.started_at DESC
		LIMIT ?`, limit)
	if err != nil {
		return out
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			id, workflowName, status string
			finishedAt               *int64
			trigger                  *string
			startedAt                int64
			gateCount                int
		)
		if err := rows.Scan(&id, &workflowName, &startedAt, &finishedAt, &status, &trigger, &gateCount); err != nil {
			continue
		}
		out = append(out, miscWorkflowRunSummary{
			ID: id, WorkflowName: workflowName, StartedAt: startedAt,
			FinishedAt: finishedAt, Status: status, Trigger: trigger, GateCount: gateCount,
		})
	}
	return out
}

func (r *Router) miscGetWorkflowRun(ctx context.Context, runID string) (*miscWorkflowRunRecord, error) {
	sdb := r.db.SQLDB()
	if sdb == nil {
		return nil, nil
	}

	var (
		id, workflowName, status string
		finishedAt               *int64
		trigger                  *string
		startedAt                int64
	)
	row := sdb.QueryRowContext(ctx,
		`SELECT id, workflow_name, started_at, finished_at, status, trigger
		 FROM workflow_runs WHERE id = ?`, runID)
	switch err := row.Scan(&id, &workflowName, &startedAt, &finishedAt, &status, &trigger); {
	case err == nil:
	case miscIsNoRows(err):
		return nil, nil
	case miscIsMissingTable(err):
		return nil, nil
	default:
		return nil, err
	}

	rec := &miscWorkflowRunRecord{
		ID: id, WorkflowName: workflowName, StartedAt: startedAt,
		FinishedAt: finishedAt, Status: status, Trigger: trigger,
		Gates: []miscWorkflowGateRecord{},
	}

	gateRows, err := sdb.QueryContext(ctx,
		`SELECT id, run_id, gate_id, started_at, finished_at, exit_code,
		        decision, command, stdout_tail, stderr_tail
		 FROM workflow_gate_runs
		 WHERE run_id = ? ORDER BY started_at ASC, rowid ASC`, runID)
	if err != nil {
		return rec, nil
	}
	defer func() { _ = gateRows.Close() }()
	for gateRows.Next() {
		var (
			gid, gRunID, gateID, decision, command string
			gStarted                               int64
			gFinished, exitCode                    *int64
			stdoutTail, stderrTail                 *string
		)
		if err := gateRows.Scan(&gid, &gRunID, &gateID, &gStarted, &gFinished,
			&exitCode, &decision, &command, &stdoutTail, &stderrTail); err != nil {
			continue
		}
		finished := gStarted
		if gFinished != nil {
			finished = *gFinished
		}
		rec.Gates = append(rec.Gates, miscWorkflowGateRecord{
			ID: gid, RunID: gRunID, GateID: gateID, StartedAt: gStarted,
			FinishedAt: finished, ExitCode: exitCode, Decision: decision,
			Command: command, StdoutTail: miscStrOrEmpty(stdoutTail), StderrTail: miscStrOrEmpty(stderrTail),
		})
	}
	return rec, nil
}

func miscStrOrEmpty(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func miscIsNoRows(err error) bool {
	return err != nil && strings.Contains(err.Error(), "no rows in result set")
}

func miscIsMissingTable(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "no such table")
}

type miscBundleFile struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

type miscConfigBundle struct {
	Kind          string           `json:"kind"`
	FormatVersion int              `json:"formatVersion"`
	SSGVersion    string           `json:"ssgVersion"`
	ExportedAt    string           `json:"exportedAt"`
	Label         string           `json:"label,omitempty"`
	Config        *string          `json:"config"`
	Budget        *string          `json:"budget"`
	Rules         []miscBundleFile `json:"rules"`
	Presets       []miscBundleFile `json:"presets"`
	HubPins       json.RawMessage  `json:"hubPins"`
}

var miscRuleFileName = lazyRe(`^[A-Za-z0-9][A-Za-z0-9._-]*\.rules$`)

func miscReadRuleFiles(dir string) []miscBundleFile {
	out := []miscBundleFile{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if miscRuleFileName().MatchString(e.Name()) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		if content, ok := miscReadFile(filepath.Join(dir, name)); ok {
			out = append(out, miscBundleFile{Name: name, Content: content})
		}
	}
	return out
}

func (r *Router) miscServerPaths() (rulesDir, configPath, presetsDir string) {
	rulesDir = r.store.RulesDir()
	configPath = evalModeDashboardConfigPath()
	presetsDir = filepath.Join(miscDirName(rulesDir), "presets")
	return rulesDir, configPath, presetsDir
}

func (r *Router) handleJSONConfigExport(w http.ResponseWriter, req *http.Request) {
	q := req.URL.Query()
	rulesDir, configPath, presetsDir := r.miscServerPaths()

	includeConfig := q.Get("config") != "0"
	includePresets := q.Get("presets") != "0"
	includeHubPins := q.Get("hub") != "0"
	includeBudget := q.Get("budget") != "0"

	cfg := miscExportOptionalFile(includeConfig, configPath)

	budget := miscExportOptionalFile(includeBudget, budgetConfigPath())

	hubPins := miscExportHubPins(includeHubPins)

	ruleFiles := miscReadRuleFiles(rulesDir)
	presets := []miscBundleFile{}
	if includePresets {
		presets = miscReadRuleFiles(presetsDir)
	}

	bundle := miscConfigBundle{
		Kind:          "ssg-config-bundle",
		FormatVersion: 1,
		SSGVersion:    r.version,
		ExportedAt:    time.Now().UTC().Format("2006-01-02T15:04:05.000Z07:00"),
		Config:        cfg,
		Budget:        budget,
		Rules:         ruleFiles,
		Presets:       presets,
		HubPins:       hubPins,
	}
	if label := q.Get("label"); label != "" {
		bundle.Label = label
	}

	b, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to encode bundle")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/json")
	if q.Get("download") == "1" {
		h.Set("Content-Disposition", `attachment; filename="ssg-config-bundle.json"`)
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b)
}

func miscExportOptionalFile(include bool, path string) *string {
	if !include {
		return nil
	}
	if raw, ok := miscReadFile(path); ok {
		return &raw
	}
	return nil
}

func miscExportHubPins(include bool) json.RawMessage {
	hubPins := json.RawMessage("null")
	if !include {
		return hubPins
	}
	if raw, ok := miscReadFile(config.Path("hub-pins.json")); ok {
		var probe any
		if json.Unmarshal([]byte(raw), &probe) == nil {
			hubPins = json.RawMessage(raw)
		}
	}
	return hubPins
}

type miscApplyPlanItem struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Action string `json:"action"`
	Reason string `json:"reason,omitempty"`
}

type miscApplyCounts struct {
	Added   int `json:"added"`
	Updated int `json:"updated"`
	Removed int `json:"removed"`
	Skipped int `json:"skipped"`
}

type miscImportBody struct {
	Bundle         json.RawMessage `json:"bundle"`
	Text           *string         `json:"text"`
	Mode           *string         `json:"mode"`
	DryRun         *bool           `json:"dryRun"`
	IncludeConfig  *bool           `json:"includeConfig"`
	IncludePresets *bool           `json:"includePresets"`
	IncludeBudget  *bool           `json:"includeBudget"`
}

func (r *Router) handleJSONConfigImport(w http.ResponseWriter, req *http.Request) {
	var body miscImportBody
	if err := readJSONBody(req, &body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	rawBundle, rerr := miscImportRawBundle(body)
	if rerr != "" {
		writeError(w, http.StatusBadRequest, rerr)
		return
	}

	parsed, verr := miscValidateBundle(rawBundle)
	if verr != "" {
		writeError(w, http.StatusBadRequest, verr)
		return
	}
	if msg := miscInvalidBundleRules("rules", parsed.Rules) + miscInvalidBundleRules("presets", parsed.Presets); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}

	rulesDir, configPath, presetsDir := r.miscServerPaths()
	opts := miscImportApplyOpts(body)
	opts.rulesDir, opts.configPath, opts.presetsDir = rulesDir, configPath, presetsDir
	result := miscApplyConfigBundle(parsed, opts)

	resp := map[string]any{
		"ok":        true,
		"dryRun":    result.dryRun,
		"mode":      result.mode,
		"plan":      result.plan,
		"backupDir": result.backupDir,
		"counts":    result.counts,
	}
	if opts.dryRun {
		writeJSON(w, http.StatusOK, resp)
		return
	}

	resp["reconcile"] = r.miscReconcileImportedRules(req.Context(), rulesDir)

	r.hub.Broadcast("rules-changed", nil)

	writeJSON(w, http.StatusOK, resp)
}

func miscImportApplyOpts(body miscImportBody) miscApplyOpts {
	mode := "merge"
	if body.Mode != nil && *body.Mode == "replace" {
		mode = "replace"
	}
	return miscApplyOpts{
		mode:           mode,
		dryRun:         body.DryRun != nil && *body.DryRun,
		includeConfig:  body.IncludeConfig == nil || *body.IncludeConfig,
		includePresets: body.IncludePresets == nil || *body.IncludePresets,
		includeBudget:  body.IncludeBudget == nil || *body.IncludeBudget,
	}
}

func miscImportRawBundle(body miscImportBody) (json.RawMessage, string) {
	if len(body.Bundle) != 0 || body.Text == nil {
		return body.Bundle, ""
	}
	var probe any
	if json.Unmarshal([]byte(*body.Text), &probe) != nil {
		return nil, "bundle text is not valid JSON"
	}
	return json.RawMessage(*body.Text), ""
}

func miscValidateBundle(raw json.RawMessage) (*miscConfigBundle, string) {
	if len(raw) == 0 {
		return nil, "Not a JSON object"
	}
	var probe map[string]json.RawMessage
	if json.Unmarshal(raw, &probe) != nil {
		return nil, "Not a JSON object"
	}

	fvInt, errStr := miscValidateBundleHeader(probe)
	if errStr != "" {
		return nil, errStr
	}

	if !miscProbeOptStringOK(probe, "config") {
		return nil, "config must be a string or null"
	}

	if !miscProbeOptStringOK(probe, "budget") {
		return nil, "budget must be a string or null"
	}

	rules, presets, errStr := miscValidateBundleFiles(probe)
	if errStr != "" {
		return nil, errStr
	}
	return miscBuildBundle(probe, fvInt, rules, presets), ""
}

func miscValidateBundleHeader(probe map[string]json.RawMessage) (int64, string) {
	var kind string
	_ = json.Unmarshal(probe["kind"], &kind)
	if kind != "ssg-config-bundle" {
		return 0, `Not an SSG config bundle (kind="` + kind + `")`
	}

	var fv json.Number
	if probe["formatVersion"] == nil || json.Unmarshal(probe["formatVersion"], &fv) != nil {
		return 0, "Unsupported bundle formatVersion <nil> — this ssg understands up to 1; run 'ssg update'"
	}
	fvInt, ferr := fv.Int64()
	if ferr != nil || fvInt < 1 || fvInt > 1 {
		return 0, "Unsupported bundle formatVersion " + fv.String() + " — this ssg understands up to 1; run 'ssg update'"
	}
	return fvInt, ""
}

func miscProbeOptStringOK(probe map[string]json.RawMessage, key string) bool {
	raw, ok := probe[key]
	if !ok || string(raw) == "null" {
		return true
	}
	var s string
	return json.Unmarshal(raw, &s) == nil
}

func miscProbeOptString(probe map[string]json.RawMessage, key string) *string {
	raw, ok := probe[key]
	if !ok || string(raw) == "null" {
		return nil
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return nil
	}
	return &s
}

func miscValidateBundleFiles(probe map[string]json.RawMessage) (rules, presets []miscBundleFile, errStr string) {
	if probe["rules"] == nil || !miscDecodeBundleFiles(probe["rules"], &rules) {
		return nil, nil, "rules must be an array of {name, content}"
	}
	if presetsRaw, ok := probe["presets"]; ok && string(presetsRaw) != "null" {
		if !miscDecodeBundleFiles(presetsRaw, &presets) {
			return nil, nil, "presets must be an array of {name, content}"
		}
	}
	for _, f := range append(append([]miscBundleFile{}, rules...), presets...) {
		if !miscRuleFileName().MatchString(f.Name) {
			return nil, nil, `Illegal file name in bundle: "` + f.Name + `"`
		}
	}
	return rules, presets, ""
}

func miscBuildBundle(probe map[string]json.RawMessage, fvInt int64, rules, presets []miscBundleFile) *miscConfigBundle {
	out := &miscConfigBundle{
		Kind:          "ssg-config-bundle",
		FormatVersion: int(fvInt),
		SSGVersion:    "unknown",
		ExportedAt:    "",
		Config:        nil,
		Budget:        nil,
		Rules:         rules,
		Presets:       presets,
		HubPins:       json.RawMessage("null"),
	}
	var ver string
	if json.Unmarshal(probe["ssgVersion"], &ver) == nil && ver != "" {
		out.SSGVersion = ver
	}
	var exported string
	if json.Unmarshal(probe["exportedAt"], &exported) == nil {
		out.ExportedAt = exported
	}
	out.Config = miscProbeOptString(probe, "config")
	out.Budget = miscProbeOptString(probe, "budget")
	if hp, ok := probe["hubPins"]; ok && len(hp) > 0 {
		out.HubPins = hp
	}
	var label string
	if json.Unmarshal(probe["label"], &label) == nil && label != "" {
		out.Label = label
	}
	return out
}

func miscDecodeBundleFiles(raw json.RawMessage, dst *[]miscBundleFile) bool {
	var arr []map[string]json.RawMessage
	if json.Unmarshal(raw, &arr) != nil {
		return false
	}
	out := make([]miscBundleFile, 0, len(arr))
	for _, m := range arr {
		var name, content string
		if json.Unmarshal(m["name"], &name) != nil {
			return false
		}
		if json.Unmarshal(m["content"], &content) != nil {
			return false
		}
		out = append(out, miscBundleFile{Name: name, Content: content})
	}
	*dst = out
	return true
}

type miscApplyOpts struct {
	rulesDir       string
	configPath     string
	presetsDir     string
	mode           string
	dryRun         bool
	includeConfig  bool
	includePresets bool
	includeBudget  bool
}

type miscApplyResult struct {
	dryRun    bool
	mode      string
	plan      []miscApplyPlanItem
	backupDir *string
	counts    miscApplyCounts
}

func miscApplyConfigBundle(bundle *miscConfigBundle, opts miscApplyOpts) miscApplyResult {
	sigmashakeDir := miscDirName(opts.rulesDir)
	stamp := strings.NewReplacer(":", "-", ".", "-").Replace(time.Now().UTC().Format("2006-01-02T15:04:05.000Z07:00"))
	a := &miscBundleApplier{
		opts:          opts,
		sigmashakeDir: sigmashakeDir,
		backupRoot:    filepath.Join(sigmashakeDir, "import-backups", stamp),
	}

	if opts.includeConfig && bundle.Config != nil {
		a.applyConfig(*bundle.Config)
	}

	if opts.includeBudget && bundle.Budget != nil {
		budgetPath := budgetConfigPath()
		a.upsert("budget", "budget.json", budgetPath, filepath.Dir(budgetPath), *bundle.Budget, 0o600, "budget.json")
	}

	a.applyFiles("rule", bundle.Rules, opts.rulesDir, "rules")
	if opts.includePresets {
		a.applyFiles("preset", bundle.Presets, opts.presetsDir, "presets")
	}

	plan := a.plan
	if plan == nil {
		plan = []miscApplyPlanItem{}
	}
	var backupDir *string
	if a.usedBackup {
		backupDir = &a.backupRoot
	}
	return miscApplyResult{
		dryRun:    opts.dryRun,
		mode:      opts.mode,
		plan:      plan,
		backupDir: backupDir,
		counts:    miscTally(plan),
	}
}

type miscBundleApplier struct {
	opts          miscApplyOpts
	sigmashakeDir string
	backupRoot    string
	plan          []miscApplyPlanItem
	usedBackup    bool
}

func (a *miscBundleApplier) note(kind, name, action, reason string) {
	a.plan = append(a.plan, miscApplyPlanItem{Kind: kind, Name: name, Action: action, Reason: reason})
}

func (a *miscBundleApplier) backup(absPath, rel string) {
	a.usedBackup = true
	if a.opts.dryRun {
		return
	}
	dest := filepath.Join(a.backupRoot, rel)
	if mkErr := os.MkdirAll(filepath.Dir(dest), 0o755); mkErr == nil {
		if data, rErr := os.ReadFile(absPath); rErr == nil {
			_ = os.WriteFile(dest, data, 0o644)
		}
	}
}

func miscFileEquals(path, content string) bool {
	cur, _ := miscReadFile(path)
	return cur == content
}

func (a *miscBundleApplier) applyConfig(cfg string) {
	path := a.opts.configPath
	switch {
	case !miscPathExists(path):
		a.note("config", "config.toml", "add", "")
		if !a.opts.dryRun {
			_ = os.MkdirAll(a.sigmashakeDir, 0o755)
			_ = os.WriteFile(path, []byte(cfg), 0o644)
		}
	case a.opts.mode == "replace":
		if miscFileEquals(path, cfg) {
			a.note("config", "config.toml", "skip", "unchanged")
			return
		}
		a.note("config", "config.toml", "update", "")
		a.backup(path, "config.toml")
		if !a.opts.dryRun {
			_ = os.WriteFile(path, []byte(cfg), 0o644)
		}
	default:
		a.note("config", "config.toml", "skip", "kept local (use --replace to overwrite)")
	}
}

func (a *miscBundleApplier) upsert(kind, name, target, dir, content string, perm os.FileMode, backupRel string) {
	switch {
	case !miscPathExists(target):
		a.note(kind, name, "add", "")
		if !a.opts.dryRun {
			_ = os.MkdirAll(dir, 0o755)
			_ = os.WriteFile(target, []byte(content), perm)
		}
	case miscFileEquals(target, content):
		a.note(kind, name, "skip", "unchanged")
	default:
		a.note(kind, name, "update", "")
		a.backup(target, backupRel)
		if !a.opts.dryRun {
			_ = os.WriteFile(target, []byte(content), perm)
		}
	}
}

func (a *miscBundleApplier) applyFiles(kind string, files []miscBundleFile, destDir, relRoot string) {
	incoming := make(map[string]string, len(files))
	order := make([]string, 0, len(files))
	for _, f := range files {
		if _, dup := incoming[f.Name]; !dup {
			order = append(order, f.Name)
		}
		incoming[f.Name] = f.Content
	}
	for _, name := range order {
		target := miscSafeTarget(destDir, name)
		if target == "" {
			a.note(kind, name, "skip", "illegal name")
			continue
		}
		a.upsert(kind, name, target, destDir, incoming[name], 0o644, filepath.Join(relRoot, name))
	}

	if a.opts.mode == "replace" && miscPathExists(destDir) {
		a.removeStale(kind, incoming, destDir, relRoot)
	}
}

func (a *miscBundleApplier) removeStale(kind string, incoming map[string]string, destDir, relRoot string) {
	for _, name := range miscLocalRuleFileNames(destDir) {
		if _, has := incoming[name]; has {
			continue
		}
		target := miscSafeTarget(destDir, name)
		if target == "" {
			continue
		}
		a.note(kind, name, "remove", "")
		a.backup(target, filepath.Join(relRoot, name))
		if !a.opts.dryRun {
			_ = os.Remove(target)
		}
	}
}

func miscLocalRuleFileNames(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var local []string
	for _, e := range entries {
		if !e.IsDir() && miscRuleFileName().MatchString(e.Name()) {
			local = append(local, e.Name())
		}
	}
	sort.Strings(local)
	return local
}

func miscTally(plan []miscApplyPlanItem) miscApplyCounts {
	var c miscApplyCounts
	for _, p := range plan {
		switch p.Action {
		case "add":
			c.Added++
		case "update":
			c.Updated++
		case "remove":
			c.Removed++
		default:
			c.Skipped++
		}
	}
	return c
}

func miscSafeTarget(dir, name string) string {
	if !miscRuleFileName().MatchString(name) {
		return ""
	}
	base, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	joined := filepath.Join(base, name)
	target, err := filepath.Abs(joined)
	if err != nil {
		return ""
	}
	if target != joined {
		return ""
	}
	if !strings.HasPrefix(target, base+string(os.PathSeparator)) {
		return ""
	}
	return target
}

func miscPathExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func miscGroupsJSON(groups any) string {
	if gj, err := json.Marshal(groups); err == nil {
		return string(gj)
	}
	return "[]"
}

func (r *Router) miscReconcileImportedRules(ctx context.Context, rulesDir string) map[string]any {
	if r.db == nil {
		return map[string]any{"ok": false, "error": "database unavailable in degraded mode"}
	}

	dir := rulesDir
	if dir == "" {
		dir = r.store.RulesDir()
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return map[string]any{"ok": true, "upserted": 0, "pruned": 0}
	}

	seenIDs := make(map[string]struct{})
	var upserted int
	for _, e := range entries {
		if e.IsDir() || !miscRuleFileName().MatchString(e.Name()) {
			continue
		}
		upserted += r.miscUpsertRulesFile(ctx, filepath.Join(dir, e.Name()), seenIDs)
	}

	pruned := r.miscPruneImportedRules(ctx, dir, seenIDs)

	return map[string]any{"ok": true, "upserted": upserted, "pruned": pruned}
}

func (r *Router) miscUpsertRulesFile(ctx context.Context, absPath string, seenIDs map[string]struct{}) int {
	content, ok := miscReadFile(absPath)
	if !ok {
		return 0
	}
	parsed, parseErr := rules.ParseRulesText(content, absPath)
	if parseErr != nil {
		return 0
	}
	upserted := 0
	for _, pr := range parsed {
		if pr.Ambient {
			continue
		}
		seenIDs[pr.ID] = struct{}{}
		groupsJSON := miscGroupsJSON(pr.Groups)
		if allowrule.RefuseOwnedRule(groupsJSON) != nil {
			continue
		}
		if upErr := r.db.UpsertRule(ctx, miscDBRuleFromParsed(pr, absPath, groupsJSON)); upErr == nil {
			upserted++
		}
	}
	return upserted
}

func miscPtrOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func miscDBRuleFromParsed(pr rules.ParsedRule, absPath, groupsJSON string) db.Rule {
	var tagsJSON *string
	if len(pr.Tags) > 0 {
		if tj, jerr := json.Marshal(pr.Tags); jerr == nil {
			s := string(tj)
			tagsJSON = &s
		}
	}
	enabled := 0
	if pr.Enabled {
		enabled = 1
	}
	return db.Rule{
		ID:         pr.ID,
		Priority:   pr.Priority,
		Severity:   pr.Severity,
		Decision:   pr.Decision,
		Target:     pr.Target,
		Groups:     groupsJSON,
		Message:    pr.Message,
		Prompt:     miscPtrOrNil(pr.Prompt),
		Substitute: miscPtrOrNil(pr.Substitute),
		Context:    miscPtrOrNil(pr.Context),
		Enabled:    enabled,
		SourceFile: &absPath,
		Category:   miscPtrOrNil(pr.Category),
		Tags:       tagsJSON,
	}
}

func (r *Router) miscPruneImportedRules(ctx context.Context, dir string, seenIDs map[string]struct{}) int {
	sdb := r.db.SQLDB()
	if sdb == nil {
		return 0
	}
	dirPrefix := dir + string(os.PathSeparator)
	if len(seenIDs) == 0 {
		res, execErr := sdb.ExecContext(ctx,
			"DELETE FROM rules WHERE source_file LIKE ?", dirPrefix+"%")
		return miscRowsAffected(res, execErr)
	}
	ids := make([]string, 0, len(seenIDs))
	args := make([]any, 0, len(seenIDs)+1)
	args = append(args, dirPrefix+"%")
	for id := range seenIDs {
		ids = append(ids, id)
		args = append(args, id)
	}
	placeholders := strings.Repeat("?,", len(ids))
	placeholders = strings.TrimRight(placeholders, ",")
	q := "DELETE FROM rules WHERE source_file LIKE ? AND id NOT IN (" + placeholders + ")"
	res, execErr := sdb.ExecContext(ctx, q, args...)
	return miscRowsAffected(res, execErr)
}

func miscRowsAffected(res sql.Result, execErr error) int {
	if execErr != nil {
		return 0
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return int(n)
	}
	return 0
}

type miscInspectorTarget struct {
	ID    string `json:"id"`
	WSURL string `json:"wsUrl"`
}

func (r *Router) handleJSONInspectorTargets(w http.ResponseWriter, req *http.Request) {
	port := 6499
	if envPort := os.Getenv("SSG_INSPECTOR_PORT"); envPort != "" {
		if p, err := strconv.Atoi(strings.TrimSpace(envPort)); err == nil && p > 0 {
			port = p
		}
	}

	version := miscProbeInspectorVersion(req.Context(), port)

	var target *miscInspectorTarget
	if id, ok := miscReadFile(config.Path("inspector.target")); ok {
		id = strings.TrimSpace(id)
		if id != "" {
			target = &miscInspectorTarget{ID: id, WSURL: "ws://localhost:" + strconv.Itoa(port) + "/" + id}
		}
	}
	if target == nil {
		target = miscInspectorTargetFromEnv(os.Getenv("SSG_INSPECTOR_URL"))
	}

	var versionField any
	if version != nil {
		versionField = version
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"active":  version != nil,
		"port":    port,
		"version": versionField,
		"target":  target,
	})
}

func miscProbeInspectorVersion(ctx context.Context, port int) json.RawMessage {
	probeCtx, cancel := context.WithTimeout(ctx, 1*time.Second)
	defer cancel()
	probeURL := "http://localhost:" + strconv.Itoa(port) + "/json/version"
	hreq, err := http.NewRequestWithContext(probeCtx, http.MethodGet, probeURL, nil)
	if err != nil {
		return nil
	}
	hreq.Header.Set("User-Agent", "ssg-dashboard")
	client := &http.Client{Timeout: 1 * time.Second}
	resp, err := client.Do(hreq)
	if err != nil {
		return nil
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil
	}
	var raw map[string]json.RawMessage
	if dec := json.NewDecoder(resp.Body); dec.Decode(&raw) != nil {
		return nil
	}
	var browser string
	if json.Unmarshal(raw["Browser"], &browser) != nil || browser == "" {
		return nil
	}
	b, mErr := json.Marshal(raw)
	if mErr != nil {
		return nil
	}
	return json.RawMessage(b)
}

func miscInspectorTargetFromEnv(envURL string) *miscInspectorTarget {
	if envURL == "" {
		return nil
	}
	idx := strings.Index(envURL, "://")
	if idx < 0 {
		return nil
	}
	rest := envURL[idx+3:]
	slash := strings.IndexByte(rest, '/')
	if slash < 0 {
		return nil
	}
	path := rest[slash:]
	if q := strings.IndexByte(path, '?'); q >= 0 {
		path = path[:q]
	}
	id := strings.TrimPrefix(path, "/")
	if id == "" {
		return nil
	}
	return &miscInspectorTarget{ID: id, WSURL: envURL}
}

type miscPickDirResult struct {
	OK     bool   `json:"ok"`
	Path   string `json:"path,omitempty"`
	Reason string `json:"reason,omitempty"`
	Error  string `json:"error,omitempty"`
}

func (r *Router) handleJSONPickDir(w http.ResponseWriter, _ *http.Request) {
	result := miscPickDirectoryNative()
	writeJSON(w, http.StatusOK, result)
}

var miscPickDirectoryNative = miscPickDirectoryNativeImpl

func miscPickDirectoryNativeImpl() miscPickDirResult {
	if testing.Testing() {
		return miscPickDirResult{
			OK:     false,
			Reason: "no_picker_found",
			Error:  "native UI suppressed under go test",
		}
	}
	switch runtime.GOOS {
	case "linux":
		return miscPickDirLinux()
	case "darwin":
		return miscPickDirDarwin()
	case "windows":
		return miscPickDirWindows()
	default:
		return miscPickDirResult{OK: false, Reason: "no_picker_found",
			Error: "No native folder picker for platform " + miscPlatform() + "."}
	}
}

func miscPickDirLinux() miscPickDirResult {
	return miscPickDirResult{OK: false, Reason: "use_in_app_browser",
		Error: "No native folder picker on Linux. Use the in-app folder browser."}
}

func miscPickDirDarwin() miscPickDirResult {
	if testing.Testing() {
		return miscPickDirResult{OK: false, Reason: "no_picker_found",
			Error: "native UI suppressed under go test"}
	}
	home := os.Getenv("HOME")
	defaultClause := ""
	if home != "" {
		defaultClause = ` default location (POSIX file "` + miscAppleScriptStr(home) + `")`
	}
	script := strings.Join([]string{
		"tell me to activate",
		`set chosenFolder to (choose folder with prompt "Pick a folder for your rules"` + defaultClause + `)`,
		"POSIX path of chosenFolder",
	}, "\n")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "osascript", "-e", script)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	exitCode := miscExitCode(err)
	if exitCode == 0 {
		path := strings.TrimSpace(string(out))
		if path != "" {
			return miscPickDirResult{OK: true, Path: path}
		}
	}
	errStr := stderr.String()
	if strings.Contains(errStr, "User canceled") || strings.Contains(errStr, "-128") {
		return miscPickDirResult{OK: false, Reason: "user_cancelled", Error: "Folder picker was cancelled."}
	}
	if err != nil && exitCode < 0 {
		return miscPickDirResult{OK: false, Reason: "no_picker_found",
			Error: err.Error()}
	}
	detail := strings.TrimSpace(errStr)
	if detail == "" {
		detail = "osascript exited " + strconv.Itoa(exitCode)
	}
	return miscPickDirResult{OK: false, Reason: "spawn_failed", Error: detail}
}

func miscAppleScriptStr(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return s
}

func miscPickDirWindowsScript() string {
	return `Add-Type -AssemblyName System.Windows.Forms
$f = New-Object System.Windows.Forms.FolderBrowserDialog
$f.Description = 'Pick a folder for your rules'
$owner = New-Object System.Windows.Forms.Form
$owner.StartPosition = 'Manual'
$owner.Location = New-Object System.Drawing.Point(-2000,-2000)
$owner.Size = New-Object System.Drawing.Size(1,1)
$owner.ShowInTaskbar = $false
$owner.TopMost = $true
$owner.Show()
$owner.Activate()
$res = $f.ShowDialog($owner)
if ($res -eq [System.Windows.Forms.DialogResult]::OK) { Write-Output $f.SelectedPath } else { exit 1 }`
}

func miscPickDirWindows() miscPickDirResult {
	if testing.Testing() {
		return miscPickDirResult{OK: false, Reason: "no_picker_found",
			Error: "native UI suppressed under go test"}
	}
	script := miscPickDirWindowsScript()
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-STA", "-Command", script)
	winhide.Hide(cmd)
	out, err := cmd.Output()
	exitCode := miscExitCode(err)
	if exitCode == 0 {
		path := strings.TrimSpace(string(out))
		if path != "" {
			return miscPickDirResult{OK: true, Path: path}
		}
	}
	if exitCode == 1 {
		return miscPickDirResult{OK: false, Reason: "user_cancelled", Error: "Folder picker was cancelled."}
	}
	if err != nil && exitCode < 0 {
		return miscPickDirResult{OK: false, Reason: "no_picker_found", Error: err.Error()}
	}
	return miscPickDirResult{OK: false, Reason: "spawn_failed", Error: "powershell exited " + strconv.Itoa(exitCode)}
}

func miscExitCode(err error) int {
	if err == nil {
		return 0
	}
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode()
	}
	return -1
}

type miscMonorepoProjectNode struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Type        string `json:"type"`
	Description string `json:"description"`
}

type miscMonorepoServiceEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type miscMonorepoProjectCard struct {
	slug        string
	dir         string
	typ         string
	description string
}

func (r *Router) handleJSONMonorepoGraph(w http.ResponseWriter, req *http.Request) {
	root, err := miscResolveMonorepoRoot(req.URL.Query().Get("root"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	cards := miscDiscoverProjects(root)
	projects := make([]miscMonorepoProjectNode, 0, len(cards))
	for _, c := range cards {
		projects = append(projects, miscMonorepoProjectNode{
			ID: c.slug, Label: c.slug, Type: c.typ, Description: c.description,
		})
	}
	edges := miscBuildServiceEdges(projects, cards)

	writeJSON(w, http.StatusOK, map[string]any{
		"generatedAt": time.Now().UnixMilli(),
		"root":        root,
		"centre": map[string]string{
			"id":    filepath.Base(root),
			"label": filepath.Base(root),
		},
		"projects":     projects,
		"serviceEdges": edges,
	})
}

func miscResolveMonorepoRoot(rawRoot string) (string, error) {
	if rawRoot != "" {
		return miscResolveWorkspaceRoot(rawRoot)
	}
	if env := os.Getenv("SSG_WORKSPACE_ROOT"); env != "" {
		return miscResolveWorkspaceRoot(env)
	}
	if auto := miscAutoDiscoverMonorepo(); auto != "" {
		if resolved, err := miscResolveWorkspaceRoot(auto); err == nil {
			return resolved, nil
		}
	}
	return miscResolveWorkspaceRoot("")
}

func miscResolveWorkspaceRoot(rawRoot string) (string, error) {
	candidate := rawRoot
	if candidate == "" {
		if cwd, err := os.Getwd(); err == nil {
			candidate = cwd
		}
	}
	abs, err := filepath.Abs(candidate)
	if err != nil {
		return "", err
	}
	return miscResolveRootInHome(abs, miscHome())
}

func miscResolveRootInHome(abs, home string) (string, error) {
	if home == "" {
		return "", &miscError{"workspace root must be inside the home directory"}
	}
	realHome, err := filepath.EvalSymlinks(home)
	if err != nil {
		return "", &miscError{"home directory cannot be resolved: " + home}
	}
	if !miscPathInside(abs, home) && !miscPathInside(abs, realHome) {
		return "", &miscError{"workspace root must be inside " + home}
	}
	fi, statErr := os.Stat(abs)
	if statErr != nil || !fi.IsDir() {
		return "", &miscError{"workspace root not a directory: " + abs}
	}
	realRoot, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", &miscError{"workspace root cannot be resolved: " + abs}
	}
	if !miscPathInside(realRoot, realHome) {
		return "", &miscError{"workspace root must be inside " + home}
	}
	return realRoot, nil
}

func miscPathInside(path, base string) bool {
	return path == base || strings.HasPrefix(path, base+string(os.PathSeparator))
}

func miscHome() string {
	if h := os.Getenv("HOME"); h != "" {
		return h
	}
	if h := os.Getenv("USERPROFILE"); h != "" {
		return h
	}
	if h, err := os.UserHomeDir(); err == nil {
		return h
	}
	return ""
}

type miscError struct{ msg string }

func (e *miscError) Error() string { return e.msg }

func miscDirIsMonorepoRoot(dir string) bool {
	fi, err := os.Stat(dir)
	if err != nil || !fi.IsDir() {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	count := 0
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "sigmashake-") {
			continue
		}
		if fi, statErr := os.Stat(filepath.Join(dir, e.Name())); statErr == nil && fi.IsDir() {
			count++
		}
		if count >= 3 {
			return true
		}
	}
	return false
}

func miscAutoDiscoverMonorepo() string {
	home := miscHome()
	if home == "" {
		return ""
	}

	if root := miscWalkUpMonorepo(home); root != "" {
		return root
	}

	guesses := []string{
		filepath.Join(home, "sigmashake-mono"),
		filepath.Join(home, "src", "sigmashake-mono"),
		filepath.Join(home, "projects", "sigmashake-mono"),
		filepath.Join(home, "code", "sigmashake-mono"),
	}
	for _, g := range guesses {
		if miscDirIsMonorepoRoot(g) {
			return g
		}
	}

	return miscShallowScanMonorepo(home)
}

func miscWalkUpMonorepo(home string) string {
	cwd, err := os.Getwd()
	if err != nil {
		return ""
	}
	cur := cwd
	for i := 0; i < 6 && strings.HasPrefix(cur, home); i++ {
		if miscDirIsMonorepoRoot(cur) {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return ""
}

func miscShallowScanMonorepo(home string) string {
	top, err := os.ReadDir(home)
	if err != nil {
		return ""
	}
	for _, e := range top {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		full := filepath.Join(home, e.Name())
		if miscDirIsMonorepoRoot(full) {
			return full
		}
		if inner := miscScanMonorepoChildren(full); inner != "" {
			return inner
		}
	}
	return ""
}

func miscScanMonorepoChildren(dir string) string {
	inner, ierr := os.ReadDir(dir)
	if ierr != nil {
		return ""
	}
	for _, m := range inner {
		if strings.HasPrefix(m.Name(), ".") {
			continue
		}
		full2 := filepath.Join(dir, m.Name())
		if miscDirIsMonorepoRoot(full2) {
			return full2
		}
	}
	return ""
}

var miscEvalSymlinks = filepath.EvalSymlinks

var miscGitIgnoreTimeout = 2 * time.Second

func miscGitEnv() []string {
	env := os.Environ()
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		switch strings.ToUpper(k) {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR":
			continue
		}
		out = append(out, kv)
	}
	return append(out, "GIT_OPTIONAL_LOCKS=0")
}

var miscGitRun = func(root string, in []byte, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), miscGitIgnoreTimeout)
	defer cancel()
	pre := []string{"-c", "core.fsmonitor=false", "-C", root}
	cmd := exec.CommandContext(ctx, "git", append(pre, args...)...)
	cmd.Env = miscGitEnv()
	cmd.Stdin = bytes.NewReader(in)
	cmd.WaitDelay = wscertGitWaitDelay
	winhide.Hide(cmd)
	out, err := cmd.Output()
	if miscExitCode(err) == 1 {
		return nil, nil
	}
	return out, err
}

func miscGitCandidate(e os.DirEntry) bool {
	name := e.Name()
	return e.IsDir() && !strings.HasPrefix(name, ".") && !strings.HasPrefix(name, ":") &&
		name != "node_modules"
}

func miscGitCandidates(entries []os.DirEntry) []byte {
	var in []byte
	for _, e := range entries {
		if miscGitCandidate(e) {
			in = append(in, e.Name()+"/\x00"...)
		}
	}
	return in
}

func miscGitCheckIgnored(root string, in []byte) (ignored map[string]bool, ok bool) {
	out, err := miscGitRun(root, in, "check-ignore", "--no-index", "--stdin", "-z")
	if err != nil {
		return nil, false
	}
	ignored = map[string]bool{}
	for _, p := range strings.Split(string(out), "\x00") {
		if name, found := strings.CutSuffix(p, "/"); found {
			ignored[name] = true
		}
	}
	return ignored, true
}

func miscGitDropTracked(root string, ignored map[string]bool) (ok bool) {
	names := make([]string, 0, len(ignored))
	for name := range ignored {
		names = append(names, name)
	}
	sort.Strings(names)
	args := []string{"ls-files", "-z", "--"}
	for _, name := range names {
		args = append(args, ":(literal)"+name+"/")
	}
	tracked, err := miscGitRun(root, nil, args...)
	if err != nil {
		return false
	}
	for _, p := range strings.Split(string(tracked), "\x00") {
		name, _, _ := strings.Cut(p, "/")
		delete(ignored, name)
	}
	return true
}

func miscGitIgnoredNames(root string, entries []os.DirEntry) map[string]bool {
	in := miscGitCandidates(entries)
	if len(in) == 0 || !fpPathExists(filepath.Join(root, ".git")) {
		return nil
	}
	_, common, _ := fpGitDirs(root)
	fpNote(filepath.Join(root, ".gitignore"))
	fpNote(filepath.Join(common, "info", "exclude"))
	ignored, ok := miscGitCheckIgnored(root, in)
	if !ok {
		return nil
	}
	if len(ignored) == 0 {
		return ignored
	}
	if !miscGitDropTracked(root, ignored) {
		return nil
	}
	return ignored
}

func miscSkipTopLevel(name string, ignored map[string]bool) bool {
	return strings.HasPrefix(name, ".") || name == "node_modules" || ignored[name]
}

func miscDiscoverProjects(root string) []miscMonorepoProjectCard {
	results := []miscMonorepoProjectCard{}
	entries, err := fpReadDir(root)
	if err != nil {
		return results
	}
	fpNoteKind(root)
	realRoot, evalErr := miscEvalSymlinks(root)
	if evalErr != nil {
		return results
	}
	ignored := miscGitIgnoredNames(root, entries)
	for _, e := range entries {
		name := e.Name()
		if miscSkipTopLevel(name, ignored) {
			continue
		}
		dir := filepath.Join(root, name)
		fpNoteKind(filepath.Join(realRoot, name))
		fi, statErr := safeStatUnderRoot(realRoot, name) // fp-ok: fpNoteKind above
		if statErr != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
			continue
		}
		typ := miscClassifyProject(dir)
		if typ == "unknown" {
			continue
		}
		desc := miscDiscoverDescription(realRoot, name)
		results = append(results, miscMonorepoProjectCard{slug: name, dir: dir, typ: typ, description: desc})
	}
	sort.Slice(results, func(i, j int) bool { return results[i].slug < results[j].slug })
	return results
}

func miscDiscoverDescription(realRoot, name string) string {
	const readCap = 1 << 20
	fpNote(filepath.Join(realRoot, name, "package.json"))
	if raw, err := safeReadUnderRoot(realRoot, filepath.Join(name, "package.json"), readCap); err == nil { // fp-ok: fpNote above
		var pkg struct {
			Description string `json:"description"`
		}
		if json.Unmarshal(raw, &pkg) == nil && pkg.Description != "" {
			return pkg.Description
		}
	}
	fpNote(filepath.Join(realRoot, name, "CLAUDE.md"))
	raw, err := safeReadUnderRoot(realRoot, filepath.Join(name, "CLAUDE.md"), readCap) // fp-ok: fpNote above
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(raw), "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if len(t) > 200 {
			return t[:200]
		}
		return t
	}
	return ""
}

func miscClassifyProject(dir string) string {
	switch {
	case fpPathExists(filepath.Join(dir, "wrangler.toml")):
		return "cf-worker"
	case fpPathExists(filepath.Join(dir, "mix.exs")):
		return "elixir"
	case fpPathExists(filepath.Join(dir, "Cargo.toml")):
		return "native"
	case fpPathExists(filepath.Join(dir, "package.json")):
		return "bun"
	case miscHasGoModule(dir):
		return "native"
	default:
		return "unknown"
	}
}

func miscHasGoModule(dir string) bool {
	if fpPathExists(filepath.Join(dir, "go.mod")) {
		return true
	}
	entries, err := fpReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") || name == "node_modules" {
			continue
		}
		child := filepath.Join(dir, name)
		fi, statErr := fpStatKind(child)
		if statErr != nil || !fi.IsDir() {
			continue
		}
		if fpPathExists(filepath.Join(child, "go.mod")) {
			return true
		}
	}
	return false
}

func miscReadPackageDescription(dir string) string {
	raw, ok := miscReadFile(filepath.Join(dir, "package.json"))
	if !ok {
		return ""
	}
	var pkg struct {
		Description string `json:"description"`
	}
	if json.Unmarshal([]byte(raw), &pkg) != nil {
		return ""
	}
	return pkg.Description
}

func miscReadClaudeMdSummary(dir string) string {
	raw, ok := miscReadFile(filepath.Join(dir, "CLAUDE.md"))
	if !ok {
		return ""
	}
	for _, line := range strings.Split(raw, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if len(t) > 200 {
			return t[:200]
		}
		return t
	}
	return ""
}

var miscServiceLineRe = lazyRe(`service\s*=\s*"([^"]+)"`)

func miscBuildServiceEdges(projects []miscMonorepoProjectNode, cards []miscMonorepoProjectCard) []miscMonorepoServiceEdge {
	slugs := make(map[string]struct{}, len(projects))
	for _, p := range projects {
		slugs[p.ID] = struct{}{}
	}
	edges := []miscMonorepoServiceEdge{}
	seen := make(map[string]struct{})
	for _, card := range cards {
		wrangler := filepath.Join(card.dir, "wrangler.toml")
		text, ok := miscReadFile(wrangler)
		if !ok {
			continue
		}
		targets := miscExtractServiceTargets(text)
		for target := range targets {
			if target == card.slug {
				continue
			}
			if _, in := slugs[target]; !in {
				continue
			}
			key := card.slug + "→" + target
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			edges = append(edges, miscMonorepoServiceEdge{From: card.slug, To: target})
		}
	}
	return edges
}

func miscExtractServiceTargets(text string) map[string]struct{} {
	out := map[string]struct{}{}
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if m := miscServiceLineRe().FindStringSubmatch(line); m != nil {
			out[m[1]] = struct{}{}
		}
	}
	return out
}

type miscUninstallBody struct {
	KeepData *bool `json:"keepData"`
}

func (r *Router) handleJSONUninstallEverything(w http.ResponseWriter, req *http.Request) {
	var body miscUninstallBody
	_ = readJSONBody(req, &body)
	keepData := body.KeepData == nil || *body.KeepData

	stdout, stderr, exitCode, runErr := miscRunUninstall(req.Context(), keepData)
	if runErr != nil && exitCode < 0 {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"ok":     false,
			"error":  "Failed to launch ssg uninstall",
			"detail": runErr.Error(),
		})
		return
	}

	status := http.StatusOK
	if exitCode != 0 {
		status = http.StatusInternalServerError
	}
	writeJSON(w, status, miscUninstallBodyJSON(stdout, stderr, exitCode))
}

func miscRunUninstall(ctx context.Context, keepData bool) (stdout, stderr string, exitCode int, runErr error) {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		exe = config.SSGBinary()
	}
	args := []string{"uninstall", "--yes", "--json"}
	if keepData {
		args = append(args, "--keep-data")
	}

	ctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, args...)
	winhide.Hide(cmd)
	cmd.Env = append(os.Environ(), "NO_COLOR=1", "FORCE_COLOR=0")
	var stdoutBuf, stderrBuf strings.Builder
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf

	runErr = cmd.Run()
	return stdoutBuf.String(), stderrBuf.String(), miscExitCode(runErr), runErr
}

func miscUninstallBodyJSON(stdout, stderr string, exitCode int) map[string]any {
	var parsed map[string]any
	if json.Unmarshal([]byte(stdout), &parsed) == nil && parsed != nil {
		resp := map[string]any{}
		for k, v := range parsed {
			resp[k] = v
		}
		parsedOKFalse := false
		if okVal, has := parsed["ok"]; has {
			if b, isBool := okVal.(bool); isBool && !b {
				parsedOKFalse = true
			}
		}
		resp["ok"] = exitCode == 0 && !parsedOKFalse
		resp["exitCode"] = exitCode
		if stderr != "" {
			resp["stderr"] = stderr
		}
		return resp
	}
	return map[string]any{
		"ok":       exitCode == 0,
		"exitCode": exitCode,
		"stdout":   stdout,
		"stderr":   stderr,
	}
}
