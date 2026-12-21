package terminal

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"
)

const credentialSchema = 2

const (
	credLabelAnthropicDefault = "Anthropic API key"
	credLabelVertexDefault    = "Vertex AI"
)

var credIDGen = func() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return "cred_" + hex.EncodeToString(b[:])
}

func (c Credential) Ready() bool {
	switch c.Kind {
	case CredKindAnthropic:
		return c.APIKey != ""
	case CredKindVertex:
		return vertexInferenceReady(c.vertexSettings())
	}
	return false
}

func (c Credential) UnsupportedAuth() bool {
	return c.Kind == CredKindVertex && c.VertexAuth == VertexAuthAPIKey
}

func (c Credential) vertexSettings() InferenceSettings {
	return InferenceSettings{
		APIBackend: APIBackendVertex, VertexProjectID: c.VertexProjectID, VertexRegion: c.VertexRegion,
		VertexAuth: c.VertexAuth, VertexCredentialsPath: c.VertexCredentialsPath, VertexModel: c.VertexModel,
		VertexAPIKey: c.VertexAPIKey,
	}
}

func (c Credential) budgetSettings() InferenceSettings {
	return InferenceSettings{AdminKey: c.AdminKey, BudgetMonthlyMicros: c.BudgetMonthlyMicros}
}

func vertexLabel(project string) string {
	if project == "" {
		return credLabelVertexDefault
	}
	return credLabelVertexDefault + " " + project
}

func (s InferenceSettings) vertexFieldsSet() bool {
	return s.VertexProjectID != "" || s.VertexRegion != "" || s.VertexAuth != "" || s.VertexCredentialsPath != "" || s.VertexModel != "" || s.VertexAPIKey != ""
}

func (s InferenceSettings) anthropicFieldsSet() bool {
	return s.APIKey != "" || s.AdminKey != "" || s.BudgetMonthlyMicros > 0
}

func migrateLegacy(s InferenceSettings) []Credential {
	var a, v *Credential
	if s.anthropicFieldsSet() {
		a = &Credential{
			ID: CredIDLegacyAnthropic, Kind: CredKindAnthropic, Label: credLabelAnthropicDefault, Enabled: true,
			APIKey: s.APIKey, AdminKey: s.AdminKey, BudgetMonthlyMicros: s.BudgetMonthlyMicros,
		}
	}
	if s.UsesVertex() || s.vertexFieldsSet() {
		v = &Credential{
			ID: CredIDLegacyVertex, Kind: CredKindVertex, Label: vertexLabel(s.VertexProjectID), Enabled: true,
			VertexProjectID: s.VertexProjectID, VertexRegion: s.VertexRegion, VertexAuth: s.VertexAuth,
			VertexCredentialsPath: s.VertexCredentialsPath, VertexModel: s.VertexModel, VertexAPIKey: s.VertexAPIKey,
		}
	}
	var out []Credential
	first, second := a, v
	if s.UsesVertex() {
		first, second = v, a
	}
	if first != nil {
		out = append(out, *first)
	}
	if second != nil {
		second.Enabled = false
		second.LegacyShared = second.Kind == CredKindAnthropic && second.APIKey != ""
		out = append(out, *second)
	}
	return out
}

func (s InferenceSettings) effectiveCredentials() []Credential {
	if len(s.Credentials) > 0 {
		return s.Credentials
	}
	return migrateLegacy(s)
}

func (s *InferenceSettings) deriveLegacy() {
	var a, v *Credential
	backend := ""
	for i := range s.Credentials {
		c := &s.Credentials[i]
		switch {
		case c.Kind == CredKindAnthropic && a == nil:
			a = c
		case c.Kind == CredKindVertex && v == nil:
			v = c
		}
		if backend == "" && c.Enabled {
			backend = c.Kind
		}
	}
	s.APIKey, s.AdminKey, s.BudgetMonthlyMicros = "", "", 0
	s.VertexProjectID, s.VertexRegion, s.VertexAuth, s.VertexCredentialsPath, s.VertexModel, s.VertexAPIKey = "", "", "", "", "", ""
	if a != nil {
		s.APIKey, s.AdminKey, s.BudgetMonthlyMicros = a.APIKey, a.AdminKey, a.BudgetMonthlyMicros
	}
	if v != nil {
		s.VertexProjectID, s.VertexRegion, s.VertexAuth = v.VertexProjectID, v.VertexRegion, v.VertexAuth
		s.VertexCredentialsPath, s.VertexModel, s.VertexAPIKey = v.VertexCredentialsPath, v.VertexModel, v.VertexAPIKey
	}
	s.APIBackend = backend
}

