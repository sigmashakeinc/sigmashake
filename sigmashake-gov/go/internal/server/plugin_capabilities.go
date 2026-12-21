package server

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

type pluginsCapabilities struct {
	API     []string `json:"api,omitempty"`
	Connect []string `json:"connect,omitempty"`
}

var pluginCapabilityCatalog = []string{
	"GET /api/agent-threads",
	"GET /api/chatbridge/events",
	"GET /api/chatbridge/mirror",
	"GET /api/chatbridge/needs-input",
	"GET /api/chatbridge/state",
	"GET /api/events",
	"GET /api/json/adapters",
	"GET /api/json/agent-os/activity",
	"GET /api/json/approvals",
	"GET /api/json/audit/top-blocks",
	"GET /api/json/audit/top-rules",
	"GET /api/json/blocked",
	"GET /api/json/daemon-status",
	"GET /api/json/hub",
	"GET /api/json/hub/installed",
	"GET /api/json/limits",
	"GET /api/json/monorepo/graph",
	"GET /api/json/notifications/config",
	"GET /api/json/observability",
	"GET /api/json/pending",
	"GET /api/json/plugins",
	"GET /api/json/plugins/manifest",
	"GET /api/json/rule-explain",
	"GET /api/json/rules",
	"GET /api/json/rules-performance",
	"GET /api/json/sessions/detail",
	"GET /api/json/sessions/list",
	"GET /api/rules/dictate/templates",
	"GET /api/state/activity",
	"GET /api/state/activity-tail",
	"GET /api/state/runtime",
	"POST /api/json/eval-dry-run",
	"POST /api/rules/dictate",
	"POST /api/rules/dictate/save",
	"POST /api/rules/dictate/voice",
}

var pluginCapabilityCatalogSet = func() map[string]struct{} {
	set := make(map[string]struct{}, len(pluginCapabilityCatalog))
	for _, entry := range pluginCapabilityCatalog {
		_, path, ok := pluginCapabilitySplit(entry)
		if !ok || isProcessExecutionPath(path) {
			continue
		}
		set[entry] = struct{}{}
	}
	return set
}()

func pluginCapabilitySplit(entry string) (method, path string, ok bool) {
	method, path, found := strings.Cut(entry, " ")
	if !found || method == "" || path == "" {
		return "", "", false
	}
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete:
	default:
		return "", "", false
	}
	if !strings.HasPrefix(path, "/api/") || strings.ContainsAny(path, " ?#*\\") {
		return "", "", false
	}
	for _, segment := range strings.Split(path, "/") {
		if segment == "." || segment == ".." {
			return "", "", false
		}
	}
	return method, path, true
}

func pluginCapabilityAllowed(entry string) bool {
	_, ok := pluginCapabilityCatalogSet[entry]
	return ok
}

var pluginConnectHostRE = lazyRe(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)

func pluginConnectOriginOK(origin string) bool {
	if !pluginConnectTextOK(origin) {
		return false
	}
	parsed, err := url.Parse(origin)
	if err != nil || !pluginConnectURLPlain(parsed) {
		return false
	}
	host := parsed.Hostname()
	port := parsed.Port()
	if host == "" || host != strings.ToLower(host) {
		return false
	}
	if !pluginConnectPortOK(port) {
		return false
	}
	if !pluginConnectSchemeHostOK(parsed.Scheme, host) {
		return false
	}
	canonical := parsed.Scheme + "://" + host
	if port != "" {
		canonical += ":" + port
	}
	return canonical == origin
}

func pluginConnectTextOK(origin string) bool {
	if origin == "" || len(origin) > 253 || strings.ContainsAny(origin, "*, \t\r\n'\"\\") {
		return false
	}
	for _, char := range origin {
		if char <= 0x20 || char == 0x7f {
			return false
		}
	}
	return true
}

func pluginConnectURLPlain(parsed *url.URL) bool {
	return parsed.Opaque == "" && parsed.User == nil &&
		parsed.Path == "" && parsed.RawQuery == "" && parsed.Fragment == "" &&
		!parsed.ForceQuery
}

func pluginConnectPortOK(port string) bool {
	if port == "" {
		return true
	}
	n, perr := strconv.Atoi(port)
	return perr == nil && n >= 1 && n <= 65535
}

func pluginConnectSchemeHostOK(scheme, host string) bool {
	switch scheme {
	case "https":
		return pluginConnectHostRE().MatchString(host)
	case "http":
		return host == "127.0.0.1" || host == "localhost"
	}
	return false
}

func pluginGrantIdentity(install pluginsInstallRecord) string {
	hash := install.ContentHash
	if len(hash) != 64 {
		return ""
	}
	for i := 0; i < len(hash); i++ {
		c := hash[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return ""
		}
	}
	return hash
}

func pluginRequestedCapabilities(manifest pluginsManifest) (api, connect []string) {
	if manifest.Capabilities == nil {
		return nil, nil
	}
	for _, entry := range manifest.Capabilities.API {
		if pluginCapabilityAllowed(entry) && !capsHas(api, entry) {
			api = append(api, entry)
		}
	}
	for _, origin := range manifest.Capabilities.Connect {
		if pluginConnectOriginOK(origin) && !capsHas(connect, origin) {
			connect = append(connect, origin)
		}
	}
	return api, connect
}

func pluginEffectiveGrants(loaded pluginsLoaded) (api, connect []string) {
	granted := loaded.install.GrantedCapabilities
	if granted == nil || !loaded.install.Enabled {
		return nil, nil
	}
	identity := pluginGrantIdentity(loaded.install)
	if identity == "" || loaded.install.GrantedForContentHash != identity {
		return nil, nil
	}
	requestedAPI, requestedConnect := pluginRequestedCapabilities(loaded.manifest)
	return capsIntersect(granted.API, requestedAPI), capsIntersect(granted.Connect, requestedConnect)
}

func capsIntersect(granted, requested []string) []string {
	var out []string
	for _, entry := range granted {
		if capsHas(requested, entry) && !capsHas(out, entry) {
			out = append(out, entry)
		}
	}
	return out
}

func pluginGrantsForID(id string) (api, connect []string) {
	if !pluginsPackIDRE().MatchString(id) {
		return nil, nil
	}
	loaded, loadErr := pluginsLoadOne(pluginsRoot(), id)
	if loadErr != "" {
		return nil, nil
	}
	return pluginEffectiveGrants(loaded)
}

func pluginGrantAllows(granted []string, method, path string) bool {
	if isProcessExecutionPath(path) {
		return false
	}
	entry := method + " " + path
	if !pluginCapabilityAllowed(entry) {
		return false
	}
	return capsHas(granted, entry)
}

func pluginGrantAllowsAPI(id, method, path string) bool {
	if isProcessExecutionPath(path) {
		return false
	}
	if !pluginCapabilityAllowed(method + " " + path) {
		return false
	}
	api, _ := pluginGrantsForID(id)
	return pluginGrantAllows(api, method, path)
}

func pluginGrantedConnectOrigins(id string) []string {
	_, connect := pluginGrantsForID(id)
	out := make([]string, 0, len(connect))
	for _, origin := range connect {
		if pluginConnectOriginOK(origin) {
			out = append(out, origin)
		}
	}
	return out
}

func capsHas(list []string, want string) bool {
	for _, entry := range list {
		if entry == want {
			return true
		}
	}
	return false
}

func capsJSONList(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}
