package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/fleetpublish"
)

type fleetAutoEnrollResult int

const (
	fleetAutoEnrollSkipped fleetAutoEnrollResult = iota
	fleetAutoEnrollJoined
	fleetAutoEnrollRetry
	fleetAutoEnrollNoOrg
)

const (
	fleetAutoEnrollTextMax = 128
)

var (
	fleetAutoEnrollFn = fleetAutoEnroll
)

type fleetAutoEnrollWhy struct {
	Stage   string
	Status  int
	Code    string
	Session bool
	APIKey  bool
}

func fleetAutoEnrollCodeOK(code string) bool {
	if code == "" || len(code) > 48 {
		return false
	}
	return fleetAutoEnrollCodeOKSegments(code) && fleetAutoEnrollCodeOKRunes(code)
}

func fleetAutoEnrollCodeOKSegments(code string) bool {
	for _, seg := range strings.Split(code, "_") {
		if len(seg) > 16 {
			return false
		}
	}
	return true
}

func fleetAutoEnrollCodeOKRunes(code string) bool {
	for _, r := range code {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_') {
			return false
		}
	}
	return true
}

var fleetAutoEnrollWhyNot atomic.Pointer[fleetAutoEnrollWhy]

func fleetAutoEnrollNote(stage string, status int, body []byte) {
	w := fleetAutoEnrollWhy{Stage: stage, Status: status}
	var m struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &m) == nil {
		if fleetAutoEnrollCodeOK(m.Error) {
			w.Code = m.Error
		}
	}
	fleetAutoEnrollWhyNot.Store(&w)
}

func fleetAutoEnrollOptOutPath() string { return config.FleetAutoEnrollOptOutPath() }

func fleetAutoEnrollLockPath() string { return config.Path("fleet-autoenroll.lock") }

func fleetAutoEnrollOptedOut() bool {
	_, err := os.Stat(fleetAutoEnrollOptOutPath())
	return err == nil
}

func fleetWriteAutoEnrollOptOut() {
	_ = fleetWriteFile(fleetAutoEnrollOptOutPath(), "opt-out\n", 0o600)
}

func fleetClearAutoEnrollOptOut() { _ = os.Remove(fleetAutoEnrollOptOutPath()) }

func fleetAutoEnrollOnUnenroll() {
	_, _ = fleetpublish.ClearAutoConfig(fleetConfigPath())
	fleetWriteAutoEnrollOptOut()
}

const ()

func fleetAutoEnrollRetryable(status int) bool {
	return status == 0 || status == http.StatusUnauthorized ||
		status == http.StatusTooManyRequests || status >= 500
}

func fleetAutoEnrollEndpointOK(raw string) bool {
	return config.FleetEndpointOK(raw)
}

const fleetAutoEnrollTokenEnv = "SSG_FLEET_ENROLL_TOKEN"

func fleetAutoEnrollCredential() string {
	return strings.TrimSpace(os.Getenv(fleetAutoEnrollTokenEnv))
}

func fleetAutoEnrollClean(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > fleetAutoEnrollTextMax {
		s = string(r[:fleetAutoEnrollTextMax])
	}
	return s
}

type fleetAutoEnrollGrant struct {
	OrgID            string `json:"org_id"`
	OrgSlug          string `json:"org_slug"`
	OrgName          string `json:"org_name"`
	Grant            string `json:"grant"`
	EnrollmentBearer string `json:"enrollment_bearer"`
}

type fleetAutoEnrollOrg struct {
	OrgID   string `json:"org_id"`
	OrgSlug string `json:"org_slug"`
	OrgName string `json:"org_name"`
}

