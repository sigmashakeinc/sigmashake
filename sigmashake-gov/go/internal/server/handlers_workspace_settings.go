package server

import (
	"encoding/json"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

func (r *Router) registerWorkspaceSettings() {
	r.mux.HandleFunc("GET /api/json/workspace/settings", r.handleGetWorkspaceSettings)
	r.mux.HandleFunc("PUT /api/json/workspace/settings", r.handlePutWorkspaceSettings)
}

type wssetSettings struct {
	SettingsVersion           int               `json:"settingsVersion"`
	Mode                      string            `json:"mode"`
	Onboarded                 bool              `json:"onboarded"`
	FleetOrgSlug              string            `json:"fleetOrgSlug"`
	LineOverrides             map[string]string `json:"lineOverrides"`
	DismissedSsgUpdateVersion string            `json:"dismissedSsgUpdateVersion"`
	UpdatedAt                 int64             `json:"updatedAt"`
}

func wssetDefaults() wssetSettings {
	return wssetSettings{
		SettingsVersion:           1,
		Mode:                      "stack",
		Onboarded:                 false,
		FleetOrgSlug:              "",
		LineOverrides:             map[string]string{},
		DismissedSsgUpdateVersion: "",
		UpdatedAt:                 0,
	}
}

func wssetSettingsPath() string { return config.Path("workspace.json") }

var wssetSlugRE = lazyRe(`^[a-z0-9][a-z0-9-]{0,63}$`)

var wssetFleetSlugRE = lazyRe(`^[a-z0-9-]{2,40}$`)

func wssetIsValidMode(v string) bool {
	return v == "stack" || v == "services" || v == "hybrid"
}

func wssetIsProjectLine(v string) bool {
	return v == "production" || v == "non-production"
}

func wssetIsValidFleetSlug(v string) bool {
	return v == "" || wssetFleetSlugRE().MatchString(v)
}

func wssetIsValidDismissedVersion(v string) bool {
	return v == "" || ssgRollbackTargetRe().MatchString(v)
}

func wssetNormalizeLineOverrides(raw any) map[string]string {
	out := map[string]string{}
	obj, ok := raw.(map[string]any)
	if !ok {
		return out
	}
	for slug, lineRaw := range obj {
		line, isStr := lineRaw.(string)
		if !isStr {
			continue
		}
		if wssetSlugRE().MatchString(slug) && wssetIsProjectLine(line) {
			out[slug] = line
		}
	}
	return out
}

func wssetNormalizeWithBase(raw any, base, def wssetSettings) wssetSettings {
	obj, ok := raw.(map[string]any)
	if !ok || obj == nil {
		return base
	}

	out := wssetSettings{SettingsVersion: 1}

	out.Mode = wssetPick(obj, "mode", base.Mode, def.Mode, wssetValidMode)

	out.Onboarded = wssetPick(obj, "onboarded", base.Onboarded, def.Onboarded, wssetValidBool)

	out.FleetOrgSlug = wssetPick(obj, "fleetOrgSlug", base.FleetOrgSlug, def.FleetOrgSlug, wssetValidFleetSlug)

	if v, present := obj["lineOverrides"]; present {
		out.LineOverrides = wssetNormalizeLineOverrides(v)
	} else {
		out.LineOverrides = base.LineOverrides
	}

	out.DismissedSsgUpdateVersion = wssetPick(obj, "dismissedSsgUpdateVersion",
		base.DismissedSsgUpdateVersion, def.DismissedSsgUpdateVersion, wssetValidDismissedVersion)

	out.UpdatedAt = wssetPick(obj, "updatedAt", base.UpdatedAt, def.UpdatedAt, wssetValidUpdatedAt)

	return out
}

func wssetPick[T any](obj map[string]any, key string, base, def T, valid func(any) (T, bool)) T {
	v, present := obj[key]
	if !present {
		return base
	}
	if val, ok := valid(v); ok {
		return val
	}
	return def
}

func wssetValidMode(v any) (string, bool) {
	mode, isStr := v.(string)
	return mode, isStr && wssetIsValidMode(mode)
}

func wssetValidBool(v any) (bool, bool) {
	b, isBool := v.(bool)
	return b, isBool
}

func wssetValidFleetSlug(v any) (string, bool) {
	slug, isStr := v.(string)
	return slug, isStr && wssetIsValidFleetSlug(slug)
}

func wssetValidDismissedVersion(v any) (string, bool) {
	s, isStr := v.(string)
	return s, isStr && wssetIsValidDismissedVersion(s)
}

func wssetValidUpdatedAt(v any) (int64, bool) {
	n, isNum := v.(float64)
	if !isNum || math.IsNaN(n) || math.IsInf(n, 0) {
		return 0, false
	}
	return int64(n), true
}

func wssetNormalize(raw any) wssetSettings {
	def := wssetDefaults()
	return wssetNormalizeWithBase(raw, def, def)
}

func wssetReadSettings() wssetSettings {
	path := wssetSettingsPath()
	data, err := os.ReadFile(path)
	if err != nil {
		return wssetDefaults()
	}
	var raw any
	if json.Unmarshal(data, &raw) != nil {
		return wssetDefaults()
	}
	return wssetNormalize(raw)
}

func wssetWriteSettings(s wssetSettings) error {
	path := wssetSettingsPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

func (r *Router) handleGetWorkspaceSettings(w http.ResponseWriter, _ *http.Request) {
	settings := wssetReadSettings()
	writeJSON(w, http.StatusOK, map[string]any{"settings": settings})
}

func (r *Router) handlePutWorkspaceSettings(w http.ResponseWriter, req *http.Request) {
	var raw any
	if err := readJSONBody(req, &raw); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	prev := wssetReadSettings()
	next := wssetNormalizeWithBase(raw, prev, wssetDefaults())
	next.UpdatedAt = time.Now().UnixMilli()

	if err := wssetWriteSettings(next); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"settings": next})
}
