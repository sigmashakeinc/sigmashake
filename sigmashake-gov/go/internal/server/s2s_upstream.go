package server

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/voicecodec"
	"github.com/sigmashakeinc/ssg-go/internal/voicesettings"
)

const b64ChunkSize = 16000

const nvcfFunctionHeader = "NVCF-Function-Id"

const s2sRelayHostEnv = "SSG_S2S_RELAY_HOST"

func s2sRelayHost() string {
	return strings.TrimSpace(os.Getenv(s2sRelayHostEnv))
}

type voiceErrorCode string

const (
	voiceUpstreamUnauthorized     voiceErrorCode = "upstream_unauthorized"
	voiceUpstreamForbidden        voiceErrorCode = "upstream_forbidden"
	voiceUpstreamQuota            voiceErrorCode = "upstream_quota"
	voiceUpstreamUnconfigured     voiceErrorCode = "upstream_unconfigured"
	voiceUpstreamUnavailable      voiceErrorCode = "upstream_unavailable"
	voiceUpstreamRedirected       voiceErrorCode = "upstream_redirected"
	voiceUpstreamRejected         voiceErrorCode = "upstream_rejected"
	voiceUpstreamDialFailed       voiceErrorCode = "upstream_dial_failed"
	voiceUpstreamSessionError     voiceErrorCode = "upstream_session_error"
	voiceDisabled                 voiceErrorCode = "disabled"
	voiceDirectCredentialsMissing voiceErrorCode = "direct_credentials_missing"
	voiceInvalidConfiguration     voiceErrorCode = "invalid_configuration"
)

type s2sMode uint8

const (
	s2sModeInvalid s2sMode = iota
	s2sModeHosted
	s2sModeDirect
)

var (
	allowPlaintextLoopback = false

	s2sSessionReadyTimeout = 10 * time.Second
	s2sConnectEndpoint     = connectS2SEndpoint
)

type voiceCodedError struct{ code voiceErrorCode }

func (e *voiceCodedError) Error() string { return string(e.code) }

type voiceDialFailure struct {
	coded *voiceCodedError
	cause error
}

func (e *voiceDialFailure) Error() string   { return e.coded.Error() }
func (e *voiceDialFailure) Unwrap() []error { return []error{e.coded, e.cause} }

func voiceCodeFromError(err error) voiceErrorCode {
	var coded *voiceCodedError
	if errors.As(err, &coded) {
		return coded.code
	}
	return voiceUpstreamDialFailed
}

func secureEndpoint(raw string) (*url.URL, string, bool) {
	u, scheme, ok := secureEndpointParse(raw)
	if !ok {
		return nil, "", false
	}
	host, port, ok := secureEndpointAuthority(raw, u.Host)
	if !ok {
		return nil, "", false
	}
	if scheme == "ws" && !secureEndpointLoopback(host) {
		return nil, "", false
	}
	canonicalHost := strings.ToLower(host)
	origin := scheme + "://" + net.JoinHostPort(canonicalHost, secureEndpointPort(scheme, port))
	return u, origin, true
}

func secureEndpointParse(raw string) (*url.URL, string, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Opaque != "" || u.Fragment != "" {
		return nil, "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if !secureEndpointSchemeOK(scheme) {
		return nil, "", false
	}
	return u, scheme, true
}

func secureEndpointSchemeOK(scheme string) bool {
	return scheme == "wss" || (scheme == "ws" && allowPlaintextLoopback)
}

func secureEndpointAuthority(raw, parsedHost string) (host, port string, ok bool) {
	rawAuthority, ok := rawEndpointAuthority(raw)
	if !ok || parsedHost != rawAuthority {
		return "", "", false
	}
	serialized, host, port, ok := authorityGrammar(parsedHost)
	if !ok || serialized != parsedHost {
		return "", "", false
	}
	return host, port, true
}

