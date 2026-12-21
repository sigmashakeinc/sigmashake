package chatbridge

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/wsclient"
)

const (
	intentGuilds         = 1 << 0
	intentGuildMessages  = 1 << 9
	intentDirectMessages = 1 << 12
	intentMessageContent = 1 << 15

	discordGatewayURL = "wss://gateway.discord.gg/?v=10&encoding=json"
	discordRESTBase   = "https://discord.com/api/v10"
	discordUserAgent  = "DiscordBot (https://sigmashake.com, 1)"

	noContentDetail = "enable Message Content intent in the Developer Portal, or @mention the bot"
)

type DiscordOptions struct {
	GatewayURL          string
	RESTBase            string
	HTTPClient          *http.Client
	Bus                 *EventBus
	ReconnectMin        time.Duration
	ReconnectMax        time.Duration
	InvalidSessionDelay time.Duration
	MaxRetries          int
	AuditRetryDelay     time.Duration
}

type Discord struct {
	token string
	opts  DiscordOptions
	http  *http.Client

	mu        sync.Mutex
	status    ConnStatus
	botID     string
	session   string
	resumeURL string
	noContent bool
	onIA      func(Interaction)
	iaSem     chan struct{}

	threadNames map[string]string
	renameSem   chan struct{}
	auditUsed   map[string]uint64
	auditWarned atomic.Bool

	seq      atomic.Int64
	acked    atomic.Bool
	rateHook atomic.Pointer[func(time.Duration)]
}

type discordFatal struct{ msg string }

func (e *discordFatal) Error() string { return e.msg }

var errDiscordReconnect = errors.New("discord: reconnect requested")

func NewDiscord(cfg Config, opts DiscordOptions) *Discord {
	if opts.GatewayURL == "" {
		opts.GatewayURL = discordGatewayURL
	}
	if opts.RESTBase == "" {
		opts.RESTBase = discordRESTBase
	}
	if opts.ReconnectMin <= 0 {
		opts.ReconnectMin = time.Second
	}
	if opts.ReconnectMax <= 0 {
		opts.ReconnectMax = time.Minute
	}
	if opts.MaxRetries <= 0 {
		opts.MaxRetries = 3
	}
	hc := opts.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 15 * time.Second}
	}
	d := &Discord{token: cfg.Discord.BotToken, opts: opts, http: hc, iaSem: make(chan struct{}, maxInteractionWorkers),
		threadNames: map[string]string{}, auditUsed: map[string]uint64{}, renameSem: make(chan struct{}, maxRenameLookups)}
	d.seq.Store(-1)
	d.setStatus(StateDisconnected, "")
	return d
}

func (d *Discord) Name() string { return "discord" }

func (d *Discord) Status() ConnStatus {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.status
}

func (d *Discord) setStatus(state, detail string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.status.State != state || d.status.Detail != detail {
		d.status = ConnStatus{State: state, Detail: detail, Since: time.Now()}
	}
}

func (d *Discord) setConnected() {
	d.mu.Lock()
	nc := d.noContent
	d.mu.Unlock()
	if nc {
		d.setStatus(StateDegraded, noContentDetail)
		return
	}
	d.setStatus(StateConnected, "")
}

func safeErr(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	return err.Error()
}

func (d *Discord) Run(ctx context.Context, in chan<- Inbound) error {
	if d.token == "" {
		d.setStatus(StateDisconnected, "no bot token configured")
		return &discordFatal{"discord: no bot token configured"}
	}
	backoff := d.opts.ReconnectMin
	for ctx.Err() == nil {
		d.setStatus(StateConnecting, "")
		start := time.Now()
		err := d.connectOnce(ctx, in)
		if ctx.Err() != nil {
			d.setStatus(StateDisconnected, "")
			return nil
		}
		var fatal *discordFatal
		if errors.As(err, &fatal) {
			d.setStatus(StateDisconnected, fatal.msg)
			return err
		}
		if !errors.Is(err, errDiscordReconnect) {
			d.setStatus(StateDisconnected, "reconnecting: "+safeErr(err))
		}
		if time.Since(start) > 30*time.Second {
			backoff = d.opts.ReconnectMin
		}
		if sleepCtx(ctx, backoff) != nil {
			return nil
		}
		if backoff *= 2; backoff > d.opts.ReconnectMax {
			backoff = d.opts.ReconnectMax
		}
	}
	return nil
}

