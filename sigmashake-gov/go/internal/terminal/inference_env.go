package terminal

import (
	"bytes"
	"errors"
	"io"
	"log"
	"os"
	"strings"
)

var readShellEnv = readProcessEnv

const maxShellEnvBytes = 1 << 20

func readEnvBlock(r io.Reader) ([]string, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxShellEnvBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxShellEnvBytes {
		return nil, errors.New("env block is over the size cap")
	}
	return splitEnvBlock(b), nil
}

func splitEnvBlock(b []byte) []string {
	var out []string
	for _, kv := range bytes.Split(b, []byte{0}) {
		if len(kv) > 0 {
			out = append(out, string(kv))
		}
	}
	return out
}

func checkUnknownShellEnv(pid int, need inferencePlan) error {
	if pid <= 0 {
		return ErrInferenceRestart
	}
	if ppid, err := shellParentPID(pid); err != nil || ppid != os.Getpid() {
		log.Printf("[terminal/inference] shell pid %d is not a live child of this process", pid)
		return ErrInferenceRestart
	}
	env, err := readShellEnv(pid)
	if err != nil {
		log.Printf("[terminal/inference] the env of shell pid %d is unreadable: %v", pid, err)
		return ErrInferenceRestart
	}
	if len(env) == 0 {
		return ErrInferenceRestart
	}
	if key := shellEnvMismatch(env, need); key != "" {
		log.Printf("[terminal/inference] the env of shell pid %d does not match the setting at key %s", pid, key)
		return ErrInferenceRestart
	}
	return nil
}

func shellEnvMismatch(env []string, need inferencePlan) string {
	setKeys := make([]string, 0, len(need.set))
	for _, kv := range need.set {
		if !containsString(env, kv) {
			return keyOf(kv)
		}
		setKeys = append(setKeys, keyOf(kv))
	}
	for _, kv := range env {
		if containsString(need.set, kv) {
			continue
		}
		if envKeyInList(kv, setKeys) || envKeyInList(kv, need.drop) || envEntryHasPrefix(kv, need.dropPrefix) {
			return keyOf(kv)
		}
	}
	return ""
}

const noKeyLabel = "<entry without =>"

func keyOf(kv string) string {
	k, _, found := strings.Cut(kv, "=")
	if !found {
		return noKeyLabel
	}
	return k
}

var shellParentPID = readProcessParent

func splitEnvUntilEmpty(b []byte) []string {
	var out []string
	for _, kv := range bytes.Split(b, []byte{0}) {
		if len(kv) == 0 {
			break
		}
		out = append(out, string(kv))
	}
	return out
}