func secureEndpointLoopback(host string) bool {
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func secureEndpointPort(scheme, port string) string {
	if port != "" {
		return port
	}
	if scheme == "wss" {
		return "443"
	}
	return "80"
}

func rawEndpointAuthority(raw string) (string, bool) {
	i := strings.Index(raw, "://")
	if i <= 0 || !strings.EqualFold(raw[:i], "wss") && !strings.EqualFold(raw[:i], "ws") {
		return "", false
	}
	rest := raw[i+3:]
	end := len(rest)
	if j := strings.IndexAny(rest, "/?#"); j >= 0 {
		end = j
	}
	if end == 0 {
		return "", false
	}
	return rest[:end], true
}

func authorityGrammar(authority string) (serialized, host, port string, ok bool) {
	if authority == "" {
		return "", "", "", false
	}
	var hostToken string
	if strings.HasPrefix(authority, "[") {
		host, port, ok = authorityBracketed(authority)
		hostToken = "[" + host + "]"
	} else {
		host, port, ok = authorityPlain(authority)
		hostToken = host
	}
	if !ok {
		return "", "", "", false
	}
	if port != "" && !validEndpointPort(port) {
		return "", "", "", false
	}
	serialized = hostToken
	if port != "" {
		serialized += ":" + port
	}
	return serialized, host, port, true
}

func authorityBracketed(authority string) (host, port string, ok bool) {
	close := strings.IndexByte(authority, ']')
	if close <= 1 {
		return "", "", false
	}
	host = authority[1:close]
	rest := authority[close+1:]
	if rest != "" {
		if !strings.HasPrefix(rest, ":") || strings.Contains(rest[1:], ":") {
			return "", "", false
		}
		port = rest[1:]
	}
	ip := net.ParseIP(host)
	if ip == nil || ip.To4() != nil {
		return "", "", false
	}
	return host, port, true
}

func authorityPlain(authority string) (host, port string, ok bool) {
	if strings.Count(authority, ":") > 1 {
		return "", "", false
	}
	if h, p, found := strings.Cut(authority, ":"); found {
		host, port = h, p
	} else {
		host = authority
	}
	if host == "" || !validIPv4OrRegName(host) {
		return "", "", false
	}
	return host, port, true
}

func validIPv4OrRegName(host string) bool {
	if ip := net.ParseIP(host); ip != nil {
		return ip.To4() != nil && ip.String() == host
	}
	if len(host) > 253 {
		return false
	}
	labels := strings.Split(host, ".")
	if len(labels) == 0 || allASCIIDigits(labels[len(labels)-1]) {
		return false
	}
	for _, label := range labels {
		if !validNRLDHLabel(label) {
			return false
		}
	}
	return true
}

func validNRLDHLabel(label string) bool {
	if len(label) < 1 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
		return false
	}
	if nrldhHyphenAtThree(label) {
		return false
	}
	for i := 0; i < len(label); i++ {
		if !nrldhCharOK(label[i]) {
			return false
		}
	}
	return true
}

func nrldhHyphenAtThree(label string) bool {
	return len(label) >= 4 && label[2] == '-' && label[3] == '-'
}

func nrldhCharOK(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-'
}

func allASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func validEndpointPort(port string) bool {
	if len(port) < 1 || len(port) > 5 || port[0] == '0' && len(port) > 1 {
		return false
	}
	if !allASCIIDigits(port) || port[0] == '0' {
		return false
	}
	n, err := strconv.Atoi(port)
	return err == nil && n >= 1 && n <= 65535
}

func classifyS2SEndpoint(st voicesettings.State) (s2sMode, string, bool) {
	u, origin, ok := secureEndpoint(st.Endpoint)
	if !ok {
		return s2sModeInvalid, "", false
	}
	relay := s2sRelayHost()
	hosted := relay != "" &&
		strings.EqualFold(u.Scheme, "wss") &&
		strings.EqualFold(u.Hostname(), relay) &&
		(u.Port() == "" || u.Port() == "443")
	switch {
	case !st.Direct && hosted:
		return s2sModeHosted, origin, true
	case st.Direct && os.Getenv("SSG_S2S_DIRECT") == "1" && !hosted:
		return s2sModeDirect, origin, true
	default:
		return s2sModeInvalid, origin, false
	}
}

type upstreamConn struct {
	ws               *discordWS
	inputSampleRate  int
	outputSampleRate int
}

type pendingS2SConn struct {
	conn   net.Conn
	br     *bufio.Reader
	u      *url.URL
	secKey string
}

func s2sTLSConfig(serverName string) *tls.Config {
	return &tls.Config{ServerName: serverName, MinVersion: tls.VersionTLS12}
}