type gwFrame struct {
	Op int             `json:"op"`
	S  *int64          `json:"s"`
	T  string          `json:"t"`
	D  json.RawMessage `json:"d"`
}

type gwSession struct {
	conn      *wsclient.Conn
	session   string
	noContent bool
	canResume bool
	hbDone    chan struct{}
}

func (d *Discord) connectOnce(ctx context.Context, in chan<- Inbound) error {
	d.mu.Lock()
	session, resumeURL, noContent := d.session, d.resumeURL, d.noContent
	d.mu.Unlock()
	dialURL := d.opts.GatewayURL
	canResume := session != "" && resumeURL != ""
	if canResume {
		dialURL = resumeURL
	}
	conn, err := wsclient.Dial(ctx, dialURL)
	if err != nil {
		return err
	}
	defer conn.Close()
	stopCtx := make(chan struct{})
	defer close(stopCtx)
	go func() {
		select {
		case <-ctx.Done():
			conn.Close()
		case <-stopCtx:
		}
	}()
	gs := &gwSession{conn: conn, session: session, noContent: noContent, canResume: canResume, hbDone: make(chan struct{})}
	defer close(gs.hbDone)

	for {
		f, ok, err := d.readFrame(conn)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if err := d.handleFrame(ctx, gs, f, in); err != nil {
			return err
		}
	}
}

func (d *Discord) readFrame(conn *wsclient.Conn) (f gwFrame, ok bool, err error) {
	_ = conn.SetReadDeadline(time.Now().Add(70 * time.Second))
	payload, err := conn.ReadMessage()
	if err != nil {
		return f, false, d.classifyClose(err)
	}
	if json.Unmarshal(payload, &f) != nil {
		return f, false, nil
	}
	if f.S != nil {
		d.seq.Store(*f.S)
	}
	return f, true, nil
}

func (d *Discord) handleFrame(ctx context.Context, gs *gwSession, f gwFrame, in chan<- Inbound) error {
	switch f.Op {
	case 10:
		d.onHello(ctx, gs, f.D)
	case 11:
		d.acked.Store(true)
	case 1:
		d.beat(gs.conn)
	case 7:
		return errDiscordReconnect
	case 9:
		return d.onInvalidSession(ctx, gs, f.D)
	case 0:
		d.dispatch(ctx, f.T, f.D, in)
	}
	return nil
}

func (d *Discord) onHello(ctx context.Context, gs *gwSession, raw json.RawMessage) {
	var h struct {
		HeartbeatInterval int `json:"heartbeat_interval"`
	}
	_ = json.Unmarshal(raw, &h)
	interval := time.Duration(h.HeartbeatInterval) * time.Millisecond
	if interval <= 0 {
		interval = 41250 * time.Millisecond
	}
	go d.heartbeat(ctx, gs.conn, interval, gs.hbDone)
	d.resumeOrIdentify(gs)
}

func (d *Discord) onInvalidSession(ctx context.Context, gs *gwSession, raw json.RawMessage) error {
	var resumable bool
	_ = json.Unmarshal(raw, &resumable)
	if !resumable {
		d.mu.Lock()
		d.session, d.resumeURL = "", ""
		d.mu.Unlock()
		gs.canResume = false
	}
	if err := sleepCtx(ctx, d.invalidSessionDelay()); err != nil {
		return err
	}
	d.resumeOrIdentify(gs)
	return nil
}

func (d *Discord) resumeOrIdentify(gs *gwSession) {
	if gs.canResume {
		d.send(gs.conn, map[string]any{"op": 6, "d": map[string]any{
			"token": d.token, "session_id": gs.session, "seq": d.seqOrNil()}})
		return
	}
	d.identify(gs.conn, gs.noContent)
}

func (d *Discord) invalidSessionDelay() time.Duration {
	if d.opts.InvalidSessionDelay > 0 {
		return d.opts.InvalidSessionDelay
	}
	var b [2]byte
	_, _ = rand.Read(b[:])
	return 1500*time.Millisecond + time.Duration(binary.BigEndian.Uint16(b[:])%2000)*time.Millisecond
}