func fleetAutoEnrollRequestGrant(ctx context.Context, base, token string) (int, []byte) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/v1/auth/enrollment-grant", bytes.NewReader([]byte("{}")))
	if err != nil {
		return 0, nil
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := fleetNoRedirectClient(fleetHTTPTimeout).Do(req)
	if err != nil {
		return 0, nil
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	return resp.StatusCode, body
}

func fleetAutoEnrollPrintOrgs(out io.Writer, body []byte) {
	var m struct {
		Orgs []fleetAutoEnrollOrg `json:"orgs"`
	}
	_ = json.Unmarshal(body, &m)
	fmt.Fprintln(out, "You belong to more than one Fleet org. This computer did not join one.")
	first := ""
	for _, o := range m.Orgs {
		slug := fleetAutoEnrollClean(o.OrgSlug)
		fmt.Fprintf(out, "  %s  %s\n", slug, fleetAutoEnrollClean(o.OrgName))
		if first == "" {
			first = slug
		}
	}
	if first == "" {
		first = "<org-slug>"
	}
	fmt.Fprintf(out, "To join one, run: ssg fleet enroll --org=%s\n", first)
}

func fleetAutoEnrollLocked(ctx context.Context, fn func()) error {
	acquired := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- config.WithPathLock(fleetAutoEnrollLockPath(), func() error {
			close(acquired)
			<-release
			return nil
		})
	}()
	select {
	case <-acquired:
	case err := <-done:
		return err
	case <-ctx.Done():
		close(release)
		return ctx.Err()
	}
	defer func() {
		close(release)
		<-done
	}()
	fn()
	return nil
}

func fleetAutoEnroll(ctx context.Context, out io.Writer) fleetAutoEnrollResult {
	return fleetAutoEnrollWith(ctx, out, func() (string, string) {
		return fleetAutoEnrollCredential(), strings.TrimRight(authFleetAPIURL(), "/")
	})
}

func fleetAutoEnrollWith(ctx context.Context, out io.Writer, cred func() (string, string)) fleetAutoEnrollResult {
	if fleetAutoEnrollOptedOut() {
		return fleetAutoEnrollSkipped
	}
	if fleetReadAgentJwt() != nil {
		return fleetAutoEnrollSkipped
	}
	credential, base := cred()
	if credential == "" {
		fleetAutoEnrollNote("credential", 0, nil)
		return fleetAutoEnrollSkipped
	}
	if base == "" {
		return fleetAutoEnrollSkipped
	}
	if !fleetAutoEnrollEndpointOK(base) {
		fleetAutoEnrollNote("endpoint", 0, nil)
		return fleetAutoEnrollSkipped
	}
	if config.RunningFromTestBinary() && os.Getenv("SSG_FLEET_API_URL") == "" && !fleetAutoEnrollBaseIsLoopback(base) {
		return fleetAutoEnrollSkipped
	}
	res := fleetAutoEnrollRetry
	if err := fleetAutoEnrollLocked(ctx, func() { res = fleetAutoEnrollJoin(ctx, out, base, credential) }); err != nil {
		fleetAutoEnrollNote("time", 0, nil)
		return fleetAutoEnrollRetry
	}
	return res
}

func fleetAutoEnrollJoin(ctx context.Context, out io.Writer, base, credential string) fleetAutoEnrollResult {
	if fleetAutoEnrollOptedOut() || fleetReadAgentJwt() != nil {
		return fleetAutoEnrollSkipped
	}
	status, body := fleetAutoEnrollRequestGrant(ctx, base, credential)
	if res, stop := fleetAutoEnrollGrantStatus(out, status, body); stop {
		return res
	}
	grant, bearer, ok := fleetAutoEnrollParseGrant(status, body)
	if !ok {
		return fleetAutoEnrollSkipped
	}

	result, status, failure := fleetSelfEnrollCall(ctx, base, bearer, fleetHostname())
	if failure != "" {
		fleetAutoEnrollNoteEnrollFailure(status, failure)
		if fleetAutoEnrollRetryable(status) {
			return fleetAutoEnrollRetry
		}
		return fleetAutoEnrollSkipped
	}
	if ctx.Err() != nil {
		fleetAutoEnrollNote("time", 0, nil)
		return fleetAutoEnrollRetry
	}
	if err := fleetStoreSelfEnrollment(ctx, result, base); err != nil {
		fleetAutoEnrollNote("store", 0, nil)
		return fleetAutoEnrollRetry
	}
	fleetAutoEnrollStorePublisher(result.Publisher)
	slug := fleetAutoEnrollClean(grant.OrgSlug)
	name := fleetAutoEnrollClean(grant.OrgName)
	if name == "" {
		name = slug
	}
	fmt.Fprintf(out, "This computer joined Fleet org %s (%s). To leave: ssg fleet unenroll\n", name, slug)
	return fleetAutoEnrollJoined
}