func connectS2SEndpoint(ctx context.Context, rawURL string) (*pendingS2SConn, error) {
	u, _, ok := secureEndpoint(rawURL)
	if !ok {
		return nil, &voiceCodedError{voiceInvalidConfiguration}
	}
	port := u.Port()
	if port == "" {
		if strings.EqualFold(u.Scheme, "wss") {
			port = "443"
		} else {
			port = "80"
		}
	}
	address := net.JoinHostPort(u.Hostname(), port)
	var conn net.Conn
	var err error
	if strings.EqualFold(u.Scheme, "wss") {
		dialer := &tls.Dialer{
			NetDialer: &net.Dialer{Timeout: outboundDialTimeout, Control: outboundDialControl},
			Config:    s2sTLSConfig(u.Hostname()),
		}
		conn, err = dialer.DialContext(ctx, "tcp", address)
	} else {
		dialer := net.Dialer{Timeout: outboundDialTimeout, Control: outboundDialControl}
		conn, err = dialer.DialContext(ctx, "tcp", address)
	}
	if err != nil {
		return nil, &voiceDialFailure{coded: &voiceCodedError{voiceUpstreamDialFailed}, cause: err}
	}
	keyBytes := make([]byte, 16)
	if _, err := rand.Read(keyBytes); err != nil {
		_ = conn.Close()
		return nil, &voiceCodedError{voiceUpstreamDialFailed}
	}
	return &pendingS2SConn{
		conn:   conn,
		br:     bufio.NewReader(conn),
		u:      u,
		secKey: base64.StdEncoding.EncodeToString(keyBytes),
	}, nil
}

func (p *pendingS2SConn) close() {
	if p != nil && p.conn != nil {
		_ = p.conn.Close()
	}
}

func s2sWSDial(_ context.Context, rawURL string, _ map[string]string) (*discordWS, error) {
	if _, _, ok := secureEndpoint(rawURL); !ok {
		return nil, &voiceCodedError{voiceInvalidConfiguration}
	}
	return nil, errors.New("s2s: ungated legacy dial disabled")
}

func dialUpstream(_ context.Context, st voicesettings.State, bearer string, _ bool, _ string) (*upstreamConn, error) {
	if st.Endpoint == "" {
		return nil, errors.New("s2s: endpoint not configured")
	}
	if bearer == "" {
		return nil, errors.New("s2s: no credential")
	}
	return nil, errors.New("s2s: ungated legacy dial disabled")
}

func (p *pendingS2SConn) writeUpgradeRequestChecked2s(bearer string, st voicesettings.State, mode s2sMode) error {
	if bearer == "" && mode != s2sModeHosted {
		return &voiceCodedError{voiceUpstreamUnconfigured}
	}
	extra := map[string]string{}
	if bearer != "" {
		extra["Authorization"] = "Bearer " + bearer
	}
	if mode == s2sModeDirect && st.NvcfFunctionId != "" {
		extra[nvcfFunctionHeader] = st.NvcfFunctionId
	}
	path := p.u.RequestURI()
	if path == "" {
		path = "/"
	}
	var b strings.Builder
	b.WriteString("GET " + path + " HTTP/1.1\r\n")
	b.WriteString("Host: " + p.u.Host + "\r\n")
	b.WriteString("Upgrade: websocket\r\n")
	b.WriteString("Connection: Upgrade\r\n")
	b.WriteString("Sec-WebSocket-Key: " + p.secKey + "\r\n")
	b.WriteString("Sec-WebSocket-Version: 13\r\n")
	for _, k := range sortedKeys(extra) {
		b.WriteString(k + ": " + extra[k] + "\r\n")
	}
	b.WriteString("\r\n")
	if err := p.conn.SetWriteDeadline(voiceNow().Add(2 * time.Second)); err != nil {
		return &voiceCodedError{voiceUpstreamDialFailed}
	}
	request := []byte(b.String())
	if n, err := p.conn.Write(request); err != nil || n != len(request) {
		return &voiceCodedError{voiceUpstreamDialFailed}
	}
	return nil
}

func (p *pendingS2SConn) finishUpgrade(st voicesettings.State, instructions string) (*upstreamConn, error) {
	_ = p.conn.SetWriteDeadline(time.Time{})
	if err := p.conn.SetReadDeadline(voiceNow().Add(10 * time.Second)); err != nil {
		p.close()
		return nil, &voiceCodedError{voiceUpstreamDialFailed}
	}
	resp, err := http.ReadResponse(p.br, &http.Request{Method: http.MethodGet})
	if err != nil {
		p.close()
		return nil, &voiceCodedError{voiceUpstreamDialFailed}
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		code := mapUpstreamHTTPStatus(resp)
		_ = resp.Body.Close()
		p.close()
		return nil, &voiceCodedError{code}
	}
	_ = resp.Body.Close()
	if resp.Header.Get("Sec-WebSocket-Accept") != wsAcceptKey(p.secKey) {
		p.close()
		return nil, &voiceCodedError{voiceUpstreamDialFailed}
	}
	_ = p.conn.SetReadDeadline(time.Time{})
	uc := &upstreamConn{
		ws:               &discordWS{conn: p.conn, br: p.br},
		inputSampleRate:  st.InputSampleRate,
		outputSampleRate: st.OutputSampleRate,
	}
	if err := uc.sendSessionUpdate(instructions); err != nil {
		uc.close()
		return nil, &voiceCodedError{voiceUpstreamDialFailed}
	}
	if err := uc.awaitSessionCreated(); err != nil {
		uc.close()
		return nil, err
	}
	return uc, nil
}