func normalizeCredential(c Credential) (Credential, bool) {
	if c.Kind != CredKindAnthropic && c.Kind != CredKindVertex {
		return c, false
	}
	label, err := cleanCredLabel(c.Label)
	if err != nil {
		label = credLabelAnthropicDefault
		if c.Kind == CredKindVertex {
			label = vertexLabel(c.VertexProjectID)
		}
	}
	c.Label = label
	if c.Kind == CredKindVertex {
		c.APIKey, c.AdminKey, c.BudgetMonthlyMicros, c.LegacyShared = "", "", 0, false
		n := c.vertexSettings().normalizeVertex()
		c.VertexProjectID, c.VertexRegion, c.VertexAuth, c.VertexCredentialsPath, c.VertexModel = n.VertexProjectID, n.VertexRegion, n.VertexAuth, n.VertexCredentialsPath, n.VertexModel
		return c, true
	}
	c.VertexProjectID, c.VertexRegion, c.VertexAuth, c.VertexCredentialsPath, c.VertexModel, c.VertexAPIKey = "", "", "", "", "", ""
	if badBudget(&c.BudgetMonthlyMicros) {
		c.BudgetMonthlyMicros = 0
	}
	return c, true
}

func (f inferenceFile) decodeCredentials() []Credential {
	seen := map[string]bool{}
	var out []Credential
	for _, cf := range f.Credentials {
		c, ok := normalizeCredential(cf.credential())
		if !ok || c.ID == "" || seen[c.ID] || len(out) >= MaxCredentials {
			continue
		}
		seen[c.ID] = true
		out = append(out, c)
	}
	return out
}

func settingsFromLegacyFile(f inferenceFile) InferenceSettings {
	s := InferenceSettings{Provider: f.Provider, APIKey: f.key(), APIUsage: f.APIUsage, APIFallback: f.APIFallback, AdminKey: f.adminKey(), BudgetMonthlyMicros: f.BudgetMonthlyMicros}
	s.APIBackend, s.VertexProjectID, s.VertexRegion, s.VertexAuth = f.APIBackend, f.VertexProjectID, f.VertexRegion, f.VertexAuth
	s.VertexCredentialsPath, s.VertexAPIKey, s.VertexModel = f.VertexCredentialsPath, f.vertexKey(), f.VertexModel
	return s.normalizeVertex()
}

func (f inferenceFile) isV2() bool { return f.Schema >= credentialSchema || len(f.Credentials) > 0 }

func backupLegacyFileLocked(p string) {
	bak := p + ".v1.bak"
	if _, err := os.Stat(bak); err == nil {
		return
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return
	}
	var f inferenceFile
	if json.Unmarshal(raw, &f) != nil || f.isV2() {
		return
	}
	if f.needsSealing() {
		sealed, err := encodeLegacyInferenceFile(settingsFromLegacyFile(f))
		if err != nil {
			return
		}
		raw = sealed
	}
	_ = writeFileAtomic0600(bak, raw)
}

func cleanCredLabel(l string) (string, error) {
	l = strings.TrimSpace(l)
	if n := utf8.RuneCountInString(l); n < 1 || n > CredLabelMax {
		return "", ErrCredBadLabel
	}
	for _, r := range l {
		if unicode.IsControl(r) {
			return "", ErrCredBadLabel
		}
	}
	return l, nil
}

func (s InferenceSettings) credIndex(id string) int {
	for i, c := range s.Credentials {
		if c.ID == id {
			return i
		}
	}
	return -1
}

func (s InferenceSettings) firstIndex(kind string) int {
	for i, c := range s.Credentials {
		if c.Kind == kind {
			return i
		}
	}
	return -1
}

