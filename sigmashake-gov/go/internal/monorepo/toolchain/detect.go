package toolchain

import "context"

const (
	StatusOK         = "ok"
	StatusMissing    = "missing"
	StatusOutdated   = "outdated"
	StatusUnreadable = "unreadable"
)

type ToolStatus struct { //goperf:ignore GP001 wire key order
	ID       string `json:"id"`
	Required bool   `json:"required"`
	Found    string `json:"found"`
	Path     string `json:"path,omitempty"`
	OnPath   bool   `json:"onPath"`
	Minimum  string `json:"minimum"`
	Status   string `json:"status"`
	Shadowed string `json:"shadowed,omitempty"`
}

type ServiceStatus struct {
	Tool    string `json:"tool"`
	URL     string `json:"url"`
	Healthy bool   `json:"healthy"`
}

func (s ToolStatus) OK() bool { return !s.Required || s.Status == StatusOK }

func (e *Env) detect(ctx context.Context, t Tool, required bool) ToolStatus {
	st := ToolStatus{ID: t.ID, Required: required, Minimum: t.Min, Status: StatusMissing}
	var path string
	var onPath, ok bool
	if t.ID == "ssg" {
		if exe, err := e.Exe(); err == nil && exe != "" {
			path, onPath, ok = exe, true, true
		}
	}
	if !ok {
		path, onPath, ok = e.resolve(t.Bin)
	}
	if !ok {
		return st
	}
	return e.probeAt(ctx, t, path, onPath, required)
}

func (e *Env) probeAt(ctx context.Context, t Tool, path string, onPath, required bool) ToolStatus {
	st := ToolStatus{ID: t.ID, Required: required, Minimum: t.Min, Status: StatusMissing}
	st.Path, st.OnPath = path, onPath
	if t.VersionArgs == nil {
		st.Found, st.Status = "installed", StatusOK
		return st
	}
	pctx, cancel := context.WithTimeout(ctx, e.ProbeTimeout)
	defer cancel()
	out, err := e.Runner.Run(pctx, append([]string{path}, t.VersionArgs...))
	v, parsed := parseVersion(out)
	if err != nil || !parsed {
		if t.Min == "" {
			st.Found, st.Status = "installed", StatusOK
		} else {
			st.Found, st.Status = "unknown", StatusUnreadable
		}
		return st
	}
	st.Found = versionRe.FindString(out)
	st.Status = StatusOK
	if t.Min != "" {
		if min, ok := parseMinimum(t.Min); ok && v.less(min) {
			st.Status = StatusOutdated
		}
	}
	return st
}
