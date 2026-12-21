package terminal

import (
	"errors"
	"path/filepath"
)

const (
	APIBackendAnthropic = "anthropic"
	APIBackendVertex    = "vertex"

	VertexAuthADC            = "adc"
	VertexAuthServiceAccount = "service_account"
	VertexAuthAPIKey         = "api_key"

	VertexRegionGlobal = "global"
	VertexRegionUS     = "us"
	VertexRegionEU     = "eu"

	DefaultVertexModel = "gemini-4-neon"

	vertexModelPinMarker = "SSG_ANTHROPIC_MODEL_PINNED"
	vertexKeyMax         = 512
	vertexPathMax        = 1024
)

var vertexModels = []string{"gemini-4-neon", "gemini-4-argon", "gemini-4-hydrogen", "gemini-4-carbon"}

var vertexProjectRe = lazyRe(`^[a-z][a-z0-9-]{4,28}[a-z0-9]$`)

var (
	ErrBadVertexProject         = errors.New("vertex_project_id must be a Google Cloud project id: 6 to 30 lowercase letters, digits or hyphens, starting with a letter")
	ErrBadVertexRegion          = errors.New("vertex_region must be global, us or eu")
	ErrBadVertexAuth            = errors.New("vertex_auth must be adc, service_account or api_key")
	ErrBadVertexCredentialsPath = errors.New("vertex_credentials_path must be an absolute path")
	ErrBadVertexModel           = errors.New("vertex_model must be gemini-4-neon, gemini-4-argon, gemini-4-hydrogen or gemini-4-carbon")
	ErrBadAPIBackend            = errors.New("api_backend must be anthropic: Vertex AI serves only Gemini panes")
	ErrBadVertexAPIKey          = errors.New("vertex_api_key is not a valid key")
)

var vertexSetupEnv = []string{
	"CLAUDE_CODE_USE_VERTEX", "ANTHROPIC_VERTEX_PROJECT_ID", "CLOUD_ML_REGION",
	"ANTHROPIC_VERTEX_BASE_URL", "CLAUDE_CODE_SKIP_VERTEX_AUTH", vertexModelPinMarker,
}

var vertexPinnedModelEnv = []string{
	"ANTHROPIC_MODEL", "ANTHROPIC_DEFAULT_OPUS_MODEL", "ANTHROPIC_DEFAULT_SONNET_MODEL", "ANTHROPIC_DEFAULT_HAIKU_MODEL",
}

const vertexCredentialsEnv = "GOOGLE_APPLICATION_CREDENTIALS"

func VertexModels() []string { return append([]string(nil), vertexModels...) }

func ValidVertexProject(p string) bool { return vertexProjectRe().MatchString(p) }

func ValidVertexRegion(r string) bool {
	return r == VertexRegionGlobal || r == VertexRegionUS || r == VertexRegionEU
}

func ValidVertexAuth(a string) bool {
	return a == VertexAuthADC || a == VertexAuthServiceAccount || a == VertexAuthAPIKey
}

func ValidVertexModel(m string) bool { return containsString(vertexModels, m) }

func ValidAPIBackend(b string) bool { return b == APIBackendAnthropic }

func ValidVertexCredentialsPath(p string) bool {
	if len(p) > vertexPathMax || !filepath.IsAbs(p) {
		return false
	}
	for _, r := range p {
		if r < ' ' || r == 0x7f {
			return false
		}
	}
	return true
}

func ValidVertexAPIKey(k string) bool {
	if k == "" || len(k) > vertexKeyMax {
		return false
	}
	for _, r := range k {
		if r <= ' ' || r == 0x7f {
			return false
		}
	}
	return true
}

func (s InferenceSettings) UsesVertex() bool { return s.APIBackend == APIBackendVertex }

func (s InferenceSettings) Backend() string {
	if s.UsesVertex() {
		return APIBackendVertex
	}
	return APIBackendAnthropic
}

func (s InferenceSettings) VertexRegionOrDefault() string {
	if ValidVertexRegion(s.VertexRegion) {
		return s.VertexRegion
	}
	return VertexRegionGlobal
}