func (s InferenceSettings) newCredID() string {
	for {
		id := credIDGen()
		if s.credIndex(id) < 0 {
			return id
		}
	}
}

func (s InferenceSettings) keyHeldElsewhere(key, exceptID string) bool {
	if key == "" {
		return false
	}
	for _, c := range s.Credentials {
		if c.Kind == CredKindAnthropic && c.ID != exceptID && c.APIKey == key {
			return true
		}
	}
	return false
}

func validateAnthropicFields(key, admin string, budget int64) error {
	if key != "" && !ValidInferenceAPIKey(key) {
		return ErrBadAPIKey
	}
	if badSecret(&admin, ValidInferenceAdminKey) {
		return ErrBadAdminKey
	}
	if badBudget(&budget) {
		return ErrBadBudget
	}
	return nil
}

func validateVertexFields(c Credential, authChanged bool) error {
	checks := []struct {
		val   string
		valid func(string) bool
		err   error
	}{
		{c.VertexRegion, ValidVertexRegion, ErrBadVertexRegion},
		{c.VertexCredentialsPath, ValidVertexCredentialsPath, ErrBadVertexCredentialsPath},
		{c.VertexModel, ValidVertexModel, ErrBadVertexModel},
	}
	if !ValidVertexProject(c.VertexProjectID) {
		return ErrBadVertexProject
	}
	for _, ck := range checks {
		if ck.val != "" && !ck.valid(ck.val) {
			return ck.err
		}
	}
	switch {
	case c.VertexAuth == "":
	case !ValidVertexAuth(c.VertexAuth):
		return ErrBadVertexAuth
	case c.VertexAuth == VertexAuthAPIKey && authChanged:
		return ErrCredVertexAPIKey
	}
	return nil
}

func mutateCredentials(fn func(s *InferenceSettings) (Credential, error)) (Credential, error) {
	inferenceMu.Lock()
	defer inferenceMu.Unlock()
	s := loadInferenceLocked()
	c, err := fn(&s)
	if err != nil {
		return Credential{}, err
	}
	s.deriveLegacy()
	if err := writeInferenceLocked(s); err != nil {
		return Credential{}, err
	}
	return c, nil
}

func AddCredential(in CredentialInput) (Credential, error) {
	return mutateCredentials(func(s *InferenceSettings) (Credential, error) {
		c := Credential{Kind: in.Kind, Enabled: in.Enabled == nil || *in.Enabled}
		if in.Kind != CredKindAnthropic && in.Kind != CredKindVertex {
			return c, ErrCredBadKind
		}
		label, err := cleanCredLabel(in.Label)
		if err != nil {
			return c, err
		}
		c.Label = label
		if in.Kind == CredKindAnthropic {
			c.APIKey, c.AdminKey, c.BudgetMonthlyMicros = in.APIKey, in.AdminKey, in.BudgetMonthlyMicros
			if c.APIKey == "" {
				return c, ErrBadAPIKey
			}
			if err := validateAnthropicFields(c.APIKey, c.AdminKey, c.BudgetMonthlyMicros); err != nil {
				return c, err
			}
			if s.keyHeldElsewhere(c.APIKey, "") {
				return c, ErrCredDuplicateKey
			}
		} else {
			c.VertexProjectID, c.VertexRegion, c.VertexAuth = in.VertexProjectID, in.VertexRegion, in.VertexAuth
			c.VertexCredentialsPath, c.VertexModel = in.VertexCredentialsPath, in.VertexModel
			if err := validateVertexFields(c, true); err != nil {
				return c, err
			}
		}
		if len(s.Credentials) >= MaxCredentials {
			return c, ErrCredLimit
		}
		c.ID = s.newCredID()
		s.Credentials = append(s.Credentials, c)
		return c, nil
	})
}

func (p CredentialPatch) touchesAnthropic() bool {
	return p.APIKey != nil || p.AdminKey != nil || p.BudgetMonthlyMicros != nil
}

func (p CredentialPatch) touchesVertex() bool {
	return p.VertexProjectID != nil || p.VertexRegion != nil || p.VertexAuth != nil || p.VertexCredentialsPath != nil || p.VertexModel != nil
}

