package terminal

import (
	"errors"
	"time"
)

const (
	CredKindAnthropic = "anthropic"
	CredKindVertex    = "vertex"

	MaxCredentials = 16
	CredLabelMax   = 40

	CredIDLegacyAnthropic = "cred_legacy_anthropic"
	CredIDLegacyVertex    = "cred_legacy_vertex"
)

const (
	CredCodeBadLabel              = "bad_label"
	CredCodeBadKind               = "bad_credential_kind"
	CredCodeNotFound              = "credential_not_found"
	CredCodeLimit                 = "credential_limit"
	CredCodeDuplicateKey          = "duplicate_key"
	CredCodeVertexAPIKeyUnsupport = "vertex_api_key_unsupported"
)

type CredError struct {
	Code    string
	Message string
}

func (e *CredError) Error() string { return e.Message }

var (
	ErrCredBadLabel     = &CredError{CredCodeBadLabel, "label must be 1 to 40 characters with no control characters"}
	ErrCredBadKind      = &CredError{CredCodeBadKind, "kind must be anthropic or vertex"}
	ErrCredNotFound     = &CredError{CredCodeNotFound, "no credential has that id"}
	ErrCredLimit        = &CredError{CredCodeLimit, "at most 16 credentials can be stored"}
	ErrCredDuplicateKey = &CredError{CredCodeDuplicateKey, "another credential already holds this API key"}
	ErrCredVertexAPIKey = &CredError{CredCodeVertexAPIKeyUnsupport, "Google refuses API keys for Claude on Vertex AI; use adc or service_account"}
	ErrBadAPIKey        = errors.New("api_key must start with " + InferenceAPIKeyPrefix)
	ErrCredOrder        = errors.New("ids must list every credential exactly once")
)

func CredErrorCode(err error) string {
	var ce *CredError
	if errors.As(err, &ce) {
		return ce.Code
	}
	return ""
}

type Credential struct {
	ID           string
	Kind         string
	Label        string
	Enabled      bool
	LegacyShared bool

	APIKey              string `json:"-"`
	AdminKey            string `json:"-"`
	BudgetMonthlyMicros int64

	VertexProjectID       string
	VertexRegion          string
	VertexAuth            string
	VertexCredentialsPath string
	VertexModel           string
	VertexAPIKey          string `json:"-"`
}

type CredentialInput struct {
	Kind    string
	Label   string
	Enabled *bool

	APIKey              string
	AdminKey            string
	BudgetMonthlyMicros int64

	VertexProjectID       string
	VertexRegion          string
	VertexAuth            string
	VertexCredentialsPath string
	VertexModel           string
}

type CredentialPatch struct {
	Label   *string
	Enabled *bool

	APIKey              *string
	AdminKey            *string
	BudgetMonthlyMicros *int64

	VertexProjectID       *string
	VertexRegion          *string
	VertexAuth            *string
	VertexCredentialsPath *string
	VertexModel           *string
}

type credHealth struct {
	CooldownUntil time.Time
	LastKind      string
}

const (
	credSkipDisabled        = "disabled"
	credSkipNotReady        = "not_ready"
	credSkipCooling         = "cooling"
	credSkipBudget          = "budget"
	credSkipUnsupportedAuth = "unsupported_auth"
	credSkipAgent           = "agent"
	credSkipExcluded        = "excluded"
)

type credSkip struct {
	ID     string
	Reason string
}

type selectInputs struct {
	Now           time.Time
	AgentIsClaude bool
	Health        func(id string) credHealth
	Spend         func(adminKey string) SpendSnapshot
	BudgetBlocks  func(c Credential) bool
	Exclude       map[string]bool
}
