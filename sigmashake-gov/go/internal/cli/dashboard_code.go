package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

var dashCodeTimeout = 3 * time.Second

const dashExchangePrefix = "/session/exchange?code="

type dashSignIn struct {
	URL       string
	ExpiresIn int
	Legacy    bool
	GateOn    bool
	Note      string
}

var dashMintCodeFn = dashMintCode

func dashMintCode(port int, token, next string) (exchange string, expiresIn, status int, err error) {
	body, _ := json.Marshal(map[string]string{"next": next})
	req, err := http.NewRequest(http.MethodPost, fmt.Sprintf("http://%s:%d/api/session/code", serveDefaultBind, port), bytes.NewReader(body))
	if err != nil {
		return "", 0, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-SigmaShake-Token", token)
	client := &http.Client{
		Timeout:       dashCodeTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", 0, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", 0, resp.StatusCode, nil
	}
	var reply struct {
		Exchange  string `json:"exchange"`
		ExpiresIn int    `json:"expires_in"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&reply); err != nil ||
		!strings.HasPrefix(reply.Exchange, dashExchangePrefix) {
		return "", 0, resp.StatusCode, errors.New("the serve sent no sign-in code")
	}
	return reply.Exchange, reply.ExpiresIn, resp.StatusCode, nil
}

func dashSignInURL(next string) dashSignIn { return dashSignInFor(dashResolvePort(), next) }

var dashGateProbeStatusFn = dashGateProbeStatus

func dashGateProbeStatus(port int) int {
	req, err := http.NewRequest(http.MethodGet, fmt.Sprintf("http://%s:%d/api/auth/status", serveDefaultBind, port), nil)
	if err != nil {
		return 0
	}
	client := &http.Client{
		Timeout:       dashCodeTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 8192))
	return resp.StatusCode
}

func dashLiveAuthOn(port int, pref serveDashboardAuthPref, tf *dashTokenFile) bool {
	switch dashGateProbeStatusFn(port) {
	case http.StatusOK:
		return false
	case http.StatusUnauthorized:
		return true
	}
	return dashAuthOn(pref, tf)
}

func dashSignInFor(port int, next string) dashSignIn {
	base := fmt.Sprintf("http://%s:%d", serveDefaultBind, port)
	bare := base
	if next != "/" {
		bare += next
	}
	tf := dashReadTokenFile()
	if tf == nil || tf.Token == "" {
		return dashSignIn{URL: bare}
	}
	exchange, ttl, status, err := dashMintCodeFn(port, tf.Token, next)
	switch {
	case err == nil && status == http.StatusOK:
		return dashSignIn{URL: base + exchange, ExpiresIn: ttl}
	case status == http.StatusNotFound || status == http.StatusMethodNotAllowed:
		return dashSignIn{URL: bare + "?token=" + tf.Token, Legacy: true}
	case status == 0 && err != nil:
		return dashSignIn{URL: bare, Note: fmt.Sprintf(
			"no serve answered on port %d. Run `ssg serve`, then run this command again", port)}
	}
	return dashSignInRefused(port, bare, status)
}

func dashSignInRefused(port int, bare string, status int) dashSignIn {
	probe := dashGateProbeStatusFn(port)
	if probe == http.StatusOK {
		return dashSignIn{URL: bare}
	}
	return dashSignIn{URL: bare, GateOn: probe == http.StatusUnauthorized, Note: fmt.Sprintf(
		"the serve on port %d did not give a sign-in code (HTTP %d). Check that it uses the token of this machine", port, status)}
}

func dashPrintSignInNote(s dashSignIn) {
	switch {
	case s.ExpiresIn > 0:
		fmt.Fprintf(os.Stderr, "This link works once and for %d seconds. Run the command again for a new one.\n", s.ExpiresIn)
	case s.Legacy:
		fmt.Fprint(os.Stderr, "This serve is older and takes the token in the URL. Restart or update it for single-use links.\n")
	case s.Note != "":
		fmt.Fprintf(os.Stderr, "ssg dashboard: %s.\n", s.Note)
	}
}

func dashSignInAuthEnabled(prefEnabled bool, s dashSignIn) bool {
	return prefEnabled || s.ExpiresIn > 0 || s.Legacy || s.GateOn
}

func dashSignInJSON(s dashSignIn, authEnabled bool) map[string]any {
	m := map[string]any{
		"url":          s.URL,
		"expires_in":   dashNullableInt(int64(s.ExpiresIn)),
		"auth_enabled": authEnabled,
	}
	if s.Note != "" {
		m["note"] = s.Note
	}
	return m
}