func mapUpstreamHTTPStatus(resp *http.Response) voiceErrorCode {
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return voiceUpstreamUnauthorized
	case http.StatusForbidden:
		return voiceUpstreamForbidden
	case http.StatusTooManyRequests:
		return voiceUpstreamQuota
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return voiceUpstreamRedirected
	}
	if resp.StatusCode == http.StatusServiceUnavailable {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
		if responseHasCode(body, "relay_not_configured") {
			return voiceUpstreamUnconfigured
		}
		return voiceUpstreamUnavailable
	}
	if resp.StatusCode >= 500 {
		return voiceUpstreamUnavailable
	}
	if resp.StatusCode >= 400 {
		log.Printf("[voice/s2s] upstream handshake rejected: status=%d", resp.StatusCode)
		return voiceUpstreamRejected
	}
	return voiceUpstreamDialFailed
}

func responseHasCode(body []byte, want string) bool {
	var decoded any
	if json.Unmarshal(body, &decoded) != nil {
		return false
	}
	return responseHasCodeWalk(decoded, want)
}

func responseHasCodeWalk(v any, want string) bool {
	switch x := v.(type) {
	case map[string]any:
		return responseHasCodeMap(x, want)
	case []any:
		return responseHasCodeList(x, want)
	}
	return false
}

func responseHasCodeMap(x map[string]any, want string) bool {
	for k, child := range x {
		if (k == "code" || k == "error") && child == want {
			return true
		}
		if responseHasCodeWalk(child, want) {
			return true
		}
	}
	return false
}

func responseHasCodeList(x []any, want string) bool {
	for _, child := range x {
		if responseHasCodeWalk(child, want) {
			return true
		}
	}
	return false
}

func (u *upstreamConn) awaitSessionCreated() error {
	if err := u.ws.conn.SetReadDeadline(voiceNow().Add(s2sSessionReadyTimeout)); err != nil {
		return &voiceCodedError{voiceUpstreamDialFailed}
	}
	defer func() { _ = u.ws.conn.SetReadDeadline(time.Time{}) }()
	opcode, raw, err := readUpstreamDataMessage(u.ws)
	if err != nil {
		return &voiceCodedError{voiceUpstreamDialFailed}
	}
	if opcode != wsOpText {
		log.Printf("[voice/s2s] upstream first frame was not a text frame: opcode=%d", opcode)
		return &voiceCodedError{voiceUpstreamRejected}
	}
	var frame map[string]any
	if json.Unmarshal(raw, &frame) != nil {
		return &voiceCodedError{voiceUpstreamRejected}
	}
	typ, _ := frame["type"].(string)
	if typ == "session.created" {
		return nil
	}
	topCode, _ := frame["code"].(string)
	var errType, errCode string
	if errObj, ok := frame["error"].(map[string]any); ok {
		errType, _ = errObj["type"].(string)
		errCode, _ = errObj["code"].(string)
	}
	log.Printf("[voice/s2s] upstream first frame was not session.created: type=%q code=%q error.type=%q error.code=%q",
		typ, topCode, errType, errCode)
	if strings.HasPrefix(typ, "error") {
		if code, ok := frame["code"].(string); ok {
			switch voiceErrorCode(code) {
			case voiceUpstreamUnauthorized, voiceUpstreamForbidden, voiceUpstreamQuota,
				voiceUpstreamUnconfigured, voiceUpstreamUnavailable, voiceUpstreamRedirected,
				voiceUpstreamRejected, voiceUpstreamDialFailed:
				return &voiceCodedError{voiceErrorCode(code)}
			}
		}
		return &voiceCodedError{voiceUpstreamSessionError}
	}
	return &voiceCodedError{voiceUpstreamRejected}
}

