package threatintel

import "strings"

var tier0Hosts = map[string]struct{}{
	"api.anthropic.com":                 {},
	"statsig.anthropic.com":             {},
	"anthropic.com":                     {},
	"claude.ai":                         {},
	"api.openai.com":                    {},
	"openai.com":                        {},
	"chatgpt.com":                       {},
	"api.cursor.sh":                     {},
	"cursor.sh":                         {},
	"cursor.com":                        {},
	"generativelanguage.googleapis.com": {},
	"api.groq.com":                      {},
	"api.mistral.ai":                    {},
	"api.x.ai":                          {},

	"github.com":                    {},
	"api.github.com":                {},
	"raw.githubusercontent.com":     {},
	"objects.githubusercontent.com": {},
	"codeload.github.com":           {},
	"ghcr.io":                       {},
	"gist.github.com":               {},
	"gitlab.com":                    {},
	"bitbucket.org":                 {},

	"registry.npmjs.org":     {},
	"npmjs.org":              {},
	"npmjs.com":              {},
	"pypi.org":               {},
	"files.pythonhosted.org": {},
	"crates.io":              {},
	"static.crates.io":       {},
	"index.crates.io":        {},
	"rubygems.org":           {},
	"proxy.golang.org":       {},
	"sum.golang.org":         {},
	"goproxy.io":             {},
	"packagist.org":          {},
	"nuget.org":              {},
	"api.nuget.org":          {},
	"repo.maven.apache.org":  {},
	"repo1.maven.org":        {},

	"amazonaws.com":          {},
	"s3.amazonaws.com":       {},
	"cloudflare.com":         {},
	"api.cloudflare.com":     {},
	"workers.dev":            {},
	"googleapis.com":         {},
	"storage.googleapis.com": {},
	"azure.com":              {},
	"management.azure.com":   {},
	"blob.core.windows.net":  {},

	"sigmashake.com": {},
}

var tier0PackageRegistries = map[string]struct{}{}

func IsTier0Host(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	host = strings.TrimSuffix(host, ".")
	if host == "" {
		return false
	}
	if _, ok := tier0Hosts[host]; ok {
		return true
	}
	for {
		idx := strings.IndexByte(host, '.')
		if idx < 0 {
			return false
		}
		host = host[idx+1:]
		if host == "" {
			return false
		}
		if _, ok := tier0Hosts[host]; ok {
			return true
		}
	}
}

func IsTier0(canonicalValue string, t IocType) bool {
	switch t {
	case IocTypeDomain:
		return IsTier0Host(canonicalValue)
	case IocTypeURL:
		return IsTier0Host(hostFromCanonicalURL(canonicalValue))
	default:
		return false
	}
}

func hostFromCanonicalURL(canonicalURL string) string {
	s := canonicalURL
	if idx := strings.Index(s, "://"); idx >= 0 {
		s = s[idx+3:]
	}
	if at := strings.IndexByte(s, '@'); at >= 0 {
		s = s[at+1:]
	}
	if idx := strings.IndexAny(s, "/?#"); idx >= 0 {
		s = s[:idx]
	}
	if c := strings.IndexByte(s, ':'); c >= 0 {
		s = s[:c]
	}
	return strings.ToLower(strings.TrimSuffix(s, "."))
}
