package tomlzero

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type ExpressionKind uint8

const (
	Comment ExpressionKind = iota
	KeyValue
	Table
	ArrayTable
)

type Expression struct {
	Kind  ExpressionKind
	Start int
	End   int
	Path  []string
}

type Document struct {
	Root        map[string]any
	Expressions []Expression
}

var (
	bareKeyRE = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	decIntRE  = regexp.MustCompile(`^[+-]?(?:0|[1-9](?:_?[0-9])*)$`)
	baseIntRE = regexp.MustCompile(`^[+-]?0(?:x[0-9A-Fa-f](?:_?[0-9A-Fa-f])*|o[0-7](?:_?[0-7])*|b[01](?:_?[01])*)$`)
	floatRE   = regexp.MustCompile(`^[+-]?(?:(?:0|[1-9](?:_?[0-9])*)\.(?:[0-9](?:_?[0-9])*)(?:[eE][+-]?[0-9](?:_?[0-9])*)?|(?:0|[1-9](?:_?[0-9])*)[eE][+-]?[0-9](?:_?[0-9])*|inf|nan)$`)
	dateRE    = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}(?:[Tt ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:[Zz]|[+-]\d{2}:\d{2})?)?$`)
	timeRE    = regexp.MustCompile(`^\d{2}:\d{2}:\d{2}(?:\.\d+)?$`)
)

type parser struct {
	data           []byte
	pos            int
	doc            Document
	current        map[string]any
	explicitTables map[string]struct{}
}

func Parse(data []byte) (*Document, error) {
	if !utf8.Valid(data) {
		return nil, errors.New("TOML is not valid UTF-8")
	}
	p := &parser{
		data:           data,
		doc:            Document{Root: map[string]any{}},
		explicitTables: map[string]struct{}{},
	}
	p.current = p.doc.Root
	for {
		done, err := p.parseLine()
		if err != nil {
			return nil, err
		}
		if done {
			return &p.doc, nil
		}
	}
}

func (p *parser) parseLine() (bool, error) {
	p.skipHorizontal()
	if p.eof() {
		return true, nil
	}
	if isNewlineByte(p.peek()) {
		return false, p.consumeNewline()
	}
	lineStart := p.lineStart()
	switch p.peek() {
	case '#':
		return false, p.parseCommentLine()
	case '[':
		return false, p.parseHeader(lineStart)
	}
	return false, p.parseAssignment(lineStart, p.current)
}

func (p *parser) parseCommentLine() error {
	commentStart := p.pos
	p.consumeComment()
	end, err := p.finishLine()
	if err != nil {
		return err
	}
	p.doc.Expressions = append(p.doc.Expressions, Expression{Kind: Comment, Start: commentStart, End: end})
	return nil
}

func (p *parser) eof() bool { return p.pos >= len(p.data) }

func (p *parser) peek() byte {
	if p.eof() {
		return 0
	}
	return p.data[p.pos]
}

func (p *parser) lineStart() int {
	for i := p.pos - 1; i >= 0; i-- {
		if p.data[i] == '\n' {
			return i + 1
		}
	}
	return 0
}

func (p *parser) lineNumber() int {
	return 1 + strings.Count(string(p.data[:p.pos]), "\n")
}

func (p *parser) fail(format string, args ...any) error {
	return fmt.Errorf("line %d: %s", p.lineNumber(), fmt.Sprintf(format, args...))
}

func (p *parser) skipHorizontal() {
	for !p.eof() && (p.peek() == ' ' || p.peek() == '\t') {
		p.pos++
	}
}

func (p *parser) consumeNewline() error {
	if p.eof() {
		return nil
	}
	if p.peek() == '\r' {
		if p.pos+1 >= len(p.data) || p.data[p.pos+1] != '\n' {
			return p.fail("bare carriage return")
		}
		p.pos += 2
		return nil
	}
	if p.peek() != '\n' {
		return p.fail("expected newline")
	}
	p.pos++
	return nil
}

func (p *parser) consumeComment() {
	for !p.eof() && p.peek() != '\n' && p.peek() != '\r' {
		if p.peek() < 0x20 && p.peek() != '\t' {
			return
		}
		p.pos++
	}
}

func (p *parser) finishLine() (int, error) {
	p.skipHorizontal()
	if !p.eof() && p.peek() == '#' {
		commentStart := p.pos
		p.consumeComment()
		p.doc.Expressions = append(p.doc.Expressions, Expression{Kind: Comment, Start: commentStart, End: p.pos})
	}
	if p.eof() {
		return p.pos, nil
	}
	if p.peek() != '\r' && p.peek() != '\n' {
		return 0, p.fail("unexpected content after expression")
	}
	if err := p.consumeNewline(); err != nil {
		return 0, err
	}
	return p.pos, nil
}

func (p *parser) parseHeader(start int) error {
	p.pos++
	kind := p.parseHeaderKind()
	path, err := p.parseDottedKey(']')
	if err != nil {
		return err
	}
	if err := p.parseHeaderClose(kind); err != nil {
		return err
	}
	end, err := p.finishLine()
	if err != nil {
		return err
	}
	table, err := p.resolveHeader(path, kind == ArrayTable)
	if err != nil {
		return err
	}
	p.current = table
	p.doc.Expressions = append(p.doc.Expressions, Expression{Kind: kind, Start: start, End: end, Path: append([]string(nil), path...)})
	return nil
}

func (p *parser) parseHeaderKind() ExpressionKind {
	if p.acceptByte('[') {
		return ArrayTable
	}
	return Table
}

func (p *parser) parseHeaderClose(kind ExpressionKind) error {
	if !p.acceptByte(']') {
		return p.fail("unterminated table header")
	}
	if kind == ArrayTable && !p.acceptByte(']') {
		return p.fail("unterminated array-table header")
	}
	return nil
}

func (p *parser) parseAssignment(start int, target map[string]any) error {
	path, err := p.parseDottedKey('=')
	if err != nil {
		return err
	}
	if p.eof() || p.peek() != '=' {
		return p.fail("expected '=' after key")
	}
	p.pos++
	p.skipHorizontal()
	value, err := p.parseValue(false)
	if err != nil {
		return err
	}
	if err := assign(target, path, value); err != nil {
		return p.fail("%v", err)
	}
	end, err := p.finishLine()
	if err != nil {
		return err
	}
	p.doc.Expressions = append(p.doc.Expressions, Expression{Kind: KeyValue, Start: start, End: end, Path: append([]string(nil), path...)})
	return nil
}

func (p *parser) parseDottedKey(stop byte) ([]string, error) {
	path := []string{}
	for {
		p.skipHorizontal()
		if p.eof() {
			return nil, p.fail("unterminated key")
		}
		key, err := p.parseDottedKeySegment(stop)
		if err != nil {
			return nil, err
		}
		path = append(path, key)
		p.skipHorizontal()
		if p.eof() || p.peek() == stop {
			return path, nil
		}
		if p.peek() != '.' {
			return nil, p.fail("expected '.' or %q after key", stop)
		}
		p.pos++
	}
}

func (p *parser) parseDottedKeySegment(stop byte) (string, error) {
	switch p.peek() {
	case '"':
		return p.parseBasicString(false)
	case '\'':
		return p.parseLiteralString(false)
	}
	return p.parseBareKey(stop)
}

func (p *parser) parseBareKey(stop byte) (string, error) {
	begin := p.pos
	for !p.eof() {
		ch := p.peek()
		if ch == '.' || ch == stop || isHorizontalByte(ch) {
			break
		}
		p.pos++
	}
	key := string(p.data[begin:p.pos])
	if !bareKeyRE.MatchString(key) {
		return "", p.fail("invalid bare key %q", key)
	}
	return key, nil
}

func (p *parser) parseValue(inline bool) (any, error) {
	if p.eof() {
		return nil, p.fail("missing value")
	}
	switch p.peek() {
	case '"':
		return p.parseBasicString(true)
	case '\'':
		return p.parseLiteralString(true)
	case '[':
		return p.parseArray()
	case '{':
		return p.parseInlineTable()
	}
	token := p.parseValueToken()
	if token == "" {
		return nil, p.fail("missing value")
	}
	if inline && (strings.ContainsAny(token, "\r\n")) {
		return nil, p.fail("inline table value contains a newline")
	}
	return p.parseBareValue(token)
}

func isBareTerminator(ch byte) bool {
	return strings.IndexByte(" \t\r\n#,]}", ch) >= 0
}

func (p *parser) scanBareToken() string {
	start := p.pos
	for !p.eof() && !isBareTerminator(p.peek()) {
		p.pos++
	}
	return string(p.data[start:p.pos])
}

func (p *parser) parseValueToken() string {
	token := p.scanBareToken()
	if p.dateSpaceContinues(token) {
		p.pos++
		token += " " + p.scanBareToken()
	}
	return token
}

func (p *parser) dateSpaceContinues(token string) bool {
	return dateRE.MatchString(token) && len(token) == len("2006-01-02") &&
		!p.eof() && p.peek() == ' ' && p.pos+1 < len(p.data) && p.data[p.pos+1] >= '0' && p.data[p.pos+1] <= '9'
}

func (p *parser) parseBareValue(token string) (any, error) {
	switch token {
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	clean := strings.ReplaceAll(token, "_", "")
	if decIntRE.MatchString(token) {
		return p.parseBareValueDec(token, clean)
	}
	if baseIntRE.MatchString(token) {
		return p.parseBareValueBase(token, clean)
	}
	if floatRE.MatchString(token) {
		return p.parseBareValueFloat(token, clean)
	}
	if validDateTime(token) {
		return token, nil
	}
	return nil, p.fail("invalid value %q", token)
}

func (p *parser) parseBareValueDec(token, clean string) (any, error) {
	value, err := strconv.ParseInt(clean, 10, 64)
	if err != nil {
		return nil, p.fail("invalid integer %q", token)
	}
	return value, nil
}

func (p *parser) parseBareValueBase(token, clean string) (any, error) {
	sign := int64(1)
	if clean[0] == '+' || clean[0] == '-' {
		if clean[0] == '-' {
			sign = -1
		}
		clean = clean[1:]
	}
	value, err := strconv.ParseInt(clean[2:], baseIntBase(clean), 64)
	if err != nil {
		return nil, p.fail("invalid integer %q", token)
	}
	return sign * value, nil
}

func baseIntBase(clean string) int {
	switch clean[1] {
	case 'o':
		return 8
	case 'b':
		return 2
	}
	return 16
}

func (p *parser) parseBareValueFloat(token, clean string) (any, error) {
	if special, ok := specialFloat(clean); ok {
		return special, nil
	}
	value, err := strconv.ParseFloat(clean, 64)
	if err != nil {
		return nil, p.fail("invalid float %q", token)
	}
	return value, nil
}

func specialFloat(clean string) (float64, bool) {
	switch clean {
	case "+inf", "inf":
		return math.Inf(1), true
	case "-inf":
		return math.Inf(-1), true
	case "+nan", "nan", "-nan":
		return math.NaN(), true
	}
	return 0, false
}

func validDateTime(token string) bool {
	if !dateRE.MatchString(token) && !timeRE.MatchString(token) {
		return false
	}
	for _, layout := range []string{
		"2006-01-02",
		"15:04:05",
		"2006-01-02T15:04:05",
		"2006-01-02t15:04:05",
		"2006-01-02 15:04:05",
		time.RFC3339Nano,
		"2006-01-02t15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05.999999999Z07:00",
	} {
		if _, err := time.Parse(layout, token); err == nil {
			return true
		}
	}
	return false
}

var basicEscapes = map[byte]byte{
	'b': '\b', 't': '\t', 'n': '\n', 'f': '\f', 'r': '\r', '"': '"', '\\': '\\',
}

func isNewlineByte(ch byte) bool { return ch == '\r' || ch == '\n' }

func isHorizontalByte(ch byte) bool { return ch == ' ' || ch == '\t' }

func isStringControl(ch byte) bool {
	return ch < 0x20 && ch != '\t' && ch != '\r' && ch != '\n'
}

func (p *parser) hasTriple(triple string) bool {
	return p.pos+2 < len(p.data) && string(p.data[p.pos:p.pos+3]) == triple
}

func (p *parser) openString(value bool, triple string) (bool, error) {
	multiline := value && p.hasTriple(triple)
	if !multiline {
		p.pos++
		return false, nil
	}
	p.pos += 3
	if !p.eof() && isNewlineByte(p.peek()) {
		if err := p.consumeNewline(); err != nil {
			return false, err
		}
	}
	return true, nil
}

func (p *parser) parseBasicString(value bool) (string, error) {
	if p.peek() != '"' {
		return "", p.fail("expected basic string")
	}
	multiline, err := p.openString(value, `"""`)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	for !p.eof() {
		done, err := p.parseBasicStringStep(&out, multiline)
		if err != nil {
			return "", err
		}
		if done {
			return out.String(), nil
		}
	}
	if value {
		return "", p.fail("unterminated basic string")
	}
	return "", p.fail("unterminated quoted key")
}

func (p *parser) parseBasicStringClose(multiline bool, ch byte) bool {
	if multiline && p.hasTriple(`"""`) {
		p.pos += 3
		return true
	}
	if !multiline && ch == '"' {
		p.pos++
		return true
	}
	return false
}

func (p *parser) parseBasicStringStep(out *strings.Builder, multiline bool) (bool, error) {
	ch := p.peek()
	if p.parseBasicStringClose(multiline, ch) {
		return true, nil
	}
	if !multiline && isNewlineByte(ch) {
		return false, p.fail("newline in basic string")
	}
	if isStringControl(ch) {
		return false, p.fail("control character in basic string")
	}
	if ch != '\\' {
		out.WriteByte(ch)
		p.pos++
		return false, nil
	}
	p.pos++
	return false, p.parseBasicStringEscape(out, multiline)
}

func (p *parser) parseBasicStringEscape(out *strings.Builder, multiline bool) error {
	if p.eof() {
		return p.fail("unterminated escape")
	}
	if multiline && isNewlineByte(p.peek()) {
		return p.skipEscapedNewline()
	}
	escape := p.peek()
	p.pos++
	if simple, ok := basicEscapes[escape]; ok {
		out.WriteByte(simple)
		return nil
	}
	if escape == 'u' || escape == 'U' {
		return p.parseBasicStringUnicode(out, escape)
	}
	return p.fail("invalid escape \\%c", escape)
}

func (p *parser) skipEscapedNewline() error {
	if err := p.consumeNewline(); err != nil {
		return err
	}
	for !p.eof() && (isHorizontalByte(p.peek()) || isNewlineByte(p.peek())) {
		if isNewlineByte(p.peek()) {
			if err := p.consumeNewline(); err != nil {
				return err
			}
		} else {
			p.pos++
		}
	}
	return nil
}

func (p *parser) parseBasicStringUnicode(out *strings.Builder, escape byte) error {
	digits := 4
	if escape == 'U' {
		digits = 8
	}
	if p.pos+digits > len(p.data) {
		return p.fail("short Unicode escape")
	}
	value, err := strconv.ParseUint(string(p.data[p.pos:p.pos+digits]), 16, 32)
	if err != nil || !utf8.ValidRune(rune(value)) || value >= 0xD800 && value <= 0xDFFF {
		return p.fail("invalid Unicode escape")
	}
	out.WriteRune(rune(value))
	p.pos += digits
	return nil
}

func (p *parser) parseLiteralString(value bool) (string, error) {
	if p.peek() != '\'' {
		return "", p.fail("expected literal string")
	}
	multiline, err := p.openString(value, "'''")
	if err != nil {
		return "", err
	}
	start := p.pos
	for !p.eof() {
		out, done, err := p.parseLiteralStringStep(start, multiline)
		if err != nil {
			return "", err
		}
		if done {
			return out, nil
		}
	}
	if value {
		return "", p.fail("unterminated literal string")
	}
	return "", p.fail("unterminated quoted key")
}

func (p *parser) parseLiteralStringClose(start int, multiline bool) (string, bool) {
	if multiline && p.hasTriple("'''") {
		out := string(p.data[start:p.pos])
		p.pos += 3
		return out, true
	}
	if !multiline && p.peek() == '\'' {
		out := string(p.data[start:p.pos])
		p.pos++
		return out, true
	}
	return "", false
}

func (p *parser) parseLiteralStringStep(start int, multiline bool) (string, bool, error) {
	if out, closed := p.parseLiteralStringClose(start, multiline); closed {
		return out, true, nil
	}
	if !multiline && isNewlineByte(p.peek()) {
		return "", false, p.fail("newline in literal string")
	}
	if isStringControl(p.peek()) {
		return "", false, p.fail("control character in literal string")
	}
	p.pos++
	return "", false, nil
}

func (p *parser) skipArraySpace() error {
	for !p.eof() {
		switch p.peek() {
		case ' ', '\t':
			p.pos++
		case '\r', '\n':
			if err := p.consumeNewline(); err != nil {
				return err
			}
		case '#':
			p.consumeComment()
		default:
			return nil
		}
	}
	return nil
}

func (p *parser) acceptByte(want byte) bool {
	if !p.eof() && p.peek() == want {
		p.pos++
		return true
	}
	return false
}

func (p *parser) parseArray() ([]any, error) {
	p.pos++
	values := []any{}
	if err := p.skipArraySpace(); err != nil {
		return nil, err
	}
	if p.acceptByte(']') {
		return values, nil
	}
	for {
		value, err := p.parseValue(false)
		if err != nil {
			return nil, err
		}
		values = append(values, value)
		done, err := p.parseArrayNext()
		if err != nil {
			return nil, err
		}
		if done {
			return values, nil
		}
	}
}

func (p *parser) parseArrayNext() (bool, error) {
	if err := p.skipArraySpace(); err != nil {
		return false, err
	}
	if p.eof() {
		return false, p.fail("unterminated array")
	}
	if p.acceptByte(']') {
		return true, nil
	}
	if p.peek() != ',' {
		return false, p.fail("expected ',' or ']' in array")
	}
	p.pos++
	if err := p.skipArraySpace(); err != nil {
		return false, err
	}
	return p.acceptByte(']'), nil
}

func (p *parser) parseInlineTable() (map[string]any, error) {
	p.pos++
	out := map[string]any{}
	p.skipHorizontal()
	if p.acceptByte('}') {
		return out, nil
	}
	for {
		if p.eof() || isNewlineByte(p.peek()) {
			return nil, p.fail("unterminated inline table")
		}
		if err := p.parseInlineTableEntry(out); err != nil {
			return nil, err
		}
		done, err := p.parseInlineTableNext()
		if err != nil {
			return nil, err
		}
		if done {
			return out, nil
		}
	}
}

func (p *parser) parseInlineTableEntry(out map[string]any) error {
	path, err := p.parseDottedKey('=')
	if err != nil {
		return err
	}
	if p.eof() || p.peek() != '=' {
		return p.fail("expected '=' in inline table")
	}
	p.pos++
	p.skipHorizontal()
	value, err := p.parseValue(true)
	if err != nil {
		return err
	}
	if err := assign(out, path, value); err != nil {
		return p.fail("%v", err)
	}
	return nil
}

func (p *parser) parseInlineTableNext() (bool, error) {
	p.skipHorizontal()
	if p.eof() {
		return false, p.fail("unterminated inline table")
	}
	if p.acceptByte('}') {
		return true, nil
	}
	if p.peek() != ',' {
		return false, p.fail("expected ',' or '}' in inline table")
	}
	p.pos++
	p.skipHorizontal()
	if !p.eof() && p.peek() == '}' {
		return false, p.fail("trailing comma in inline table")
	}
	return false, nil
}

func (p *parser) resolveHeader(path []string, array bool) (map[string]any, error) {
	if len(path) == 0 {
		return nil, p.fail("empty table path")
	}
	if !array {
		if err := p.markExplicitTable(path); err != nil {
			return nil, err
		}
	}
	parent, err := descend(p.doc.Root, path[:len(path)-1])
	if err != nil {
		return nil, p.fail("%v", err)
	}
	name := path[len(path)-1]
	if array {
		return p.resolveHeaderArray(parent, name, path)
	}
	return p.resolveHeaderTable(parent, name, path)
}

func (p *parser) markExplicitTable(path []string) error {
	logical := strings.Join(path, "\x00")
	if _, duplicate := p.explicitTables[logical]; duplicate {
		return p.fail("duplicate table %q", strings.Join(path, "."))
	}
	p.explicitTables[logical] = struct{}{}
	return nil
}

func (p *parser) resolveHeaderArray(parent map[string]any, name string, path []string) (map[string]any, error) {
	raw, exists := parent[name]
	if !exists {
		raw = []any{}
		parent[name] = raw
	}
	entries, ok := raw.([]any)
	if !ok {
		return nil, p.fail("array-table %q conflicts with an existing value", strings.Join(path, "."))
	}
	entry := map[string]any{}
	parent[name] = append(entries, entry)
	return entry, nil
}

func (p *parser) resolveHeaderTable(parent map[string]any, name string, path []string) (map[string]any, error) {
	raw, exists := parent[name]
	if !exists {
		table := map[string]any{}
		parent[name] = table
		return table, nil
	}
	if table, ok := raw.(map[string]any); ok {
		return table, nil
	}
	if entries, ok := raw.([]any); ok && len(entries) > 0 {
		if table, ok := entries[len(entries)-1].(map[string]any); ok {
			return table, nil
		}
	}
	return nil, p.fail("table %q conflicts with an existing value", strings.Join(path, "."))
}

func descend(root map[string]any, path []string) (map[string]any, error) {
	current := root
	for _, key := range path {
		raw, exists := current[key]
		if !exists {
			next := map[string]any{}
			current[key] = next
			current = next
			continue
		}
		if next, ok := raw.(map[string]any); ok {
			current = next
			continue
		}
		if entries, ok := raw.([]any); ok && len(entries) > 0 {
			if next, ok := entries[len(entries)-1].(map[string]any); ok {
				current = next
				continue
			}
		}
		return nil, fmt.Errorf("key %q conflicts with a non-table value", key)
	}
	return current, nil
}

func assign(root map[string]any, path []string, value any) error {
	if len(path) == 0 {
		return errors.New("empty key")
	}
	parent, err := descend(root, path[:len(path)-1])
	if err != nil {
		return err
	}
	key := path[len(path)-1]
	if _, exists := parent[key]; exists {
		return fmt.Errorf("duplicate key %q", strings.Join(path, "."))
	}
	parent[key] = value
	return nil
}
