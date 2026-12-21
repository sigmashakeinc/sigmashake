package goengine

import "strings"

var configWriteNames = []string{
	"config.toml",
}

const ConfigWriteReason = "tamper protect: agents cannot change .sigmashake/config.toml; " +
	"a human edits it or uses the dashboard switch"

func configWriteBlocks(tool, cmd, path string) bool {
	k := swCall{write: isWriteTool(tool), shell: isShellTool(tool)}
	if !k.write && !k.shell {
		return false
	}
	if !namesConfigToml(stripQuotes(cmd)) && !namesConfigToml(stripQuotes(path)) {
		return false
	}
	k.fp, k.fc = foldPath(path), foldPath(cmd)
	if k.blocksCtx(newSwCtxExact(configWriteNames)) {
		return true
	}
	return k.shell && configHeaderPathsBlock(cmd)
}

func configPatchBlocks(tool, content string) bool {
	return isWriteTool(tool) && configHeaderPathsBlock(content)
}

var patchHeaders = [...]string{"*** Add File:", "*** Update File:", "*** Delete File:", "*** Move to:"}

func configHeaderPathsBlock(s string) bool {
	if !strings.Contains(s, "*** ") {
		return false
	}
	for line := range strings.Lines(s) {
		line = strings.TrimSpace(line)
		for _, h := range patchHeaders {
			if len(line) < len(h) || !strings.EqualFold(line[:len(h)], h) {
				continue
			}
			if configWriteBlocks("Write", "", strings.Trim(strings.TrimSpace(line[len(h):]), `"'`)) {
				return true
			}
		}
	}
	return false
}

func configWriteBlockedAny(tool, cmd, path string, values []string) bool {
	if configWriteBlocks(tool, cmd, path) {
		return true
	}
	for _, v := range values {
		if configWriteBlocks(tool, cmd, v) {
			return true
		}
	}
	return false
}

func namesConfigToml(s string) bool {
	const name = "config.toml"
	for i := 0; i+len(name) <= len(s); i++ {
		if (s[i] == 'c' || s[i] == 'C') && strings.EqualFold(s[i:i+len(name)], name) {
			return true
		}
	}
	return false
}

func isNameByte(b byte) bool {
	return isIdentChar(b) || b == '-' || b == '~' || b >= 0x80
}

func nameEnds(s string, i int) bool {
	for i < len(s) && s[i] == '.' {
		i++
	}
	return i >= len(s) || !isNameByte(s[i])
}

func exactHit(t, needle string) bool {
	for off := 0; off < len(t); {
		i := strings.Index(t[off:], needle)
		if i < 0 {
			return false
		}
		i += off
		startOK := needle[0] != '.' || i == 0 || !(isNameByte(t[i-1]) || t[i-1] == '.')
		if startOK && nameEnds(t, i+len(needle)) {
			return true
		}
		off = i + 1
	}
	return false
}
