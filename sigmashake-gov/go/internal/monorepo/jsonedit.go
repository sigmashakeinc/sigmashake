package monorepo

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

type jobj struct {
	keys []string
	vals map[string]json.RawMessage
}

func parseJobj(data []byte) (*jobj, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := jsoneditOpen(dec); err != nil {
		return nil, err
	}
	o := &jobj{vals: map[string]json.RawMessage{}}
	if err := jsoneditReadMembers(dec, o); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("unexpected data after the JSON object")
	}
	return o, nil
}

func jsoneditOpen(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return errors.New("the top-level value must be a JSON object")
	}
	return nil
}

func jsoneditReadMembers(dec *json.Decoder, o *jobj) error {
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return err
		}
		key, ok := kt.(string)
		if !ok {
			return errors.New("invalid object key")
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return err
		}
		if _, dup := o.vals[key]; !dup {
			o.keys = append(o.keys, key)
		}
		o.vals[key] = raw
	}
	return nil
}

func (o *jobj) get(key string) (json.RawMessage, bool) {
	v, ok := o.vals[key]
	return v, ok
}

func (o *jobj) set(key string, raw json.RawMessage) {
	if _, ok := o.vals[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.vals[key] = raw
}

func (o *jobj) marshal() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, k := range o.keys {
		if i > 0 {
			buf.WriteByte(',')
		}
		kb, err := marshalRaw(k)
		if err != nil {
			return nil, err
		}
		buf.Write(kb)
		buf.WriteByte(':')
		buf.Write(o.vals[k])
	}
	buf.WriteByte('}')
	var out bytes.Buffer
	if err := json.Indent(&out, buf.Bytes(), "", "  "); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

func marshalRaw(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

func (o *jobj) appendToArray(key string, item any) (bool, error) {
	var items []json.RawMessage
	if raw, ok := o.vals[key]; ok {
		if err := json.Unmarshal(raw, &items); err != nil {
			return false, fmt.Errorf("%q must be an array: %w", key, err)
		}
	}
	itemRaw, err := marshalRaw(item)
	if err != nil {
		return false, err
	}
	for _, it := range items {
		if sameJSON(it, itemRaw) {
			return false, nil
		}
	}
	items = append(items, itemRaw)
	arr, err := marshalRaw(items)
	if err != nil {
		return false, err
	}
	o.set(key, arr)
	return true, nil
}

func sameJSON(a, b json.RawMessage) bool {
	var ca, cb bytes.Buffer
	if json.Compact(&ca, a) != nil || json.Compact(&cb, b) != nil {
		return false
	}
	return bytes.Equal(ca.Bytes(), cb.Bytes())
}

func (o *jobj) subObject(key string) (*jobj, error) {
	raw, ok := o.vals[key]
	if !ok {
		return &jobj{vals: map[string]json.RawMessage{}}, nil
	}
	sub, err := parseJobj(raw)
	if err != nil {
		return nil, fmt.Errorf("%q: %w", key, err)
	}
	return sub, nil
}

func (o *jobj) setSub(key string, sub *jobj) error {
	b, err := sub.marshal()
	if err != nil {
		return err
	}
	var c bytes.Buffer
	if err := json.Compact(&c, b); err != nil {
		return err
	}
	o.set(key, c.Bytes())
	return nil
}