func readUpstreamDataMessage(c *discordWS) (byte, []byte, error) {
	var msg []byte
	var messageOpcode byte
	for {
		fin, opcode, payload, err := readUpstreamFrame(c, len(msg))
		if err != nil {
			return 0, nil, err
		}
		isData, err := upstreamFrameControl(c, opcode, payload)
		if err != nil {
			return 0, nil, err
		}
		if !isData {
			continue
		}
		msg, messageOpcode, err = upstreamAppendData(msg, messageOpcode, opcode, payload)
		if err != nil {
			return 0, nil, err
		}
		if fin && messageOpcode != 0 {
			return messageOpcode, msg, nil
		}
	}
}

func readUpstreamFrame(c *discordWS, have int) (fin bool, opcode byte, payload []byte, err error) {
	h := make([]byte, 2)
	if _, err := io.ReadFull(c.br, h); err != nil {
		return false, 0, nil, err
	}
	fin = h[0]&0x80 != 0
	opcode = h[0] & 0x0f
	masked := h[1]&0x80 != 0
	ln, err := readUpstreamFrameLen(c, int(h[1]&0x7f))
	if err != nil {
		return false, 0, nil, err
	}
	if ln < 0 || ln > wsMaxMessageBytes || have+ln > wsMaxMessageBytes {
		return false, 0, nil, errors.New("s2s: upstream message too large")
	}
	payload, err = readUpstreamFramePayload(c, masked, ln)
	if err != nil {
		return false, 0, nil, err
	}
	return fin, opcode, payload, nil
}

func readUpstreamFrameLen(c *discordWS, ln int) (int, error) {
	switch ln {
	case 126:
		var ext [2]byte
		if _, err := io.ReadFull(c.br, ext[:]); err != nil {
			return 0, err
		}
		ln = int(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err := io.ReadFull(c.br, ext[:]); err != nil {
			return 0, err
		}
		ln64 := binary.BigEndian.Uint64(ext[:])
		if ln64 > wsMaxMessageBytes {
			return 0, errors.New("s2s: upstream frame too large")
		}
		ln = int(ln64)
	}
	return ln, nil
}

func readUpstreamFramePayload(c *discordWS, masked bool, ln int) ([]byte, error) {
	var mask [4]byte
	if masked {
		if _, err := io.ReadFull(c.br, mask[:]); err != nil {
			return nil, err
		}
	}
	payload := make([]byte, ln)
	if _, err := io.ReadFull(c.br, payload); err != nil {
		return nil, err
	}
	if masked {
		payload = wsMask(payload, mask)
	}
	return payload, nil
}

func upstreamFrameControl(c *discordWS, opcode byte, payload []byte) (bool, error) {
	switch opcode {
	case wsOpPing:
		_ = c.writePong(payload)
		return false, nil
	case wsOpClose:
		return false, io.EOF
	case wsOpText, wsOpBinary, wsOpContinuation:
		return true, nil
	}
	return false, nil
}

func upstreamAppendData(msg []byte, messageOpcode, opcode byte, payload []byte) ([]byte, byte, error) {
	if opcode == wsOpContinuation {
		if messageOpcode == 0 {
			return nil, 0, errors.New("s2s: unexpected continuation")
		}
	} else {
		if len(msg) != 0 {
			return nil, 0, errors.New("s2s: overlapping upstream message")
		}
		messageOpcode = opcode
	}
	return append(msg, payload...), messageOpcode, nil
}

func sortedKeys(m map[string]string) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

func (u *upstreamConn) sendSessionUpdate(instructions string) error {
	return u.sendJSON(map[string]any{
		"type":    "session.update",
		"session": map[string]any{"instructions": instructions},
	})
}

func (u *upstreamConn) appendAudio(f32 []byte) error {
	rate := u.inputSampleRate
	if rate <= 0 {
		rate = voicesettings.DefaultInputSampleRate
	}
	b64In := voicecodec.EncodeInput(f32)
	pcm, err := base64.StdEncoding.DecodeString(b64In)
	if err != nil {
		return err
	}
	pcm = voicecodec.ResampleLinear(pcm, 16000, rate)
	b64 := base64.StdEncoding.EncodeToString(pcm)
	return u.sendAudioChunks(b64)
}

func (u *upstreamConn) appendPCM16Base64(b64 string) error {
	return u.sendAudioChunks(b64)
}

func (u *upstreamConn) sendAudioChunks(b64 string) error {
	if b64 == "" {
		return nil
	}
	for start := 0; start < len(b64); start += b64ChunkSize {
		end := start + b64ChunkSize
		if end > len(b64) {
			end = len(b64)
		}
		if err := u.sendJSON(map[string]any{
			"type":  "input_audio_buffer.append",
			"audio": b64[start:end],
		}); err != nil {
			return err
		}
	}
	return nil
}

func (u *upstreamConn) commit(turnMode string) error {
	if err := u.sendJSON(map[string]any{"type": "input_audio_buffer.commit"}); err != nil {
		return err
	}
	if turnMode == "manual" {
		return u.sendJSON(map[string]any{"type": "response.create"})
	}
	return nil
}

func (u *upstreamConn) createResponse() error {
	return u.sendJSON(map[string]any{"type": "response.create"})
}

func (u *upstreamConn) sendJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return u.ws.writeText(b)
}