func fleetAutoEnrollNoteEnrollFailure(status int, failure string) {
	w := fleetAutoEnrollWhy{Stage: "enroll", Status: status}
	if code := strings.TrimPrefix(failure, "enrollment failed — "); fleetAutoEnrollCodeOK(code) {
		w.Code = code
	}
	fleetAutoEnrollWhyNot.Store(&w)
}

func fleetAutoEnrollGrantStatus(out io.Writer, status int, body []byte) (res fleetAutoEnrollResult, stop bool) {
	switch {
	case status == http.StatusOK:
		return fleetAutoEnrollSkipped, false
	case status == http.StatusConflict:
		fleetAutoEnrollPrintOrgs(out, body)
		return fleetAutoEnrollNoOrg, true
	case status == http.StatusNotFound:
		fleetAutoEnrollNote("grant", status, body)
		return fleetAutoEnrollNoOrg, true
	case fleetAutoEnrollRetryable(status):
		fleetAutoEnrollNote("grant", status, body)
		return fleetAutoEnrollRetry, true
	default:
		fleetAutoEnrollNote("grant", status, body)
		return fleetAutoEnrollSkipped, true
	}
}

func fleetAutoEnrollParseGrant(status int, body []byte) (grant fleetAutoEnrollGrant, bearer string, ok bool) {
	if json.Unmarshal(body, &grant) != nil {
		fleetAutoEnrollNote("grant", status, []byte(`{"error":"unreadable_grant"}`))
		return grant, "", false
	}
	bearer = grant.Grant
	if bearer == "" {
		bearer = grant.EnrollmentBearer
	}
	if bearer == "" {
		fleetAutoEnrollNote("grant", status, []byte(`{"error":"empty_grant"}`))
		return grant, "", false
	}
	return grant, bearer, true
}

func fleetAutoEnrollStorePublisher(p *fleetPublisherAssignment) bool {
	if p == nil {
		return false
	}
	return fleetpublish.StoreAutoPublisher(fleetConfigPath(), config.Path("rules"), p.RulesetID, p.GroupID, p.Source)
}

func fleetStorePublisherAndSay(p *fleetPublisherAssignment) {
	if fleetAutoEnrollStorePublisher(p) {
		fmt.Printf("This computer publishes its user rules to its Fleet group. Rule dir: %s\n", config.Path("rules"))
	}
}

func fleetNoRedirectClient(timeout time.Duration) *http.Client {
	c := fleetHTTPClient(timeout)
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c
}

func fleetAutoEnrollBaseIsLoopback(base string) bool {
	u, err := url.Parse(base)
	if err != nil {
		return false
	}
	h := u.Hostname()
	return h == "127.0.0.1" || h == "::1" || h == "localhost"
}

func fleetSessionOriginPath() string { return config.Path("fleet-session-origin") }

func fleetWriteSessionOrigin(base string) error {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" || base == strings.TrimRight(authFleetAPIURL(), "/") {
		if err := os.Remove(fleetSessionOriginPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	return fleetWriteFile(fleetSessionOriginPath(), base+"\n", 0o600)
}

var errFleetOriginNotRecorded = errors.New("the fleet origin of the session could not be recorded")

func authDropFleetSession() {
	h := authReadHostsFile()
	h.SSOToken, h.SSORefreshToken, h.SSOProvider = "", "", ""
	h.SSOProtocol, h.SSOEmail, h.SSOExpiresAt = "", "", ""
	h.SSOIssuerURL, h.SSOClientID = "", ""
	_ = authWriteHostsFileDirect(h)
}

func fleetSessionOrigin() string {
	if raw, err := os.ReadFile(fleetSessionOriginPath()); err == nil {
		if v := strings.TrimRight(strings.TrimSpace(string(raw)), "/"); v != "" {
			return v
		}
	}
	return strings.TrimRight(authFleetAPIURL(), "/")
}

func fleetAgentBase() string {
	if jwt := fleetReadAgentJwt(); jwt != nil {
		if b := config.FleetIssuerBase(jwt.raw); b != "" {
			return strings.TrimRight(b, "/")
		}
	}
	return strings.TrimRight(authFleetBase(""), "/")
}
