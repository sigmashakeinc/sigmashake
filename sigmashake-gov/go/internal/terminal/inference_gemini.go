package terminal

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const GeminiAgentID = "gemini"

const (
	geminiAgentID          = GeminiAgentID
	geminiSettingsEnv      = "GEMINI_CLI_SYSTEM_SETTINGS_PATH"
	geminiDefaultsEnv      = "GEMINI_CLI_SYSTEM_DEFAULTS_PATH"
	geminiAuthType         = "vertex-ai"
	geminiADCFileName      = "application_default_credentials.json"
	geminiSettingsFilePerm = 0o600
	geminiSettingsDirPerm  = 0o700
)

var geminiDropEnv = []string{
	"GEMINI_API_KEY", "GOOGLE_API_KEY", "GOOGLE_GENAI_USE_GCA", "GEMINI_MODEL",
	"GOOGLE_CLOUD_PROJECT_ID", "GOOGLE_CLOUD_ACCESS_TOKEN",
}

type geminiSettingsFile struct {
	path string
	data []byte
}

func ValidGeminiModel(m string) bool { return ValidVertexModel(m) }

func GeminiModels() []string { return VertexModels() }

func GeminiCredentialModel(c Credential) string {
	if ValidGeminiModel(c.VertexModel) {
		return c.VertexModel
	}
	return DefaultVertexModel
}

func geminiRegionOf(c Credential) string {
	if ValidVertexRegion(c.VertexRegion) {
		return c.VertexRegion
	}
	return VertexRegionGlobal
}

func geminiAuthOf(c Credential) string {
	if ValidVertexAuth(c.VertexAuth) {
		return c.VertexAuth
	}
	return VertexAuthADC
}

func (a Agent) withGeminiModel(model string) Agent {
	if !ValidGeminiModel(model) {
		return a
	}
	a.Launch = geminiLaunchWithModel(a.Launch, model)
	a.LastResumeLaunch = geminiLaunchWithModel(a.LastResumeLaunch, model)
	return a
}

func geminiLaunchWithModel(launch, model string) string {
	const lead = geminiAgentID + " "
	if !strings.HasPrefix(launch, lead) {
		return launch
	}
	return geminiAgentID + " -m " + model + " " + launch[len(lead):]
}

func geminiCredentialNone() InferenceRefusal {
	return InferenceRefusal("No Vertex AI credential is ready for Gemini. Add one in Terminal settings > Inference (Vertex AI, Gemini) and turn it on.")
}

func selectGeminiCredential(list []Credential, in selectInputs) (*Credential, []credSkip) {
	var skips []credSkip
	vertex := make([]Credential, 0, len(list))
	for _, c := range list {
		if c.Kind != CredKindVertex {
			skips = append(skips, credSkip{ID: c.ID, Reason: credSkipAgent})
			continue
		}
		vertex = append(vertex, c)
	}
	pick, more := selectCredentialClass(vertex, in, agentClassGemini)
	return pick, append(skips, more...)
}

func pickGeminiCredential(set InferenceSettings) *Credential {
	pick, _ := selectGeminiCredential(set.effectiveCredentials(), selectInputs{
		Now: claudeFailoverNow(), Health: healthLookupFn(),
	})
	return pick
}

func PickGeminiCredential() (Credential, bool) {
	pick := pickGeminiCredential(LoadInferenceSettings())
	if pick == nil {
		return Credential{}, false
	}
	return *pick, true
}

func geminiADCPath() string {
	dir := os.Getenv("CLOUDSDK_CONFIG")
	if dir == "" {
		if runtime.GOOS == "windows" {
			dir = filepath.Join(os.Getenv("APPDATA"), "gcloud")
		} else {
			dir = filepath.Join(config.Home(), ".config", "gcloud")
		}
	}
	return filepath.Join(dir, geminiADCFileName)
}

func readableRegularFile(path string) bool {
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}

