package terminal

import "strings"

func ConfiguredClaudeEmails() []string {
	store := ActiveClaudeAccountStore()
	if store == nil {
		return nil
	}
	accts, err := store.List()
	if err != nil {
		return nil
	}
	var out []string
	for _, a := range accts {
		if !a.Enabled {
			continue
		}
		id := store.Identity(a)
		if !id.SignedIn {
			continue
		}
		if email := asciiLowerEmail(strings.TrimSpace(id.Email)); email != "" {
			out = append(out, email)
		}
	}
	return out
}

func asciiLowerEmail(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}