func (s InferenceSettings) VertexAuthOrDefault() string {
	if ValidVertexAuth(s.VertexAuth) {
		return s.VertexAuth
	}
	return VertexAuthADC
}

func (s InferenceSettings) VertexModelOrDefault() string {
	if ValidVertexModel(s.VertexModel) {
		return s.VertexModel
	}
	return DefaultVertexModel
}

func (s InferenceSettings) normalizeVertex() InferenceSettings {
	if !ValidAPIBackend(s.APIBackend) && s.APIBackend != APIBackendVertex {
		s.APIBackend = ""
	}
	if !ValidVertexProject(s.VertexProjectID) {
		s.VertexProjectID = ""
	}
	if !ValidVertexRegion(s.VertexRegion) {
		s.VertexRegion = ""
	}
	if !ValidVertexAuth(s.VertexAuth) {
		s.VertexAuth = ""
	}
	if !ValidVertexCredentialsPath(s.VertexCredentialsPath) {
		s.VertexCredentialsPath = ""
	}
	if !ValidVertexModel(s.VertexModel) {
		s.VertexModel = ""
	}
	return s
}

func (u InferenceUpdate) validateVertex() error {
	if u.APIBackend != nil && !ValidAPIBackend(*u.APIBackend) {
		return ErrBadAPIBackend
	}
	checks := []struct {
		val   *string
		valid func(string) bool
		err   error
	}{
		{u.VertexProjectID, ValidVertexProject, ErrBadVertexProject},
		{u.VertexRegion, ValidVertexRegion, ErrBadVertexRegion},
		{u.VertexAuth, ValidVertexAuth, ErrBadVertexAuth},
		{u.VertexCredentialsPath, ValidVertexCredentialsPath, ErrBadVertexCredentialsPath},
		{u.VertexModel, ValidVertexModel, ErrBadVertexModel},
		{u.VertexAPIKey, ValidVertexAPIKey, ErrBadVertexAPIKey},
	}
	for _, c := range checks {
		if badSecret(c.val, c.valid) {
			return c.err
		}
	}
	return nil
}

func (u InferenceUpdate) applyVertexTo(s *InferenceSettings) {
	if u.APIBackend != nil {
		s.APIBackend = *u.APIBackend
	}
	if u.VertexProjectID != nil {
		s.VertexProjectID = *u.VertexProjectID
	}
	if u.VertexRegion != nil {
		s.VertexRegion = *u.VertexRegion
	}
	if u.VertexAuth != nil {
		s.VertexAuth = *u.VertexAuth
	}
	if u.VertexCredentialsPath != nil {
		s.VertexCredentialsPath = *u.VertexCredentialsPath
	}
	if u.VertexAPIKey != nil {
		s.VertexAPIKey = *u.VertexAPIKey
	}
	if u.VertexModel != nil {
		s.VertexModel = *u.VertexModel
	}
}

func envHasName(env []string, name string) bool {
	for _, kv := range env {
		if envKeyIs(kv, name) {
			return true
		}
	}
	return false
}

func claudeSubscriptionDrop() []string {
	return append(append([]string(nil), claudeAPIEnv...), vertexSetupEnv...)
}

func vertexShellDrop() []string {
	return append(append(claudeSubscriptionDrop(), vertexCredentialsEnv), vertexPinnedModelEnv...)
}

func dropGovPinnedModels(env []string) []string {
	if !envHasName(env, vertexModelPinMarker) {
		return env
	}
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if !envKeyInList(kv, vertexPinnedModelEnv) && !envKeyIs(kv, vertexCredentialsEnv) {
			out = append(out, kv)
		}
	}
	return out
}

func vertexInferenceReady(s InferenceSettings) bool {
	if !ValidVertexProject(s.VertexProjectID) {
		return false
	}
	switch s.VertexAuthOrDefault() {
	case VertexAuthServiceAccount:
		return s.VertexCredentialsPath != ""
	case VertexAuthAPIKey:
		return s.VertexAPIKey != ""
	}
	return true
}