func (p CredentialPatch) applyTo(c *Credential) {
	setStr := func(dst *string, v *string) {
		if v != nil {
			*dst = *v
		}
	}
	setStr(&c.APIKey, p.APIKey)
	setStr(&c.AdminKey, p.AdminKey)
	setStr(&c.VertexProjectID, p.VertexProjectID)
	setStr(&c.VertexRegion, p.VertexRegion)
	setStr(&c.VertexAuth, p.VertexAuth)
	setStr(&c.VertexCredentialsPath, p.VertexCredentialsPath)
	setStr(&c.VertexModel, p.VertexModel)
	if p.BudgetMonthlyMicros != nil {
		c.BudgetMonthlyMicros = *p.BudgetMonthlyMicros
	}
	if p.Enabled != nil {
		c.Enabled, c.LegacyShared = *p.Enabled, false
	}
}

func PatchCredential(id string, p CredentialPatch) (Credential, error) {
	return mutateCredentials(func(s *InferenceSettings) (Credential, error) {
		i := s.credIndex(id)
		if i < 0 {
			return Credential{}, ErrCredNotFound
		}
		c := s.Credentials[i]
		if (c.Kind == CredKindAnthropic && p.touchesVertex()) || (c.Kind == CredKindVertex && p.touchesAnthropic()) {
			return c, ErrCredBadKind
		}
		prevAuth := c.VertexAuth
		p.applyTo(&c)
		if p.Label != nil {
			label, err := cleanCredLabel(*p.Label)
			if err != nil {
				return c, err
			}
			c.Label = label
		}
		if c.Kind == CredKindAnthropic {
			if err := validateAnthropicFields(c.APIKey, c.AdminKey, c.BudgetMonthlyMicros); err != nil {
				return c, err
			}
			if p.APIKey != nil && s.keyHeldElsewhere(c.APIKey, c.ID) {
				return c, ErrCredDuplicateKey
			}
		} else if err := validateVertexFields(c, c.VertexAuth != prevAuth); err != nil {
			return c, err
		}
		s.Credentials[i] = c
		return c, nil
	})
}

func DeleteCredential(id string) error {
	_, err := mutateCredentials(func(s *InferenceSettings) (Credential, error) {
		i := s.credIndex(id)
		if i < 0 {
			return Credential{}, ErrCredNotFound
		}
		s.Credentials = append(append([]Credential(nil), s.Credentials[:i]...), s.Credentials[i+1:]...)
		return Credential{}, nil
	})
	return err
}

func ReorderCredentials(ids []string) error {
	_, err := mutateCredentials(func(s *InferenceSettings) (Credential, error) {
		if len(ids) != len(s.Credentials) {
			return Credential{}, ErrCredOrder
		}
		next := make([]Credential, 0, len(ids))
		used := map[string]bool{}
		for _, id := range ids {
			i := s.credIndex(id)
			if i < 0 || used[id] {
				return Credential{}, ErrCredOrder
			}
			used[id] = true
			next = append(next, s.Credentials[i])
		}
		s.Credentials = next
		return Credential{}, nil
	})
	return err
}

func ListCredentials() []Credential {
	return append([]Credential(nil), LoadInferenceSettings().Credentials...)
}

func (u InferenceUpdate) touchesAnthropic() bool {
	return u.APIKey != nil || u.AdminKey != nil || u.BudgetMonthlyMicros != nil
}

func (u InferenceUpdate) touchesVertex() bool {
	return u.VertexProjectID != nil || u.VertexRegion != nil || u.VertexAuth != nil || u.VertexCredentialsPath != nil || u.VertexAPIKey != nil || u.VertexModel != nil
}

func (s *InferenceSettings) legacyID(want string) string {
	if s.credIndex(want) < 0 {
		return want
	}
	return s.newCredID()
}

func (s *InferenceSettings) insertCred(c Credential, front bool) error {
	if len(s.Credentials) >= MaxCredentials {
		return ErrCredLimit
	}
	if front {
		s.Credentials = append([]Credential{c}, s.Credentials...)
		return nil
	}
	s.Credentials = append(s.Credentials, c)
	return nil
}

