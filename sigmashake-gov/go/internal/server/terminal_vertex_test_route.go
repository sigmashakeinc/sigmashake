package server

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	vertexTestBody    = `{"contents":[{"role":"user","parts":[{"text":"ok"}]}],"generationConfig":{"maxOutputTokens":8}}`
	vertexGooglePath  = "/publishers/google/models/"
	vertexTestWait    = 30 * time.Second
	vertexTestReadMax = 1 << 20
	vertexOAuthScope  = "https://www.googleapis.com/auth/cloud-platform"
	vertexKeyFileMax  = 64 * 1024
)

const (
	vertexMsgTokenRefused  = "Google refused the access token: check the project, the location, that the Vertex AI API is on, and that the project has access to the Gemini model."
	vertexMsgGcloudMissing = "gcloud is not installed or not on PATH: install the Google Cloud CLI and run `gcloud auth application-default login`, or use a service-account key file."
	vertexMsgModelNotFound = "Google could not find this Gemini model for the project and location (HTTP 404). Gemini 4 models answer on the global location: set the location to global and check the project."
	vertexMsgQuota         = "Google has no quota for this Gemini model in this project (HTTP 429). Try another Gemini model or try again later."
	vertexMsgGcloudFailed  = "gcloud could not print an application-default access token: run `gcloud auth application-default login` and try again."
	vertexMsgNoCredential  = "No Vertex AI credential is ready for Gemini. Add one in Terminal settings > Inference (Vertex AI, Gemini) and turn it on."
)

var vertexOAuthTokenURL = "https://oauth2.googleapis.com/token"

var vertexOAuthClient = &http.Client{
	Timeout:       vertexTestWait,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

var vertexGcloudToken = func(ctx context.Context) (string, error) {
	path, err := exec.LookPath("gcloud")
	if err != nil {
		return "", errVertexGcloudMissing
	}
	out, err := exec.CommandContext(ctx, path, "auth", "application-default", "print-access-token").Output()
	if err != nil {
		return "", errVertexGcloudFailed
	}
	return strings.TrimSpace(string(out)), nil
}

var (
	errVertexGcloudMissing = errors.New("gcloud is missing")
	errVertexGcloudFailed  = errors.New("gcloud failed")
)

type vertexTestUsage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

type vertexTestResult struct {
	OK        bool             `json:"ok"`
	Status    int              `json:"status"`
	Model     string           `json:"model"`
	Region    string           `json:"region"`
	Auth      string           `json:"auth"`
	ErrorCode string           `json:"error_code"`
	Message   string           `json:"message"`
	Usage     *vertexTestUsage `json:"usage"`
}

var vertexTestConfigLoad = func() (vertexConfig, string, bool) {
	c, ok := terminal.PickGeminiCredential()
	if !ok {
		return vertexConfig{}, "", false
	}
	return vertexConfigFromCredential(c), terminal.GeminiCredentialModel(c), true
}

func (r *Router) registerVertexTest() {
	_ = os.Remove(config.Path("terminal", "vertex-gw-token"))
	r.mux.HandleFunc("POST /api/terminal/inference/vertex-test", r.handleVertexTest)
}

func (r *Router) handleVertexTest(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, vertexRunTest(req.Context()))
}

func vertexRunTest(ctx context.Context) vertexTestResult {
	cfg, model, ok := vertexTestConfigLoad()
	if !ok {
		return vertexTestResult{ErrorCode: "no_vertex_credential", Message: vertexMsgNoCredential}
	}
	return vertexRunTestCfg(ctx, cfg, model)
}

func vertexRunTestCfg(ctx context.Context, cfg vertexConfig, model string) vertexTestResult {
	res := vertexTestResult{Model: model, Region: cfg.Region, Auth: cfg.Auth}
	if cfg.Auth == "api_key" {
		res.ErrorCode, res.Message = "vertex_api_key_unsupported", vertexMsgAPIKeyOff
		return res
	}
	if code, msg := vertexValidateConfig(cfg); code != "" {
		res.ErrorCode, res.Message = code, msg
		return res
	}
	if !terminal.ValidGeminiModel(model) {
		res.ErrorCode, res.Message = "bad_vertex_model", terminal.ErrBadVertexModel.Error()
		return res
	}
	ctx, cancel := context.WithTimeout(ctx, vertexTestWait)
	defer cancel()
	bearer, code, msg := vertexAccessToken(ctx, cfg)
	if code != "" {
		res.ErrorCode, res.Message = code, msg
		return res
	}
	up, err := vertexNewGenerateRequest(ctx, cfg, model)
	if err != nil {
		res.ErrorCode, res.Message = "bad_vertex_project", "The Vertex project or location is not valid."
		return res
	}
	up.Header.Set("Content-Type", "application/json")
	up.Header.Set("Authorization", "Bearer "+bearer)
	resp, err := vertexUpstreamClient.Do(up)
	if err != nil {
		res.ErrorCode, res.Message = "network_error", "Google is not reachable from this machine."
		return res
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, vertexTestReadMax))
	vertexFillResult(&res, resp.StatusCode, raw)
	return res
}

func vertexNewGenerateRequest(ctx context.Context, cfg vertexConfig, model string) (*http.Request, error) {
	base := vertexUpstreamBase(cfg.Region)
	if base == "" || !terminal.ValidVertexProject(cfg.Project) || !terminal.ValidGeminiModel(model) {
		return nil, errVertexBadTarget
	}
	target := base + "/v1/projects/" + cfg.Project + "/locations/" + cfg.Region + vertexGooglePath + model + ":generateContent"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, strings.NewReader(vertexTestBody))
	if err != nil {
		return nil, errVertexBadTarget
	}
	return req, nil
}