func (u *upstreamConn) readEvent() (map[string]any, error) {
	raw, err := u.ws.readMessage()
	if err != nil {
		return nil, err
	}
	var ev map[string]any
	if err := json.Unmarshal(raw, &ev); err != nil {
		return map[string]any{}, nil
	}
	return ev, nil
}

func (u *upstreamConn) close() {
	if u != nil && u.ws != nil {
		u.ws.close()
	}
}

type upstreamControl struct {
	kind     string
	text     string
	phase    string
	audioF32 []byte
}

func classifyUpstreamEvent(ev map[string]any) upstreamControl {
	typ, _ := ev["type"].(string)
	switch typ {
	case "session.created":
		return upstreamControl{}

	case "response.output_audio.delta":
		return classifyUpstreamAudioDelta(ev)

	case "response.output_audio_transcript.delta", "response.output_text.delta":
		delta, _ := ev["delta"].(string)
		return upstreamControl{kind: "agent_transcript", text: delta}

	case "response.output_audio_transcript.done", "response.output_text.done":
		text := firstNonEmptyString(ev["transcript"], ev["text"])
		return upstreamControl{kind: "agent_transcript", text: text}

	case "conversation.item.input_audio_transcription.completed":
		text, _ := ev["transcript"].(string)
		return upstreamControl{kind: "user_transcript", text: text}

	case "response.done":
		return upstreamControl{kind: "phase", phase: "listening"}

	case "error":
		return classifyUpstreamError(ev)

	default:
		if strings.HasPrefix(typ, "error") {
			return upstreamControl{kind: "error"}
		}
		return upstreamControl{}
	}
}

func classifyUpstreamAudioDelta(ev map[string]any) upstreamControl {
	delta, _ := ev["delta"].(string)
	if delta == "" {
		return upstreamControl{kind: "phase", phase: "speaking"}
	}
	f32, err := voicecodec.DecodeOutput(delta)
	if err != nil {
		return upstreamControl{kind: "phase", phase: "speaking"}
	}
	return upstreamControl{kind: "phase", phase: "speaking", audioF32: f32}
}

func classifyUpstreamError(ev map[string]any) upstreamControl {
	etype, ecode := "unknown", "unknown"
	if e, ok := ev["error"].(map[string]any); ok {
		if v, ok := e["type"].(string); ok && v != "" {
			etype = v
		}
		if v, ok := e["code"].(string); ok && v != "" {
			ecode = v
		}
	}
	return upstreamControl{kind: "error", text: "type=" + etype + " code=" + ecode}
}

func firstNonEmptyString(vals ...any) string {
	for _, v := range vals {
		if s, ok := v.(string); ok && s != "" {
			return s
		}
	}
	return ""
}

const outboundDialTimeout = 10 * time.Second

func outboundDialControl(network, address string, c syscall.RawConn) error {
	if err := auditSinkDialControl(network, address, c); err != nil {
		return err
	}
	host, _, _ := net.SplitHostPort(address)
	ip, _ := netip.ParseAddr(host)
	if ip = ip.Unmap(); ip.IsUnspecified() || ip.IsMulticast() {
		return errAuditSinkBlockedAddr
	}
	return nil
}

func outboundGuardedClient(timeout time.Duration) *http.Client {
	tr := auditSinkTransport()
	tr.DialContext = (&net.Dialer{
		Timeout:   outboundDialTimeout,
		KeepAlive: 30 * time.Second,
		Control:   outboundDialControl,
	}).DialContext
	return &http.Client{
		Timeout:       timeout,
		Transport:     tr,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
