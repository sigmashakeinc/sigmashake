package terminal

import (
	"encoding/json"
	"errors"
	"log"
	"sync"
)

type credentialFile struct {
	ID                  string `json:"id"`
	Kind                string `json:"kind"`
	Label               string `json:"label"`
	Enabled             bool   `json:"enabled"`
	LegacyShared        bool   `json:"legacy_shared,omitempty"`
	APIKey              string `json:"api_key,omitempty"`
	APIKeyProtected     string `json:"api_key_protected,omitempty"`
	AdminKey            string `json:"admin_key,omitempty"`
	AdminKeyProtected   string `json:"admin_key_protected,omitempty"`
	BudgetMonthlyMicros int64  `json:"budget_monthly_micros,omitempty"`

	VertexProjectID       string `json:"vertex_project_id,omitempty"`
	VertexRegion          string `json:"vertex_region,omitempty"`
	VertexAuth            string `json:"vertex_auth,omitempty"`
	VertexCredentialsPath string `json:"vertex_credentials_path,omitempty"`
	VertexModel           string `json:"vertex_model,omitempty"`
	VertexAPIKey          string `json:"vertex_api_key,omitempty"`
	VertexAPIKeyProtected string `json:"vertex_api_key_protected,omitempty"`
}

type inferenceFile struct {
	Schema      int              `json:"schema,omitempty"`
	Credentials []credentialFile `json:"credentials,omitempty"`

	Provider        string `json:"provider"`
	APIKey          string `json:"api_key,omitempty"`
	APIKeyProtected string `json:"api_key_protected,omitempty"`
	APIUsage        *bool  `json:"api_usage,omitempty"`
	APIFallback     *bool  `json:"api_fallback_on_limits,omitempty"`

	AdminKey            string `json:"admin_key,omitempty"`
	AdminKeyProtected   string `json:"admin_key_protected,omitempty"`
	BudgetMonthlyMicros int64  `json:"budget_monthly_micros,omitempty"`

	APIBackend            string `json:"api_backend,omitempty"`
	VertexProjectID       string `json:"vertex_project_id,omitempty"`
	VertexRegion          string `json:"vertex_region,omitempty"`
	VertexAuth            string `json:"vertex_auth,omitempty"`
	VertexCredentialsPath string `json:"vertex_credentials_path,omitempty"`
	VertexAPIKey          string `json:"vertex_api_key,omitempty"`
	VertexAPIKeyProtected string `json:"vertex_api_key_protected,omitempty"`
	VertexModel           string `json:"vertex_model,omitempty"`
}

func sealField(plain, what string) (clear, blob string, err error) {
	switch {
	case plain == "":
		return "", "", nil
	case inferenceKeySealed:
		blob, err := sealInferenceKey(plain)
		if err != nil {
			return "", "", errors.New("could not protect the " + what)
		}
		return "", blob, nil
	}
	return plain, "", nil
}

func openField(plain, blob string) string {
	if blob == "" {
		return plain
	}
	k, err := openInferenceKey(blob)
	if err != nil {
		return ""
	}
	return k
}

func buildLegacyFile(s InferenceSettings) (inferenceFile, error) {
	f := inferenceFile{Provider: s.Provider, APIUsage: s.APIUsage, APIFallback: s.APIFallback, BudgetMonthlyMicros: s.BudgetMonthlyMicros}
	f.APIBackend, f.VertexProjectID, f.VertexRegion, f.VertexAuth = s.APIBackend, s.VertexProjectID, s.VertexRegion, s.VertexAuth
	f.VertexCredentialsPath, f.VertexModel = s.VertexCredentialsPath, s.VertexModel
	var err error
	if f.APIKey, f.APIKeyProtected, err = sealField(s.APIKey, "API key"); err != nil {
		return f, err
	}
	if f.AdminKey, f.AdminKeyProtected, err = sealField(s.AdminKey, "admin key"); err != nil {
		return f, err
	}
	if f.VertexAPIKey, f.VertexAPIKeyProtected, err = sealField(s.VertexAPIKey, "Vertex API key"); err != nil {
		return f, err
	}
	return f, nil
}

