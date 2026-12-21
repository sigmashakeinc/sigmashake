package wire

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

const SeatFileName = ".wt-seat.json"

const (
	SeatRoleCoder   = "coder"
	SeatRoleManager = "manager"

	maxSeatFileBytes = 64 << 10
	maxSeatWalkDepth = 64
)

var seatLstat = os.Lstat

func seatFileRole(dir string) (role string, found bool) {
	p := filepath.Join(dir, SeatFileName)
	fi, err := seatLstat(p)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", false
		}
		return SeatRoleCoder, true
	}
	if !fi.Mode().IsRegular() {
		return SeatRoleCoder, true
	}
	f, err := os.Open(p)
	if err != nil {
		return SeatRoleCoder, true
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxSeatFileBytes+1))
	if err != nil || len(b) > maxSeatFileBytes {
		return SeatRoleCoder, true
	}
	var prof struct {
		Role string `json:"role"`
	}
	if err := json.Unmarshal(b, &prof); err != nil {
		return SeatRoleCoder, true
	}
	if prof.Role == SeatRoleManager {
		return SeatRoleManager, true
	}
	return SeatRoleCoder, true
}

func seatRoleFromTree(starts []string) string {
	role := ""
	seen := make(map[string]struct{}, len(starts))
	for _, start := range starts {
		if start == "" || !filepath.IsAbs(start) {
			continue
		}
		clean := filepath.Clean(start)
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		var coder bool
		if role, coder = seatRoleUpFrom(start, role); coder {
			return SeatRoleCoder
		}
	}
	return role
}

func seatRoleUpFrom(start, role string) (string, bool) {
	dir := filepath.Clean(start)
	for depth := 0; depth < maxSeatWalkDepth; depth++ {
		if r, ok := seatFileRole(dir); ok {
			if r == SeatRoleCoder {
				return SeatRoleCoder, true
			}
			role = r
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return role, false
}

func MergeSeatRole(envRole, fileRole string) string {
	switch {
	case fileRole == SeatRoleCoder, envRole == SeatRoleCoder:
		return SeatRoleCoder
	case fileRole != "":
		return fileRole
	default:
		return envRole
	}
}

func ResolveSeat(getenv func(string) string, dirs ...string) (role, id string) {
	role, id = SeatFromEnv(getenv)
	return clampAgentField(MergeSeatRole(role, seatRoleFromTree(dirs))), id
}

func SeatFromProcess(cwdHint string) (role, id string) {
	dirs := []string{cwdHint}
	if wd, err := os.Getwd(); err == nil {
		dirs = append(dirs, wd)
	}
	dirs = append(dirs, os.Getenv("CLAUDE_PROJECT_DIR"))
	return ResolveSeat(os.Getenv, dirs...)
}

func DryRunContext(body map[string]any) AgentContext {
	str := func(k string) string {
		s, _ := body[k].(string)
		return clampAgentField(s)
	}
	live, _ := body["stream_live"].(bool)
	return AgentContext{AgentID: str("agent_id"), AgentType: str("agent_type"), SeatRole: str("seat_role"), SeatID: str("seat_id"), StreamLive: live}
}