func (d *Discord) classifyClose(err error) error {
	var ce *wsclient.CloseError
	if !errors.As(err, &ce) {
		return err
	}
	switch ce.Code {
	case 4014:
		d.mu.Lock()
		first := !d.noContent
		d.noContent, d.session, d.resumeURL = true, "", ""
		d.mu.Unlock()
		d.setStatus(StateDegraded, noContentDetail)
		if first {
			return errDiscordReconnect
		}
		return &discordFatal{"discord: gateway rejected intents (4014) even without MESSAGE_CONTENT"}
	case 4004:
		return &discordFatal{"discord: authentication failed (check the bot token)"}
	case 4010, 4011, 4012, 4013:
		return &discordFatal{fmt.Sprintf("discord: gateway refused the connection (code %d)", ce.Code)}
	case 4007, 4009:
		d.mu.Lock()
		d.session, d.resumeURL = "", ""
		d.mu.Unlock()
	}
	return err
}

func (d *Discord) seqOrNil() any {
	if s := d.seq.Load(); s >= 0 {
		return s
	}
	return nil
}

func (d *Discord) send(c *wsclient.Conn, v any) {
	b, err := json.Marshal(v)
	if err == nil {
		_ = c.WriteText(b)
	}
}

func (d *Discord) beat(c *wsclient.Conn) {
	d.send(c, map[string]any{"op": 1, "d": d.seqOrNil()})
}

func (d *Discord) identify(c *wsclient.Conn, noContent bool) {
	intents := intentGuilds | intentGuildMessages | intentDirectMessages
	if !noContent {
		intents |= intentMessageContent
	}
	d.send(c, map[string]any{"op": 2, "d": map[string]any{
		"token":   d.token,
		"intents": intents,
		"properties": map[string]any{
			"os": "linux", "browser": "ssg-chatbridge", "device": "ssg-chatbridge",
		},
	}})
}

func (d *Discord) heartbeat(ctx context.Context, c *wsclient.Conn, interval time.Duration, done <-chan struct{}) {
	var b [2]byte
	_, _ = rand.Read(b[:])
	first := time.Duration(float64(interval) * float64(binary.BigEndian.Uint16(b[:])) / 65536)
	select {
	case <-done:
		return
	case <-ctx.Done():
		return
	case <-time.After(first):
	}
	d.acked.Store(true)
	d.beat(c)
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-done:
			return
		case <-ctx.Done():
			return
		case <-t.C:
			if !d.acked.Swap(false) {
				c.Close()
				return
			}
			d.beat(c)
		}
	}
}

type discordMessage struct {
	ID        string `json:"id"`
	ChannelID string `json:"channel_id"`
	Content   string `json:"content"`
	Author    struct {
		ID       string `json:"id"`
		Username string `json:"username"`
		Bot      bool   `json:"bot"`
	} `json:"author"`
	Mentions []struct {
		ID string `json:"id"`
	} `json:"mentions"`
}

func (d *Discord) dispatch(ctx context.Context, t string, raw json.RawMessage, in chan<- Inbound) {
	switch t {
	case "READY":
		d.onReady(raw)
	case "RESUMED":
		d.setConnected()
	case "THREAD_UPDATE":
		d.onThreadUpdate(ctx, raw, in)
	case "INTERACTION_CREATE":
		d.dispatchInteraction(raw)
	case "MESSAGE_CREATE":
		d.onMessageCreate(ctx, raw, in)
	}
}

func (d *Discord) onReady(raw json.RawMessage) {
	var r struct {
		SessionID        string `json:"session_id"`
		ResumeGatewayURL string `json:"resume_gateway_url"`
		User             struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	_ = json.Unmarshal(raw, &r)
	d.mu.Lock()
	d.botID, d.session = r.User.ID, r.SessionID
	if r.ResumeGatewayURL != "" {
		d.resumeURL = r.ResumeGatewayURL + "?v=10&encoding=json"
	}
	d.mu.Unlock()
	d.setConnected()
}

func (d *Discord) onThreadUpdate(ctx context.Context, raw json.RawMessage, in chan<- Inbound) {
	var th struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		ParentID string `json:"parent_id"`
		GuildID  string `json:"guild_id"`
	}
	if json.Unmarshal(raw, &th) != nil || th.ID == "" || th.Name == "" || !d.nameChanged(th.ID, th.Name) {
		return
	}
	arrived := time.Now()
	select {
	case d.renameSem <- struct{}{}:
	default:
		return
	}
	go func() {
		defer func() { <-d.renameSem }()
		if actor := d.renameActor(ctx, th.GuildID, th.ID, th.Name, arrived); actor != "" {
			sendInbound(ctx, in, Inbound{Provider: "discord", ChannelID: th.ParentID, ThreadID: th.ID, UserID: actor, Text: th.Name, Kind: KindThreadRename})
		}
	}()
}

