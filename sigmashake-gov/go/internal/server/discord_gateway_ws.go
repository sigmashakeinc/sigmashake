package server

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/wsclient"
)

var errGatewayReconnect = errors.New("gateway: reconnect requested")

type discordWS struct {
	conn net.Conn
	br   *bufio.Reader
	wmu  sync.Mutex
}

func discordWSDial(ctx context.Context, rawURL string) (*discordWS, error) {
	c, err := wsclient.Dial(ctx, rawURL)
	if err != nil {
		return nil, err
	}
	conn, br := c.Raw()
	return &discordWS{conn: conn, br: br}, nil
}

var discordWSDialFunc = discordWSDial

func wsAcceptKey(clientKey string) string { return wsclient.AcceptKey(clientKey) }

func wsMask(payload []byte, key [4]byte) []byte { return wsclient.Mask(payload, key) }

func (c *discordWS) writeFrame(opcode byte, payload []byte) error {
	return wsclient.WriteFrame(c.conn, &c.wmu, opcode, payload)
}

func (c *discordWS) writeText(b []byte) error { return c.writeFrame(0x1, b) }
func (c *discordWS) writePong(b []byte) error { return c.writeFrame(0xA, b) }

func (c *discordWS) close() {
	_ = c.writeFrame(0x8, nil)
	_ = c.conn.Close()
}

func (c *discordWS) readMessage() ([]byte, error) {
	msg, err := wsclient.ReadMessage(c.br, func(p []byte) { _ = c.writePong(p) }, 0)
	var ce *wsclient.CloseError
	if errors.As(err, &ce) {
		return nil, io.EOF
	}
	return msg, err
}

func (d *DiscordApprovals) gatewayLoop() {
	d.setBackoff(time.Duration(discordReconnMinMs) * time.Millisecond)
	for {
		if d.ctx.Err() != nil {
			return
		}
		err := d.gatewayConnectOnce()
		if d.ctx.Err() != nil {
			return
		}
		if err != nil && !errors.Is(err, errGatewayReconnect) {
			discordApprovalsLog("gateway disconnected: %v", err)
		}
		b := d.getBackoff()
		select {
		case <-d.ctx.Done():
			return
		case <-time.After(b):
		}
		next := b * 2
		if max := time.Duration(discordReconnMaxMs) * time.Millisecond; next > max {
			next = max
		}
		d.setBackoff(next)
	}
}

func (d *DiscordApprovals) setBackoff(b time.Duration) {
	d.gwMu.Lock()
	d.gwBackoff = b
	d.gwMu.Unlock()
}
func (d *DiscordApprovals) getBackoff() time.Duration {
	d.gwMu.Lock()
	defer d.gwMu.Unlock()
	if d.gwBackoff <= 0 {
		return time.Duration(discordReconnMinMs) * time.Millisecond
	}
	return d.gwBackoff
}

type gatewayFrame struct {
	Op int             `json:"op"`
	S  *int64          `json:"s"`
	T  string          `json:"t"`
	D  json.RawMessage `json:"d"`
}

func (d *DiscordApprovals) gatewayConnectOnce() error {
	d.gwMu.Lock()
	session, resumeURL := d.gwSession, d.gwResumeURL
	d.gwMu.Unlock()

	dialURL := discordGatewayURL
	canResume := session != "" && resumeURL != ""
	if canResume {
		dialURL = resumeURL
	}
	ws, err := discordWSDialFunc(d.ctx, dialURL)
	if err != nil {
		return err
	}
	defer ws.close()

	hbDone := make(chan struct{})
	var hbOnce sync.Once
	stopHB := func() { hbOnce.Do(func() { close(hbDone) }) }
	defer stopHB()

	for {
		f, ok, err := d.gatewayReadFrame(ws)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if err := d.gatewayDispatchFrame(ws, f, hbDone, session, &canResume); err != nil {
			return err
		}
	}
}

func (d *DiscordApprovals) gatewayReadFrame(ws *discordWS) (f gatewayFrame, ok bool, err error) {
	if d.ctx.Err() != nil {
		return f, false, d.ctx.Err()
	}
	_ = ws.conn.SetReadDeadline(time.Now().Add(70 * time.Second))
	payload, err := ws.readMessage()
	if err != nil {
		return f, false, err
	}
	if err := json.Unmarshal(payload, &f); err != nil {
		return f, false, nil
	}
	if f.S != nil {
		atomic.StoreInt64(&d.gwLastSeq, *f.S)
	}
	return f, true, nil
}

func (d *DiscordApprovals) gatewayDispatchFrame(ws *discordWS, f gatewayFrame, hbDone <-chan struct{}, session string, canResume *bool) error {
	switch f.Op {
	case 10:
		d.gatewayOnHello(ws, f.D, hbDone, session, *canResume)
	case 11:
		atomic.StoreInt32(&d.gwAck, 1)
	case 1:
		d.sendHeartbeat(ws)
	case 7:
		return errGatewayReconnect
	case 9:
		return d.gatewayOnInvalidSession(ws, f.D, session, canResume)
	case 0:
		d.handleDispatch(f.T, f.D)
	}
	return nil
}

