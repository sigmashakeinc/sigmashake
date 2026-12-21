package terminal

import "strings"

func dedupEnv(env []string, caseInsensitive bool) []string {
	if len(env) < 2 {
		return env
	}
	out := make([]string, 0, len(env))
	seen := make(map[string]struct{}, len(env))
	for n := len(env); n > 0; n-- {
		kv := env[n-1]
		if kv == "" {
			continue
		}
		if strings.IndexByte(kv, 0) != -1 {
			out = append(out, kv)
			continue
		}
		i := strings.IndexByte(kv, '=')
		if i == 0 {
			i = strings.IndexByte(kv[1:], '=') + 1
		}
		if i < 0 {
			out = append(out, kv)
			continue
		}
		key := kv[:i]
		if caseInsensitive {
			key = strings.ToLower(key)
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, kv)
	}
	for l, r := 0, len(out)-1; l < r; l, r = l+1, r-1 {
		out[l], out[r] = out[r], out[l]
	}
	return out
}
