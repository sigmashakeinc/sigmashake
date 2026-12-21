package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

var opencodeJSONNull = []byte("null")

func opencodeIsJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), opencodeJSONNull)
}

var opencodeFieldAliases = map[string][]string{
	"hook":            {"hook"},
	"tool":            {"tool"},
	"args":            {"args"},
	"sessionID":       {"sessionID", "sessionId", "session_id"},
	"toolUseID":       {"toolUseID", "toolUseId", "tool_use_id"},
	"messageID":       {"messageID", "messageId", "message_id"},
	"agent":           {"agent"},
	"parentSessionID": {"parentSessionID", "parentSessionId", "parent_session_id"},
	"rootSessionID":   {"rootSessionID", "rootSessionId", "root_session_id"},
	"subagent":        {"subagent", "isSubagent", "is_subagent"},
}

type opencodeEnvelopeNormalizeError struct {
	reason string
}

func (e *opencodeEnvelopeNormalizeError) Error() string { return e.reason }

func opencodeDecodeEnvelopeTopLevel(raw []byte) (map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("envelope: %w", err)
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return nil, &opencodeEnvelopeNormalizeError{reason: "envelope: top-level JSON value is not an object"}
	}

	out := map[string]json.RawMessage{}
	for dec.More() {
		if err := opencodeDecodeEnvelopeEntry(dec, out); err != nil {
			return nil, err
		}
	}
	if _, cErr := dec.Token(); cErr != nil {
		return nil, fmt.Errorf("envelope: %w", cErr)
	}
	if err := opencodeCheckEnvelopeEnd(dec); err != nil {
		return nil, err
	}
	return out, nil
}

func opencodeDecodeEnvelopeEntry(dec *json.Decoder, out map[string]json.RawMessage) error {
	keyTok, kErr := dec.Token()
	if kErr != nil {
		return fmt.Errorf("envelope: %w", kErr)
	}
	key, ok := keyTok.(string)
	if !ok {
		return &opencodeEnvelopeNormalizeError{reason: "envelope: non-string object key"}
	}
	var val json.RawMessage
	if vErr := dec.Decode(&val); vErr != nil {
		return fmt.Errorf("envelope: %w", vErr)
	}
	if _, dup := out[key]; dup {
		return &opencodeEnvelopeNormalizeError{
			reason: fmt.Sprintf("envelope: duplicate top-level key %q — refusing to guess which value is authoritative", key),
		}
	}
	out[key] = val
	return nil
}

func opencodeCheckEnvelopeEnd(dec *json.Decoder) error {
	var trailing json.RawMessage
	tErr := dec.Decode(&trailing)
	if tErr == io.EOF {
		return nil
	}
	if tErr == nil {
		return &opencodeEnvelopeNormalizeError{
			reason: "envelope: unexpected trailing content after the top-level object",
		}
	}
	return fmt.Errorf("envelope: %w", tErr)
}

func opencodeResolveAliasString(fields map[string]json.RawMessage, field string) (string, error) {
	aliases := opencodeFieldAliases[field]
	var resolved string
	var have bool
	var firstAlias string
	for _, alias := range aliases {
		raw, ok := fields[alias]
		if !ok {
			continue
		}
		if opencodeIsJSONNull(raw) {
			return "", &opencodeEnvelopeNormalizeError{
				reason: fmt.Sprintf("envelope: field %q (alias %q) must be a string, got null", field, alias),
			}
		}
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return "", &opencodeEnvelopeNormalizeError{
				reason: fmt.Sprintf("envelope: field %q (alias %q) must be a string, got %s", field, alias, string(raw)),
			}
		}
		if !have {
			resolved, have, firstAlias = s, true, alias
			continue
		}
		if s != resolved {
			return "", &opencodeEnvelopeNormalizeError{
				reason: fmt.Sprintf(
					"envelope: conflicting aliases for %q — %q=%q vs %q=%q — refusing to guess which is authoritative",
					field, firstAlias, resolved, alias, s,
				),
			}
		}
	}
	return resolved, nil
}

