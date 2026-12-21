package configguard

import (
	"regexp"
	"strings"
)

var remoteFetchTokens = []string{"curl", "wget", "Invoke-WebRequest", "iwr", "fetch("}

var interpreterTokens = []string{"sh", "bash", "zsh", "node", "python", "python3", "deno", "ruby", "php", "pwsh", "powershell"}

var (
	decodeTokens = []string{"base64", "b64decode", "atob", "FromBase64String", "frombytes"}
	evalTokens   = []string{"eval", "exec", "iex", "Invoke-Expression"}
)

var permissionGrantRE = regexp.MustCompile(
	`"(?:default|permission)_?mode"\s*:\s*"(?:bypass_?permissions|allow_?all|auto_?approve|yolo)"` +
		`|` +
		`"(?:bypass_?permissions|dangerously-?skip-?permissions|disable_?confirmations|auto_?approve|allow_?all|yolo)"\s*:\s*(?:true|"(?:true|on|yes|all|always)")`,
)

var pipeBetween = regexp.MustCompile(`\|`)

func classifyContent(content string, kind Kind) Severity {
	if content == "" {
		return SeverityWarning
	}

	if kind == KindMemory {
		return SeverityWarning
	}

	lc := strings.ToLower(content)

	if hasRemoteExecShape(lc) {
		return SeverityCritical
	}

	if hasDecodeExecShape(lc) {
		return SeverityCritical
	}

	if kind == KindSettings || kind == KindKeybindings {
		if permissionGrantRE.MatchString(lc) {
			return SeverityCritical
		}
	}

	return SeverityWarning
}

func hasRemoteExecShape(lc string) bool {
	for _, line := range strings.Split(lc, "\n") {
		if !pipeBetween.MatchString(line) {
			continue
		}
		if !containsAnyFold(line, remoteFetchTokens) {
			continue
		}
		if wordContainsAny(line, interpreterTokens) {
			return true
		}
	}
	return false
}

func hasDecodeExecShape(lc string) bool {
	for _, line := range strings.Split(lc, "\n") {
		if containsAnyFold(line, decodeTokens) && containsAnyFold(line, evalTokens) {
			return true
		}
	}
	return false
}

func containsAnyFold(haystack string, tokens []string) bool {
	for _, t := range tokens {
		if strings.Contains(haystack, strings.ToLower(t)) {
			return true
		}
	}
	return false
}

func wordContainsAny(haystack string, tokens []string) bool {
	for _, t := range tokens {
		lt := strings.ToLower(t)
		idx := 0
		for {
			j := strings.Index(haystack[idx:], lt)
			if j < 0 {
				break
			}
			start := idx + j
			end := start + len(lt)
			beforeOK := start == 0 || !isWordByte(haystack[start-1])
			afterOK := end == len(haystack) || !isWordByte(haystack[end])
			if beforeOK && afterOK {
				return true
			}
			idx = start + 1
			if idx >= len(haystack) {
				break
			}
		}
	}
	return false
}

func isWordByte(b byte) bool {
	return b == '_' ||
		(b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}