func (s *InferenceSettings) removeCred(i int) {
	s.Credentials = append(append([]Credential(nil), s.Credentials[:i]...), s.Credentials[i+1:]...)
}

func (s *InferenceSettings) foldAnthropic(backend string) error {
	i := s.firstIndex(CredKindAnthropic)
	if !s.anthropicFieldsSet() {
		if i >= 0 {
			s.removeCred(i)
		}
		return nil
	}
	if i >= 0 {
		c := &s.Credentials[i]
		c.APIKey, c.AdminKey, c.BudgetMonthlyMicros = s.APIKey, s.AdminKey, s.BudgetMonthlyMicros
		return nil
	}
	onTop := backend != APIBackendVertex
	c := Credential{
		ID: s.legacyID(CredIDLegacyAnthropic), Kind: CredKindAnthropic, Label: credLabelAnthropicDefault, Enabled: onTop,
		LegacyShared: !onTop && s.APIKey != "", APIKey: s.APIKey, AdminKey: s.AdminKey, BudgetMonthlyMicros: s.BudgetMonthlyMicros,
	}
	return s.insertCred(c, onTop)
}

func (s *InferenceSettings) foldVertex(backend string) error {
	i := s.firstIndex(CredKindVertex)
	onTop := backend == APIBackendVertex
	if !s.vertexFieldsSet() && !onTop {
		if i >= 0 {
			s.removeCred(i)
		}
		return nil
	}
	if i >= 0 {
		c := &s.Credentials[i]
		c.VertexProjectID, c.VertexRegion, c.VertexAuth = s.VertexProjectID, s.VertexRegion, s.VertexAuth
		c.VertexCredentialsPath, c.VertexModel, c.VertexAPIKey = s.VertexCredentialsPath, s.VertexModel, s.VertexAPIKey
		return nil
	}
	c := Credential{
		ID: s.legacyID(CredIDLegacyVertex), Kind: CredKindVertex, Label: vertexLabel(s.VertexProjectID), Enabled: onTop,
		VertexProjectID: s.VertexProjectID, VertexRegion: s.VertexRegion, VertexAuth: s.VertexAuth,
		VertexCredentialsPath: s.VertexCredentialsPath, VertexModel: s.VertexModel, VertexAPIKey: s.VertexAPIKey,
	}
	return s.insertCred(c, onTop)
}

func (s *InferenceSettings) enforceBackend(backend string) error {
	kind, other := CredKindAnthropic, CredKindVertex
	if backend == APIBackendVertex {
		kind, other = CredKindVertex, CredKindAnthropic
	}
	i := s.firstIndex(kind)
	if i < 0 {
		c := Credential{ID: s.legacyID("cred_legacy_" + kind), Kind: kind, Label: credLabelAnthropicDefault, Enabled: true}
		if kind == CredKindVertex {
			c.Label = credLabelVertexDefault
		}
		if err := s.insertCred(c, true); err != nil {
			return err
		}
		i = 0
	}
	c := s.Credentials[i]
	c.Enabled, c.LegacyShared = true, false
	rest := append(append([]Credential(nil), s.Credentials[:i]...), s.Credentials[i+1:]...)
	s.Credentials = append([]Credential{c}, rest...)
	if j := s.firstIndex(other); j >= 0 {
		o := &s.Credentials[j]
		o.Enabled = false
		o.LegacyShared = o.Kind == CredKindAnthropic && o.APIKey != ""
	}
	return nil
}

func (s *InferenceSettings) foldLegacyUpdate(u InferenceUpdate, prevBackend string) error {
	s.Credentials = append([]Credential(nil), s.Credentials...)
	backend := prevBackend
	if u.APIBackend != nil {
		backend = *u.APIBackend
	}
	if u.touchesAnthropic() {
		if err := s.foldAnthropic(backend); err != nil {
			return err
		}
	}
	if u.touchesVertex() {
		if err := s.foldVertex(backend); err != nil {
			return err
		}
	}
	if u.APIBackend != nil {
		if err := s.enforceBackend(backend); err != nil {
			return err
		}
	}
	s.deriveLegacy()
	return nil
}