func encodeLegacyInferenceFile(s InferenceSettings) ([]byte, error) {
	f, err := buildLegacyFile(s)
	if err != nil {
		return nil, err
	}
	return json.Marshal(f)
}

func encodeInferenceFile(s InferenceSettings) ([]byte, error) {
	s.Credentials = s.effectiveCredentials()
	s.deriveLegacy()
	f, err := buildLegacyFile(s)
	if err != nil {
		return nil, err
	}
	f.Schema = credentialSchema
	for _, c := range s.Credentials {
		cf, err := encodeCredential(c)
		if err != nil {
			return nil, err
		}
		f.Credentials = append(f.Credentials, cf)
	}
	return json.Marshal(f)
}

func encodeCredential(c Credential) (credentialFile, error) {
	cf := credentialFile{
		ID: c.ID, Kind: c.Kind, Label: c.Label, Enabled: c.Enabled, LegacyShared: c.LegacyShared,
		BudgetMonthlyMicros: c.BudgetMonthlyMicros, VertexProjectID: c.VertexProjectID, VertexRegion: c.VertexRegion,
		VertexAuth: c.VertexAuth, VertexCredentialsPath: c.VertexCredentialsPath, VertexModel: c.VertexModel,
	}
	var err error
	if cf.APIKey, cf.APIKeyProtected, err = sealField(c.APIKey, "API key"); err != nil {
		return cf, err
	}
	if cf.AdminKey, cf.AdminKeyProtected, err = sealField(c.AdminKey, "admin key"); err != nil {
		return cf, err
	}
	if cf.VertexAPIKey, cf.VertexAPIKeyProtected, err = sealField(c.VertexAPIKey, "Vertex API key"); err != nil {
		return cf, err
	}
	return cf, nil
}

func (cf credentialFile) credential() Credential {
	return Credential{
		ID: cf.ID, Kind: cf.Kind, Label: cf.Label, Enabled: cf.Enabled, LegacyShared: cf.LegacyShared,
		APIKey: openField(cf.APIKey, cf.APIKeyProtected), AdminKey: openField(cf.AdminKey, cf.AdminKeyProtected),
		BudgetMonthlyMicros: cf.BudgetMonthlyMicros, VertexProjectID: cf.VertexProjectID, VertexRegion: cf.VertexRegion,
		VertexAuth: cf.VertexAuth, VertexCredentialsPath: cf.VertexCredentialsPath, VertexModel: cf.VertexModel,
		VertexAPIKey: openField(cf.VertexAPIKey, cf.VertexAPIKeyProtected),
	}
}

func (cf credentialFile) hasPlainSecret() bool {
	return cf.APIKey != "" || cf.AdminKey != "" || cf.VertexAPIKey != ""
}

func (f inferenceFile) vertexKey() string { return openField(f.VertexAPIKey, f.VertexAPIKeyProtected) }

func (f inferenceFile) adminKey() string { return openField(f.AdminKey, f.AdminKeyProtected) }

func (f inferenceFile) key() string { return openField(f.APIKey, f.APIKeyProtected) }

func (f inferenceFile) needsSealing() bool {
	if !inferenceKeySealed {
		return false
	}
	if f.APIKey != "" || f.AdminKey != "" || f.VertexAPIKey != "" {
		return true
	}
	for _, c := range f.Credentials {
		if c.hasPlainSecret() {
			return true
		}
	}
	return false
}

var resealFailLogged sync.Once

func noteResealFailure(err error) {
	if err == nil {
		return
	}
	resealFailLogged.Do(func() {
		log.Printf("[terminal/inference] could not protect the stored API key: %v", err)
	})
}