func planGemini(pick *Credential, apiUsageOn bool) (inferencePlan, error) {
	var p inferencePlan
	if !apiUsageOn {
		return p, InferenceRefusal("API usage is turned off, so Gemini cannot run on Vertex AI. Turn it on in Terminal settings > Inference.")
	}
	if pick == nil {
		return p, geminiCredentialNone()
	}
	auth := geminiAuthOf(*pick)
	switch auth {
	case VertexAuthADC:
		if !readableRegularFile(geminiADCPath()) {
			return p, InferenceRefusal("Gemini on Vertex AI needs Google Application Default Credentials. Run gcloud auth application-default login, then start the pane again.")
		}
	case VertexAuthServiceAccount:
		if pick.VertexCredentialsPath == "" || !readableRegularFile(pick.VertexCredentialsPath) {
			return p, InferenceRefusal("The service-account key file for Vertex AI is missing or not readable. Fix its path in Terminal settings > Inference.")
		}
	default:
		return p, InferenceRefusal("Gemini on Vertex AI does not support an API key. Use a service-account key file or gcloud login in Terminal settings > Inference.")
	}
	settings, err := buildGeminiSettings(GeminiCredentialModel(*pick))
	if err != nil {
		return p, err
	}
	p.set = []string{
		"GOOGLE_GENAI_USE_VERTEXAI=true",
		"GOOGLE_CLOUD_PROJECT=" + pick.VertexProjectID,
		"GOOGLE_CLOUD_LOCATION=" + geminiRegionOf(*pick),
		geminiSettingsEnv + "=" + settings.path,
		geminiDefaultsEnv + "=" + geminiSystemDefaultsPath(),
	}
	p.drop = append([]string(nil), geminiDropEnv...)
	if auth == VertexAuthServiceAccount {
		p.set = append(p.set, vertexCredentialsEnv+"="+pick.VertexCredentialsPath)
	} else {
		p.drop = append(p.drop, vertexCredentialsEnv)
	}
	p.gemini = settings
	return p, nil
}

var geminiSystemSettingsOS = func() string { return runtime.GOOS }

func geminiSystemSettingsDefault(goos string) string {
	switch goos {
	case "darwin":
		return "/Library/Application Support/GeminiCli/settings.json"
	case "windows":
		return `C:\ProgramData\gemini-cli\settings.json`
	}
	return "/etc/gemini-cli/settings.json"
}

func geminiSystemSettingsSource() string {
	if p := os.Getenv(geminiSettingsEnv); p != "" {
		return p
	}
	return geminiSystemSettingsDefault(geminiSystemSettingsOS())
}

func geminiSystemDefaultsPath() string {
	if p := os.Getenv(geminiDefaultsEnv); p != "" {
		return p
	}
	return filepath.Join(filepath.Dir(geminiSystemSettingsSource()), "system-defaults.json")
}

func stripJSONComments(in []byte) []byte {
	out := make([]byte, 0, len(in))
	inStr, esc := false, false
	for i := 0; i < len(in); i++ {
		c := in[i]
		switch {
		case inStr:
			out = append(out, c)
			switch {
			case esc:
				esc = false
			case c == '\\':
				esc = true
			case c == '"':
				inStr = false
			}
		case c == '"':
			inStr = true
			out = append(out, c)
		case c == '/' && i+1 < len(in) && in[i+1] == '/':
			for i < len(in) && in[i] != '\n' {
				i++
			}
			if i < len(in) {
				out = append(out, '\n')
			}
		case c == '/' && i+1 < len(in) && in[i+1] == '*':
			i += 2
			for i+1 < len(in) && !(in[i] == '*' && in[i+1] == '/') {
				i++
			}
			i++
			out = append(out, ' ')
		default:
			out = append(out, c)
		}
	}
	return out
}

func geminiRefuseSettings(why string) error {
	return InferenceRefusal("Gemini on Vertex AI cannot start: " + why)
}

func readGeminiSystemSettings(source string) (map[string]any, error) {
	raw, err := os.ReadFile(source)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]any{}, nil
	}
	if err != nil {
		return nil, geminiRefuseSettings("the Gemini CLI system settings file cannot be read.")
	}
	dec := json.NewDecoder(bytes.NewReader(stripJSONComments(raw)))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return nil, geminiRefuseSettings("the Gemini CLI system settings file is not valid JSON.")
	}
	if dec.More() {
		return nil, geminiRefuseSettings("the Gemini CLI system settings file is not valid JSON.")
	}
	obj, ok := doc.(map[string]any)
	if !ok {
		return nil, geminiRefuseSettings("the Gemini CLI system settings file is not a JSON object.")
	}
	return obj, nil
}