func (d *Discord) nameChanged(threadID, name string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.threadNames[threadID] == name {
		return false
	}
	d.storeNameLocked(threadID, name)
	return true
}

func (d *Discord) reserveName(threadID, name string) (prev string, had bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	prev, had = d.threadNames[threadID]
	d.storeNameLocked(threadID, name)
	return prev, had
}

func (d *Discord) releaseName(threadID, name, prev string, had bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.threadNames[threadID] != name {
		return
	}
	if had {
		d.threadNames[threadID] = prev
		return
	}
	delete(d.threadNames, threadID)
}

func (d *Discord) storeNameLocked(threadID, name string) {
	if len(d.threadNames) >= maxThreadNames {
		d.threadNames = map[string]string{}
	}
	d.threadNames[threadID] = name
}

const (
	maxThreadNames       = 4096
	maxRenameLookups     = 4
	discordAuditThreadUp = 111
	auditAttempts        = 3
	auditMaxAge          = 2 * time.Minute
	auditArrivalSlack    = 10 * time.Second
	discordEpochMs       = 1420070400000
)

type auditEntry struct {
	ID       string `json:"id"`
	TargetID string `json:"target_id"`
	UserID   string `json:"user_id"`
	Changes  []struct {
		Key      string `json:"key"`
		NewValue any    `json:"new_value"`
	} `json:"changes"`
}

func (d *Discord) renameActor(ctx context.Context, guildID, threadID, name string, arrived time.Time) string {
	if guildID == "" {
		return ""
	}
	path := "/guilds/" + url.PathEscape(guildID) + "/audit-logs?action_type=" + strconv.Itoa(discordAuditThreadUp) + "&limit=25"
	for attempt := 0; attempt < auditAttempts; attempt++ {
		if attempt > 0 && sleepCtx(ctx, d.auditDelay()) != nil {
			return ""
		}
		var out struct {
			Entries []auditEntry `json:"audit_log_entries"`
		}
		if err := d.restReq(ctx, http.MethodGet, path, path, nil, &out); err != nil {
			d.warnAuditOnce(err)
			return ""
		}
		d.mu.Lock()
		after := d.auditUsed[threadID]
		d.mu.Unlock()
		if actor, id := renameActorIn(out.Entries, threadID, name, time.Now(), arrived, after); actor != "" {
			return d.acceptRename(threadID, actor, id)
		}
	}
	return ""
}

func (d *Discord) acceptRename(threadID, actor string, id uint64) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.auditUsed[threadID] >= id {
		return ""
	}
	if len(d.auditUsed) >= maxThreadNames {
		d.auditUsed = map[string]uint64{}
	}
	d.auditUsed[threadID] = id
	if actor == d.botID {
		return ""
	}
	return actor
}

func renameActorIn(entries []auditEntry, threadID, name string, now, arrived time.Time, after uint64) (string, uint64) {
	for _, e := range entries {
		if e.TargetID != threadID || !renamedTo(e, name) {
			continue
		}
		id, ok := parseSnowflake(e.ID)
		if !ok || id <= after {
			continue
		}
		if at := snowflakeTime(id); now.Sub(at) <= auditMaxAge && !at.Before(arrived.Add(-auditArrivalSlack)) {
			return e.UserID, id
		}
	}
	return "", 0
}

func renamedTo(e auditEntry, name string) bool {
	for _, c := range e.Changes {
		if v, _ := c.NewValue.(string); c.Key == "name" && v == name {
			return true
		}
	}
	return false
}

func parseSnowflake(id string) (uint64, bool) {
	n, err := strconv.ParseUint(id, 10, 64)
	return n, err == nil
}

func snowflakeTime(id uint64) time.Time {
	return time.UnixMilli(int64(id>>22) + discordEpochMs)
}

