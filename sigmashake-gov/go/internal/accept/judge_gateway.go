package accept

import (
	"errors"
	"net"
	"net/url"
	"os"
	"strings"
)

const (
	gatewayURLEnv          = "SSG_BRAIN_GATEWAY_URL"
	gatewayHaikuModel      = "claude-haiku-5-5"
	gatewayMaxOutputTokens = "8192"
	gatewayKey             = "gw"
)

const minCutToken = 8

var errGatewayTokenMissing = errors.New("judge: no gateway token is set")

var errGatewayURLMissing = errors.New("judge: no gateway URL is set (SSG_BRAIN_GATEWAY_URL)")

const gatewayTokenEnv = "SSG_BRAIN_GATEWAY_TOKEN"

var gatewayToken = readGatewayToken

func readGatewayToken() string {
	return strings.TrimSpace(os.Getenv(gatewayTokenEnv))
}

func gatewayBase(getenv func(string) string) string {
	v := getenv(gatewayURLEnv)
	u, err := url.Parse(v)
	if v == "" || err != nil || u.Host == "" {
		return ""
	}
	host := u.Hostname()
	if u.Scheme == "https" || (u.Scheme == "http" && (host == "localhost" || net.ParseIP(host).IsLoopback())) {
		return v
	}
	return ""
}

var gatewayDropped = func() map[string]bool {
	m := map[string]bool{
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": true, "CLAUDE_CODE_MAX_OUTPUT_TOKENS": true}
	for name := range keepJudgeEnv {
		m[name] = true
	}
	return m
}()

func gatewayEnv(env []string, jwt, base string) []string {
	out := make([]string, 0, len(env)+5)
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if name = strings.ToUpper(name); !gatewayDropped[name] && !strings.HasPrefix(name, "ANTHROPIC_") {
			out = append(out, kv)
		}
	}
	return append(out,
		"ANTHROPIC_BASE_URL="+base,
		"ANTHROPIC_AUTH_TOKEN="+jwt,
		"ANTHROPIC_DEFAULT_HAIKU_MODEL="+gatewayHaikuModel,
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
		"CLAUDE_CODE_MAX_OUTPUT_TOKENS="+gatewayMaxOutputTokens,
	)
}

func spawnEnv(key string) ([]string, error) {
	if key != gatewayKey {
		return childEnv(key), nil
	}
	jwt := gatewayToken()
	if jwt == "" {
		return nil, transport(errGatewayTokenMissing)
	}
	base := gatewayBase(os.Getenv)
	if base == "" {
		return nil, transport(errGatewayURLMissing)
	}
	env := append(judgeEnvNow(), refusalFallbackOff)
	return gatewayEnv(env, jwt, base), nil
}

func redactToken(text string, env []string) string {
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "ANTHROPIC_AUTH_TOKEN="); ok && v != "" {
			text = strings.ReplaceAll(text, v, "[token]")
			for n := min(len(v)-1, len(text)); n >= minCutToken; n-- {
				if strings.HasSuffix(text, v[:n]) {
					return text[:len(text)-n] + "[token]"
				}
			}
			return text
		}
	}
	return text
}