func (d *DiscordApprovals) gatewayOnHello(ws *discordWS, raw json.RawMessage, hbDone <-chan struct{}, session string, canResume bool) {
	var h struct {
		HeartbeatInterval int `json:"heartbeat_interval"`
	}
	_ = json.Unmarshal(raw, &h)
	interval := time.Duration(h.HeartbeatInterval) * time.Millisecond
	if interval <= 0 {
		interval = 41250 * time.Millisecond
	}
	go d.heartbeatLoop(ws, interval, hbDone)
	if canResume {
		d.sendResume(ws, session)
	} else {
		d.sendIdentify(ws)
	}
}

func (d *DiscordApprovals) gatewayOnInvalidSession(ws *discordWS, raw json.RawMessage, session string, canResume *bool) error {
	var resumable bool
	_ = json.Unmarshal(raw, &resumable)
	if !resumable {
		d.gwMu.Lock()
		d.gwSession, d.gwResumeURL = "", ""
		d.gwMu.Unlock()
		*canResume = false
	}
	d.sleepJitter(1500, 3500, nil)
	if d.ctx.Err() != nil {
		return d.ctx.Err()
	}
	if resumable && session != "" {
		d.sendResume(ws, session)
	} else {
		d.sendIdentify(ws)
	}
	return nil
}

func (d *DiscordApprovals) handleDispatch(t string, raw json.RawMessage) {
	switch t {
	case "READY":
		var r struct {
			SessionID        string `json:"session_id"`
			ResumeGatewayURL string `json:"resume_gateway_url"`
		}
		_ = json.Unmarshal(raw, &r)
		d.gwMu.Lock()
		d.gwSession = r.SessionID
		if r.ResumeGatewayURL != "" {
			d.gwResumeURL = r.ResumeGatewayURL + "?v=10&encoding=json"
		}
		d.gwMu.Unlock()
		d.setBackoff(time.Duration(discordReconnMinMs) * time.Millisecond)
		discordApprovalsLog("gateway connected")
	case "RESUMED":
		d.setBackoff(time.Duration(discordReconnMinMs) * time.Millisecond)
	case "INTERACTION_CREATE":
		var i gatewayInteraction
		if err := json.Unmarshal(raw, &i); err == nil {
			go d.handleInteraction(i)
		}
	}
}

func (d *DiscordApprovals) heartbeatLoop(ws *discordWS, interval time.Duration, done <-chan struct{}) {
	d.sleepJitter(0, int(interval.Milliseconds()), done)
	select {
	case <-done:
		return
	case <-d.ctx.Done():
		return
	default:
	}
	atomic.StoreInt32(&d.gwAck, 1)
	d.sendHeartbeat(ws)
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-done:
			return
		case <-d.ctx.Done():
			return
		case <-t.C:
			if atomic.LoadInt32(&d.gwAck) == 0 {
				ws.close()
				return
			}
			atomic.StoreInt32(&d.gwAck, 0)
			d.sendHeartbeat(ws)
		}
	}
}

func (d *DiscordApprovals) sendHeartbeat(ws *discordWS) {
	seq := atomic.LoadInt64(&d.gwLastSeq)
	var payload string
	if seq < 0 {
		payload = `{"op":1,"d":null}`
	} else {
		payload = `{"op":1,"d":` + strconv.FormatInt(seq, 10) + `}`
	}
	_ = ws.writeText([]byte(payload))
}

func (d *DiscordApprovals) sendIdentify(ws *discordWS) {
	body := map[string]any{
		"op": 2,
		"d": map[string]any{
			"token":   d.cfg.botToken,
			"intents": 0,
			"properties": map[string]any{
				"os":      "linux",
				"browser": "ssg-discord-approvals",
				"device":  "ssg-discord-approvals",
			},
		},
	}
	b, _ := json.Marshal(body)
	_ = ws.writeText(b)
}

func (d *DiscordApprovals) sendResume(ws *discordWS, session string) {
	seq := atomic.LoadInt64(&d.gwLastSeq)
	dd := map[string]any{"token": d.cfg.botToken, "session_id": session}
	if seq >= 0 {
		dd["seq"] = seq
	} else {
		dd["seq"] = nil
	}
	b, _ := json.Marshal(map[string]any{"op": 6, "d": dd})
	_ = ws.writeText(b)
}

func (d *DiscordApprovals) sleepJitter(baseMs, spanMs int, stop <-chan struct{}) {
	delay := baseMs
	if spanMs > 0 {
		var b [2]byte
		if _, err := rand.Read(b[:]); err == nil {
			delay += int(binary.BigEndian.Uint16(b[:])) % spanMs
		}
	}
	select {
	case <-d.ctx.Done():
	case <-stop:
	case <-time.After(time.Duration(delay) * time.Millisecond):
	}
}