func (d *Discord) auditDelay() time.Duration {
	if d.opts.AuditRetryDelay > 0 {
		return d.opts.AuditRetryDelay
	}
	return time.Second
}

func (d *Discord) warnAuditOnce(err error) {
	if d.auditWarned.CompareAndSwap(false, true) {
		d.opts.Bus.Publish(Event{Kind: EvError, Provider: "discord",
			Text: "thread rename ignored: cannot read the audit log (the bot needs the View Audit Log permission): " + err.Error()})
	}
}

func (d *Discord) onMessageCreate(ctx context.Context, raw json.RawMessage, in chan<- Inbound) {
	var m discordMessage
	if json.Unmarshal(raw, &m) != nil || m.Author.Bot || m.ChannelID == "" {
		return
	}
	d.mu.Lock()
	bot := d.botID
	d.mu.Unlock()
	if m.Author.ID == bot && bot != "" {
		return
	}
	sendInbound(ctx, in, Inbound{Provider: "discord", ChannelID: m.ChannelID, ThreadID: m.ChannelID, MessageID: m.ID,
		UserID: m.Author.ID, UserName: m.Author.Username, Text: m.Content, MentionsBot: m.mentionsBot(bot)})
}

func (m *discordMessage) mentionsBot(bot string) bool {
	if bot == "" {
		return false
	}
	if strings.Contains(m.Content, "<@"+bot+">") || strings.Contains(m.Content, "<@!"+bot+">") {
		return true
	}
	for _, u := range m.Mentions {
		if u.ID == bot {
			return true
		}
	}
	return false
}

func sendInbound(ctx context.Context, in chan<- Inbound, msg Inbound) {
	select {
	case in <- msg:
	case <-ctx.Done():
	}
}

func (d *Discord) rest(ctx context.Context, path string, body, out any) error {
	return d.restReq(ctx, http.MethodPost, path, path, body, out)
}

func (d *Discord) restReq(ctx context.Context, method, path, label string, body, out any) error {
	var raw []byte
	if body != nil {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			return err
		}
	}
	for attempt := 0; ; attempt++ {
		status, hdr, data, err := d.restOnce(ctx, method, path, raw)
		if err != nil {
			return err
		}
		if status == http.StatusTooManyRequests {
			wait := retryAfter(data, hdr)
			d.noteRateLimit(wait)
			if attempt < d.opts.MaxRetries {
				d.opts.Bus.Publish(Event{Kind: EvRatelimit, Provider: "discord", Text: "discord 429, retry in " + wait.String()})
				if err := sleepCtx(ctx, wait); err != nil {
					return err
				}
				continue
			}
		}
		return restResult(label, status, data, out)
	}
}

func (d *Discord) restOnce(ctx context.Context, method, path string, raw []byte) (int, http.Header, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, d.opts.RESTBase+path, bytes.NewReader(raw))
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("Authorization", "Bot "+d.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", discordUserAgent)
	resp, err := d.http.Do(req)
	if err != nil {
		return 0, nil, nil, errors.New(safeErr(err))
	}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
	return resp.StatusCode, resp.Header, data, nil
}

