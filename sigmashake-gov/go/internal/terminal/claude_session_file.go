package terminal

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strconv"
	"strings"
)

const claudeFileReadCap = 1 << 20

var claudeCommOnly = map[string]string{claudeAgentID: liveAgentComm[claudeAgentID]}

type claudeProcStart string

func (p *claudeProcStart) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) > 0 && b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*p = claudeProcStart(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	*p = claudeProcStart(n.String())
	return nil
}

type claudeSessionFile struct {
	Pid       json.Number     `json:"pid"`
	SessionID string          `json:"sessionId"`
	ProcStart claudeProcStart `json:"procStart"`
	Status    string          `json:"status"`
}

func readClaudeSessionFile(path string, pid int, procStarts ...string) (sid, state string, ok bool) {
	raw, err := readCapped(path)
	if err != nil {
		return "", "", false
	}
	var f claudeSessionFile
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&f); err != nil {
		return "", "", false
	}
	if f.Pid.String() != strconv.Itoa(pid) {
		return "", "", false
	}
	if !claudeUUIDPattern().MatchString(f.SessionID) {
		return "", "", false
	}
	if got := string(f.ProcStart); got != "" && !procStartMatches(got, procStarts) {
		return "", "", false
	}
	return f.SessionID, f.Status, true
}

func procStartMatches(got string, accepted []string) bool {
	for _, a := range accepted {
		if squashSpaces(got) == squashSpaces(a) {
			return true
		}
	}
	return false
}

func squashSpaces(s string) string { return strings.Join(strings.Fields(s), " ") }

func readCapped(path string) ([]byte, error) {
	fh, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	return io.ReadAll(io.LimitReader(fh, claudeFileReadCap))
}

func lookupEnviron(environ []byte, name string) (string, bool) {
	prefix := name + "="
	for _, kv := range strings.Split(string(environ), "\x00") {
		if strings.HasPrefix(kv, prefix) {
			return kv[len(prefix):], true
		}
	}
	return "", false
}