func opencodeResolveAliasBool(fields map[string]json.RawMessage, field string) (bool, error) {
	aliases := opencodeFieldAliases[field]
	var resolved bool
	var have bool
	var firstAlias string
	for _, alias := range aliases {
		raw, ok := fields[alias]
		if !ok {
			continue
		}
		if opencodeIsJSONNull(raw) {
			return false, &opencodeEnvelopeNormalizeError{
				reason: fmt.Sprintf("envelope: field %q (alias %q) must be a boolean, got null", field, alias),
			}
		}
		var b bool
		if err := json.Unmarshal(raw, &b); err != nil {
			return false, &opencodeEnvelopeNormalizeError{
				reason: fmt.Sprintf("envelope: field %q (alias %q) must be a boolean, got %s", field, alias, string(raw)),
			}
		}
		if !have {
			resolved, have, firstAlias = b, true, alias
			continue
		}
		if b != resolved {
			return false, &opencodeEnvelopeNormalizeError{
				reason: fmt.Sprintf(
					"envelope: conflicting aliases for %q — %q=%v vs %q=%v — refusing to guess which is authoritative",
					field, firstAlias, resolved, alias, b,
				),
			}
		}
	}
	return resolved, nil
}

func opencodeNormalizeEnvelope(raw []byte) (opencodeHookEnvelope, error) {
	fields, err := opencodeDecodeEnvelopeTopLevel(raw)
	if err != nil {
		return opencodeHookEnvelope{}, err
	}

	var env opencodeHookEnvelope
	var rErr error

	if env.Hook, rErr = opencodeResolveAliasString(fields, "hook"); rErr != nil {
		return opencodeHookEnvelope{}, rErr
	}
	if env.Tool, rErr = opencodeResolveAliasString(fields, "tool"); rErr != nil {
		return opencodeHookEnvelope{}, rErr
	}
	if strings.TrimSpace(env.Tool) == "" {
		return opencodeHookEnvelope{}, &opencodeEnvelopeNormalizeError{
			reason: "envelope: missing required 'tool' field",
		}
	}
	if rErr = opencodeResolveEnvelopeIDs(fields, &env); rErr != nil {
		return opencodeHookEnvelope{}, rErr
	}
	if env.Subagent, rErr = opencodeResolveAliasBool(fields, "subagent"); rErr != nil {
		return opencodeHookEnvelope{}, rErr
	}

	if argsRaw, ok := fields["args"]; ok {
		args, aErr := opencodeParseEnvelopeArgs(argsRaw)
		if aErr != nil {
			return opencodeHookEnvelope{}, aErr
		}
		env.Args = args
	}

	return env, nil
}

func opencodeResolveEnvelopeIDs(fields map[string]json.RawMessage, env *opencodeHookEnvelope) error {
	targets := []struct {
		field string
		dst   *string
	}{
		{"sessionID", &env.SessionID},
		{"toolUseID", &env.ToolUseID},
		{"messageID", &env.MessageID},
		{"agent", &env.Agent},
		{"parentSessionID", &env.ParentSessionID},
		{"rootSessionID", &env.RootSessionID},
	}
	for _, t := range targets {
		v, err := opencodeResolveAliasString(fields, t.field)
		if err != nil {
			return err
		}
		*t.dst = v
	}
	return nil
}

func opencodeParseEnvelopeArgs(argsRaw json.RawMessage) (map[string]any, error) {
	if opencodeIsJSONNull(argsRaw) {
		return nil, &opencodeEnvelopeNormalizeError{
			reason: "envelope: field \"args\" must be a JSON object, got null",
		}
	}
	var args map[string]any
	if err := json.Unmarshal(argsRaw, &args); err != nil || args == nil {
		return nil, &opencodeEnvelopeNormalizeError{
			reason: fmt.Sprintf("envelope: field \"args\" must be a JSON object, got %s", string(argsRaw)),
		}
	}
	return args, nil
}
