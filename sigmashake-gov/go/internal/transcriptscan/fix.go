package transcriptscan

import (
	"path"
	"strings"
)

const (
	RuleReadEnv        = "deny-read-env"
	RuleReadKeys       = "deny-read-keys"
	RuleReadCloudCreds = "deny-read-cloud-creds"
	RuleCatSecrets     = "deny-cat-secrets-shell"
	RuleCatSSHKey      = "deny-cat-ssh-private-key"
	RuleCatCLITokens   = "deny-cat-cli-token-stores"
	RuleWriteAWSKey    = "deny-hardcoded-aws-key"
	RuleWriteAnthropic = "deny-hardcoded-anthropic-key"
)

var CitedRules = []string{
	RuleReadEnv, RuleReadKeys, RuleReadCloudCreds,
	RuleCatSecrets, RuleCatSSHKey, RuleCatCLITokens,
	RuleWriteAWSKey, RuleWriteAnthropic,
}

const rotate = "rotate this secret"

func Fix(loc, tool, target, writeRule string) (ruleID, text string) {
	switch loc {
	case LocToolResult:
		if id := readRule(tool, target); id != "" {
			return id, rotate + "; the rule " + id + " denies this read"
		}
		return "", rotate + "; add a rule that denies the read that printed it"
	case LocToolInput:
		if writeRule != "" && isWriteTool(tool) {
			return writeRule, rotate + "; the rule " + writeRule + " denies this write"
		}
		return "", rotate + "; keep secrets out of commands and files"
	case LocUserPrompt:
		return "", rotate + "; do not paste secrets into prompts"
	case LocAttachment:
		return "", rotate + "; do not attach files that hold secrets"
	case LocInstructions:
		return "", rotate + "; remove it from the instruction files that the client loads"
	case LocOther:
		return "", rotate + "; find where the client stored it, and remove that record"
	}
	return "", rotate + "; ask the agent to use an environment variable"
}

func isShellTool(tool string) bool {
	t := strings.ToLower(tool)
	return strings.Contains(t, "bash") || strings.Contains(t, "shell") ||
		strings.Contains(t, "exec") || strings.Contains(t, "terminal")
}

func isReadTool(tool string) bool {
	return strings.Contains(strings.ToLower(tool), "read")
}

func isWriteTool(tool string) bool {
	t := strings.ToLower(tool)
	return strings.Contains(t, "write") || strings.Contains(t, "edit") || strings.Contains(t, "patch")
}

func readRule(tool, target string) string {
	if target == "" {
		return ""
	}
	if isShellTool(tool) {
		return shellRule(target)
	}
	if isReadTool(tool) {
		return pathRule(target)
	}
	return ""
}

var (
	reCatEnv       = lazyRe(`(?:^|[ |&;])(?:cat|less|more|head|tail|bat)\s+\S*\.env(?:\.(?:local|production|prod|staging|stage|development|dev|test|secret|secrets))?(?:$|\s|;|&|\||>)`)
	reCatKeyFile   = lazyRe(`(?:^|[ |&;])(?:cat|less|more|head|tail|bat)\s+\S*(?:\.pem|\.key|credentials)(?:\b|$)`)
	reCatSSHKey    = lazyRe(`(?:^|[ |&;])(?:cat|less|more|head|tail|bat|xxd|base64|strings)\b[^|;&\n]*\.ssh/id_(?:rsa|ecdsa|ed25519|dsa)(?:[^.A-Za-z0-9]|$)`)
	reCatCLIStores = lazyRe(
		`(?:^|[ |&;])(?:cat|less|more|head|tail|bat|grep|xxd)\s+\S*/(?:gh|github-copilot)/hosts\.yml` +
			`|(?:^|[ |&;])(?:cat|less|more|head|tail|bat)\s+\S*\.config/gh/hosts\.yml` +
			`|(?:^|[ |&;])(?:cat|less|more|head|tail|bat)\s+\S*/(?:npmrc|\.npmrc|\.pypirc|\.netrc|\.pgpass)(?:$|[\s"'])` +
			`|(?:^|[ |&;])(?:cat|less|more|head|tail|bat)\s+\S*\.docker/config\.json` +
			`|(?:^|[ |&;])(?:cat|less|more|head|tail|bat)\s+\S*\.aws/credentials`)
)

func shellRule(cmd string) string {
	switch {
	case reCatSSHKey().MatchString(cmd):
		return RuleCatSSHKey
	case reCatEnv().MatchString(cmd):
		return RuleCatSecrets
	case reCatCLIStores().MatchString(cmd):
		return RuleCatCLITokens
	case reCatKeyFile().MatchString(cmd):
		return RuleCatSecrets
	}
	return ""
}

var (
	reSSHRest   = lazyRe(`/\.ssh/(.+)`)
	reCloudPath = lazyRe(`/\.aws/credentials$|/\.aws/config$|/\.config/gcloud/.*credentials.*\.json$|/\.kube/config$|/\.docker/config\.json$|/\.azure/.+|service[_-]account.*\.json$|/kubeconfig$`)
)

var keyFileSuffixes = []string{".pem", ".key", "_rsa", "_ed25519", "_ecdsa", "_dsa", ".ppk", ".p12", ".pfx", ".jks"}

func pathRule(p string) string {
	base := path.Base(p)
	hasDir := strings.Contains(p, "/")
	switch {
	case reCloudPath().MatchString(p):
		return RuleReadCloudCreds
	case isEnvFile(p, base, hasDir):
		return RuleReadEnv
	case hasDir && (base == ".netrc" || base == ".pgpass"),
		sshKeyPath(p),
		hasAnySuffix(p, keyFileSuffixes):
		return RuleReadKeys
	}
	return ""
}

func sshKeyPath(p string) bool {
	m := reSSHRest().FindStringSubmatch(p)
	if m == nil {
		return false
	}
	switch m[1] {
	case "config", "known_hosts", "known_hosts.old":
		return false
	}
	return true
}

func hasAnySuffix(s string, sufs []string) bool {
	for _, x := range sufs {
		if strings.HasSuffix(s, x) {
			return true
		}
	}
	return false
}

var envSuffixes = []string{"local", "production", "prod", "staging", "stage", "development", "dev", "test", "live", "qa", "uat", "secret", "secrets"}

func isEnvFile(p, base string, hasDir bool) bool {
	if p == ".env" || (hasDir && base == ".env") {
		return true
	}
	if !hasDir {
		return false
	}
	for _, s := range envSuffixes {
		if base == ".env."+s {
			return true
		}
	}
	return false
}

var (
	reWriteAWS       = lazyRe(`^(?:AKIA|ASIA)[0-9A-Z]{16}`)
	reWriteAnthropic = lazyRe(`^sk-ant-(?:api|admin)\d{2}-[A-Za-z0-9_-]{20}`)
)

func writeRuleFor(secretType, v string) string {
	switch secretType {
	case "AWS access key ID":
		if reWriteAWS().MatchString(v) {
			return RuleWriteAWSKey
		}
	case "Anthropic API key":
		if reWriteAnthropic().MatchString(v) {
			return RuleWriteAnthropic
		}
	}
	return ""
}