func vertexValidateConfig(cfg vertexConfig) (string, string) {
	switch {
	case !terminal.ValidVertexProject(cfg.Project):
		return "bad_vertex_project", "Set a valid Google Cloud project id first."
	case !vertexValidRegion(cfg.Region):
		return "bad_vertex_region", "The region must be global, us or eu."
	case cfg.Auth != "adc" && cfg.Auth != "service_account":
		return "bad_vertex_auth", "The auth must be adc or service_account."
	case cfg.Auth == "service_account" && !filepath.IsAbs(cfg.CredentialsPath):
		return "bad_vertex_credentials_path", "Set the absolute path of the service-account key file first."
	}
	return "", ""
}

func vertexAnsweredModel(answered, requested string) string {
	if answered == "" || len(answered) > 64 {
		return requested
	}
	for _, r := range answered {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_') {
			return requested
		}
	}
	return answered
}

func vertexFillResult(res *vertexTestResult, status int, raw []byte) {
	res.Status = status
	switch {
	case status >= 200 && status < 300:
		res.OK = true
		var body struct {
			ModelVersion  string `json:"modelVersion"`
			UsageMetadata struct {
				Prompt     int `json:"promptTokenCount"`
				Candidates int `json:"candidatesTokenCount"`
			} `json:"usageMetadata"`
		}
		if json.Unmarshal(raw, &body) == nil {
			res.Model = vertexAnsweredModel(body.ModelVersion, res.Model)
			res.Usage = &vertexTestUsage{InputTokens: body.UsageMetadata.Prompt, OutputTokens: body.UsageMetadata.Candidates}
		}
		res.Message = "Connected: " + res.Model + " answered through Vertex AI."
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		res.ErrorCode, res.Message = "google_refused_token", vertexMsgTokenRefused
	case status == http.StatusNotFound:
		res.ErrorCode, res.Message = "google_model_not_found", vertexMsgModelNotFound
	case status == http.StatusTooManyRequests:
		res.ErrorCode, res.Message = "google_quota", vertexMsgQuota
	default:
		res.ErrorCode, res.Message = "upstream_error", "Google answered HTTP "+strconv.Itoa(status)+"."
	}
}

func vertexAccessToken(ctx context.Context, cfg vertexConfig) (string, string, string) {
	if cfg.Auth == "service_account" {
		return vertexServiceAccountToken(ctx, cfg.CredentialsPath, time.Now())
	}
	tok, err := vertexGcloudToken(ctx)
	switch {
	case errors.Is(err, errVertexGcloudMissing):
		return "", "gcloud_missing", vertexMsgGcloudMissing
	case err != nil || tok == "":
		return "", "gcloud_failed", vertexMsgGcloudFailed
	}
	return tok, "", ""
}

type vertexServiceAccountKey struct {
	ClientEmail string `json:"client_email"`
	PrivateKey  string `json:"private_key"`
}

func vertexReadServiceAccount(path string) (vertexServiceAccountKey, *rsa.PrivateKey, bool) {
	f, err := os.Open(path)
	if err != nil {
		return vertexServiceAccountKey{}, nil, false
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, vertexKeyFileMax))
	if err != nil {
		return vertexServiceAccountKey{}, nil, false
	}
	var sa vertexServiceAccountKey
	if json.Unmarshal(raw, &sa) != nil || sa.ClientEmail == "" {
		return vertexServiceAccountKey{}, nil, false
	}
	block, _ := pem.Decode([]byte(sa.PrivateKey))
	if block == nil {
		return vertexServiceAccountKey{}, nil, false
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return vertexServiceAccountKey{}, nil, false
	}
	key, ok := parsed.(*rsa.PrivateKey)
	return sa, key, ok
}

func vertexSignJWT(sa vertexServiceAccountKey, key *rsa.PrivateKey, now time.Time) (string, error) {
	enc := base64.RawURLEncoding
	header, _ := json.Marshal(map[string]any{"alg": "RS256", "typ": "JWT"})
	claims, _ := json.Marshal(map[string]any{
		"iss":   sa.ClientEmail,
		"scope": vertexOAuthScope,
		"aud":   vertexOAuthTokenURL,
		"iat":   now.Unix(),
		"exp":   now.Add(time.Hour).Unix(),
	})
	signing := enc.EncodeToString(header) + "." + enc.EncodeToString(claims)
	digest := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		return "", err
	}
	return signing + "." + enc.EncodeToString(sig), nil
}

func vertexServiceAccountToken(ctx context.Context, path string, now time.Time) (string, string, string) {
	sa, key, ok := vertexReadServiceAccount(path)
	if !ok {
		return "", "bad_vertex_credentials_path", "The service-account key file is missing or is not a Google service-account key with an RSA private key."
	}
	jwt, err := vertexSignJWT(sa, key, now)
	if err != nil {
		return "", "oauth_failed", "Google sign-in failed: the service-account key could not sign the request."
	}
	form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {jwt}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, vertexOAuthTokenURL, bytes.NewReader([]byte(form.Encode())))
	if err != nil {
		return "", "oauth_failed", "Google sign-in failed."
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := vertexOAuthClient.Do(req)
	if err != nil {
		return "", "network_error", "Google sign-in is not reachable from this machine."
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, vertexTestReadMax))
	var out struct {
		AccessToken string `json:"access_token"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(raw, &out) != nil || out.AccessToken == "" {
		return "", "oauth_failed", "Google refused the service-account key (HTTP " + strconv.Itoa(resp.StatusCode) + "): check that the key is active and not expired."
	}
	return out.AccessToken, "", ""
}
