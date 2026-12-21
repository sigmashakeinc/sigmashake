package datadir

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
)

const maxSwitchesBytes = 64 << 10

const SessionsOffText = "openrig sessions are off (SS Terminal switch)"

const SessionIDHeader = "X-SSG-Terminal-Session-Id"

var sessionIDPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)

func ValidSessionID(id string) bool { return sessionIDPattern.MatchString(id) }

type sessionCtxKey struct{}

func WithSession(ctx context.Context, id string) context.Context {
	if !ValidSessionID(id) {
		return ctx
	}
	return context.WithValue(ctx, sessionCtxKey{}, id)
}

func SessionFrom(ctx context.Context) string {
	id, _ := ctx.Value(sessionCtxKey{}).(string)
	return id
}

func SessionsOn(env func(string) string, logf func(format string, a ...any)) bool {
	return SessionsOnFor(env, logf, "")
}

func SessionsOnFor(env func(string) string, logf func(format string, a ...any), id string) bool {
	home, err := Home(env)
	if err != nil {
		return true
	}
	data, err := readLimited(filepath.Join(home, ".sigmashake", "terminal", "switches.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	if err == nil {
		var obj map[string]json.RawMessage
		if json.Unmarshal(data, &obj) == nil && obj != nil {
			if on, found := sessionEntry(obj, id); found {
				return on
			}
			return switchValue(obj["openrig_sessions"])
		}
		err = errors.New("not a JSON object")
	}
	if logf != nil {
		logf("SS Terminal switches file is not usable, new openrig seats are off: %v", err)
	}
	return false
}

func switchValue(raw json.RawMessage) bool {
	if raw == nil {
		return true
	}
	var on bool
	return json.Unmarshal(raw, &on) == nil && on
}

func sessionEntry(obj map[string]json.RawMessage, id string) (on, found bool) {
	if !ValidSessionID(id) {
		return false, false
	}
	var sessions map[string]json.RawMessage
	if json.Unmarshal(obj["sessions"], &sessions) != nil {
		return false, false
	}
	var entry map[string]json.RawMessage
	if json.Unmarshal(sessions[id], &entry) != nil {
		return false, false
	}
	raw, ok := entry["openrig_sessions"]
	if !ok {
		return false, false
	}
	return switchValue(raw), true
}

func readLimited(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxSwitchesBytes+1))
	if err == nil && len(data) > maxSwitchesBytes {
		err = errors.New("file is too big")
	}
	return data, err
}