func geminiChildObject(parent map[string]any, key string) (map[string]any, bool) {
	cur, present := parent[key]
	if !present || cur == nil {
		m := map[string]any{}
		parent[key] = m
		return m, true
	}
	m, ok := cur.(map[string]any)
	return m, ok
}

func buildGeminiSettings(model string) (geminiSettingsFile, error) {
	source := geminiSystemSettingsSource()
	doc, err := readGeminiSystemSettings(source)
	if err != nil {
		return geminiSettingsFile{}, err
	}
	security, ok := geminiChildObject(doc, "security")
	if !ok {
		return geminiSettingsFile{}, geminiRefuseSettings("security in the Gemini CLI system settings is not an object.")
	}
	auth, ok := geminiChildObject(security, "auth")
	if !ok {
		return geminiSettingsFile{}, geminiRefuseSettings("security.auth in the Gemini CLI system settings is not an object.")
	}
	if enforced, set := auth["enforcedType"]; set && enforced != nil && enforced != geminiAuthType {
		return geminiSettingsFile{}, geminiRefuseSettings("the Gemini CLI system settings enforce another sign-in type, so Vertex AI cannot be used.")
	}
	auth["selectedType"] = geminiAuthType
	modelObj, ok := doc["model"].(map[string]any)
	if !ok {
		modelObj = map[string]any{}
		doc["model"] = modelObj
	}
	modelObj["name"] = model
	data, err := json.Marshal(doc)
	if err != nil {
		return geminiSettingsFile{}, geminiRefuseSettings("the Gemini CLI settings could not be built.")
	}
	data = append(data, '\n')
	sum := sha256.Sum256(data)
	path := config.Path("terminal", "gemini-vertex", "system-settings-"+hex.EncodeToString(sum[:])[:16]+".json")
	return geminiSettingsFile{path: path, data: data}, nil
}

func writeGeminiSettings(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, geminiSettingsDirPerm); err != nil {
		return err
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() || !ownedByCurrentUser(fi) {
		return errors.New("the Gemini settings directory is not a private directory")
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != geminiSettingsDirPerm {
		if err := os.Chmod(dir, geminiSettingsDirPerm); err != nil {
			return err
		}
	}
	if have, err := os.ReadFile(path); err == nil && bytes.Equal(have, data) {
		if st, err := os.Stat(path); err == nil && (runtime.GOOS == "windows" || st.Mode().Perm() == geminiSettingsFilePerm) {
			return nil
		}
	}
	return writeFileAtomic0600(path, data)
}

func (st inferenceState) sigForGemini() string {
	h := sha256.New()
	h.Write([]byte(geminiAgentID))
	fields := []string{"none", "", "", "", "", "", "none", geminiSystemDefaultsPath()}
	if c := st.gemini; c != nil {
		fields = []string{c.ID, c.VertexProjectID, geminiRegionOf(*c), geminiAuthOf(*c), c.VertexCredentialsPath, GeminiCredentialModel(*c), "none", geminiSystemDefaultsPath()}
		if s, err := buildGeminiSettings(fields[5]); err == nil {
			fields[6] = s.path
		}
	}
	for _, f := range fields {
		h.Write([]byte{0})
		h.Write([]byte(f))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func rawHasStaleVertexModel(raw []byte) bool {
	var f struct {
		VertexModel string `json:"vertex_model"`
		Credentials []struct {
			Kind        string `json:"kind"`
			VertexModel string `json:"vertex_model"`
		} `json:"credentials"`
	}
	if json.Unmarshal(raw, &f) != nil {
		return false
	}
	if f.VertexModel != "" && !ValidVertexModel(f.VertexModel) {
		return true
	}
	for _, c := range f.Credentials {
		if c.Kind == CredKindVertex && c.VertexModel != "" && !ValidVertexModel(c.VertexModel) {
			return true
		}
	}
	return false
}

func migrateVertexModelsToGemini(s *InferenceSettings, raw []byte) bool {
	changed := rawHasStaleVertexModel(raw)
	for i := range s.Credentials {
		c := &s.Credentials[i]
		if c.Kind != CredKindVertex {
			continue
		}
		if !ValidVertexModel(c.VertexModel) && (changed || c.VertexModel != "") {
			c.VertexModel = DefaultVertexModel
			changed = true
		}
	}
	return changed
}