func restResult(label string, status int, data []byte, out any) error {
	if status/100 != 2 {
		detail := strings.Join(strings.Fields(string(data)), " ")
		if r := []rune(detail); len(r) > 160 {
			detail = string(r[:160]) + "…"
		}
		return &DiscordAPIError{Path: label, Status: status, Code: discordErrCode(data), Detail: detail}
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

const discordCodeUnknownChannel = 10003

type DiscordAPIError struct {
	Path   string
	Status int
	Code   int
	Detail string
}

func (e *DiscordAPIError) Error() string {
	return fmt.Sprintf("discord REST %s: HTTP %d %s", e.Path, e.Status, e.Detail)
}

func discordErrCode(body []byte) int {
	var j struct {
		Code int `json:"code"`
	}
	if json.Unmarshal(body, &j) != nil {
		return 0
	}
	return j.Code
}

func IsUnknownChannel(err error) bool {
	var de *DiscordAPIError
	return errors.As(err, &de) && de.Status == http.StatusNotFound && de.Code == discordCodeUnknownChannel
}

func retryAfter(body []byte, h http.Header) time.Duration {
	var j struct {
		RetryAfter float64 `json:"retry_after"`
	}
	secs := 0.0
	if json.Unmarshal(body, &j) == nil && j.RetryAfter > 0 {
		secs = j.RetryAfter
	} else if v, err := strconv.ParseFloat(h.Get("Retry-After"), 64); err == nil && v > 0 {
		secs = v
	}
	if secs <= 0 {
		secs = 1
	}
	if secs > 60 {
		secs = 60
	}
	return time.Duration(secs * float64(time.Second))
}

func (d *Discord) Reply(ctx context.Context, channelID, threadID, text string) error {
	target := threadID
	if target == "" {
		target = channelID
	}
	return d.rest(ctx, "/channels/"+url.PathEscape(target)+"/messages",
		map[string]any{"content": text, "allowed_mentions": map[string]any{"parse": []string{}}}, nil)
}

func (d *Discord) StartThread(ctx context.Context, channelID, messageID, title string) (string, error) {
	title = strings.TrimSpace(title)
	if r := []rune(title); len(r) > 100 {
		title = string(r[:100])
	}
	if title == "" {
		title = "ssg session"
	}
	var out struct {
		ID string `json:"id"`
	}
	err := d.rest(ctx, "/channels/"+url.PathEscape(channelID)+"/messages/"+url.PathEscape(messageID)+"/threads",
		map[string]any{"name": title, "auto_archive_duration": 1440}, &out)
	if err != nil {
		return "", err
	}
	if out.ID == "" {
		return "", errors.New("discord: thread create returned no id")
	}
	return out.ID, nil
}

const discordCodeUnknownMessage = 10008

func IsUnknownMessage(err error) bool {
	var de *DiscordAPIError
	if !errors.As(err, &de) {
		return false
	}
	return de.Code == discordCodeUnknownMessage ||
		(de.Status == http.StatusNotFound && de.Code != discordCodeUnknownChannel)
}

type PinnedMessage struct {
	ID       string
	AuthorID string
	Content  string
}

func discordMsgBody(text string) map[string]any {
	return map[string]any{"content": text, "allowed_mentions": map[string]any{"parse": []string{}}}
}

func (d *Discord) PostMessage(ctx context.Context, channelID, text string) (string, error) {
	var out struct {
		ID string `json:"id"`
	}
	if err := d.rest(ctx, "/channels/"+url.PathEscape(channelID)+"/messages", discordMsgBody(text), &out); err != nil {
		return "", err
	}
	if out.ID == "" {
		return "", errors.New("discord: message post returned no id")
	}
	return out.ID, nil
}

func (d *Discord) EditMessage(ctx context.Context, channelID, messageID, text string) error {
	path := "/channels/" + url.PathEscape(channelID) + "/messages/" + url.PathEscape(messageID)
	return d.restReq(ctx, http.MethodPatch, path, path, discordMsgBody(text), nil)
}

func (d *Discord) PinMessage(ctx context.Context, channelID, messageID string) error {
	path := "/channels/" + url.PathEscape(channelID) + "/pins/" + url.PathEscape(messageID)
	return d.restReq(ctx, http.MethodPut, path, path, nil, nil)
}

func (d *Discord) ListPins(ctx context.Context, channelID string) ([]PinnedMessage, error) {
	path := "/channels/" + url.PathEscape(channelID) + "/pins"
	var raw []discordMessage
	if err := d.restReq(ctx, http.MethodGet, path, path, nil, &raw); err != nil {
		return nil, err
	}
	out := make([]PinnedMessage, 0, len(raw))
	for _, m := range raw {
		out = append(out, PinnedMessage{ID: m.ID, AuthorID: m.Author.ID, Content: m.Content})
	}
	return out, nil
}

func (d *Discord) BotUserID(ctx context.Context) (string, error) {
	d.mu.Lock()
	id := d.botID
	d.mu.Unlock()
	if id != "" {
		return id, nil
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := d.restReq(ctx, http.MethodGet, "/users/@me", "/users/@me", nil, &out); err != nil {
		return "", err
	}
	if out.ID == "" {
		return "", errors.New("discord: /users/@me returned no id")
	}
	d.mu.Lock()
	d.botID = out.ID
	d.mu.Unlock()
	return out.ID, nil
}
