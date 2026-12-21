package agentthreads

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	ChannelText         = 0
	ChannelAnnouncement = 5
	ChannelForum        = 15
)

const (
	permAdministrator = uint64(1) << 3
	permViewChannel   = uint64(1) << 10
)

const (
	discordRESTBase  = "https://discord.com/api/v10"
	discordUserAgent = "DiscordBot (https://sigmashake.com, 1)"
	maxMessage       = 2000
	threadArchive    = 10080
)

type Perm uint64

func (p *Perm) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		*p = 0
		return nil
	}
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return fmt.Errorf("permission %q: %w", s, err)
	}
	*p = Perm(v)
	return nil
}

type Overwrite struct {
	ID    string `json:"id"`
	Type  int    `json:"type"`
	Allow Perm   `json:"allow"`
	Deny  Perm   `json:"deny"`
}

type Tag struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Channel struct {
	ID         string      `json:"id"`
	GuildID    string      `json:"guild_id"`
	Name       string      `json:"name"`
	Type       int         `json:"type"`
	Overwrites []Overwrite `json:"permission_overwrites"`
	Tags       []Tag       `json:"available_tags"`
}

type API interface {
	GetChannel(ctx context.Context, id string) (Channel, error)
	GuildChannels(ctx context.Context, guildID string) ([]Channel, error)
	EveryoneRole(ctx context.Context, guildID string) (Perm, error)
	CreateTextThread(ctx context.Context, channelID, name string) (threadID string, err error)
	CreateForumPost(ctx context.Context, channelID, name, content string, tagIDs []string) (threadID, firstMsgID string, err error)
	PostMessage(ctx context.Context, channelID, content string) (msgID string, err error)
	EditMessage(ctx context.Context, channelID, msgID, content string) error
	PinMessage(ctx context.Context, channelID, msgID string) error
	RenameThread(ctx context.Context, threadID, name string) error
	Archive(ctx context.Context, threadID string) error
	Unarchive(ctx context.Context, threadID string) error
}

type APIError struct {
	Method     string
	Path       string
	Status     int
	Code       int
	Detail     string
	RetryAfter time.Duration
}

func (e *APIError) Error() string {
	return fmt.Sprintf("discord %s %s: HTTP %d code %d %s", e.Method, e.Path, e.Status, e.Code, e.Detail)
}

func IsRateLimit(err error) (time.Duration, bool) {
	var ae *APIError
	if errors.As(err, &ae) && ae.Status == http.StatusTooManyRequests {
		return ae.RetryAfter, true
	}
	return 0, false
}

const (
	codeUnknownChannel = 10003
	codeUnknownMessage = 10008
	codeThreadArchived = 50083
)

func apiCode(err error) (status, code int, ok bool) {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.Status, ae.Code, true
	}
	return 0, 0, false
}

func IsGone(err error) bool {
	status, code, ok := apiCode(err)
	return ok && status == http.StatusNotFound && code == codeUnknownChannel
}

func IsUnknownMessage(err error) bool {
	status, code, ok := apiCode(err)
	return ok && status == http.StatusNotFound && code == codeUnknownMessage
}

func IsArchivedThread(err error) bool {
	status, code, ok := apiCode(err)
	return ok && status == http.StatusBadRequest && code == codeThreadArchived
}

type RESTClient struct {
	token string
	base  string
	http  *http.Client
}

func NewRESTClient(token, base string, hc *http.Client) *RESTClient {
	if base == "" {
		base = discordRESTBase
	}
	if hc == nil {
		hc = &http.Client{Timeout: 15 * time.Second}
	}
	return &RESTClient{token: token, base: strings.TrimRight(base, "/"), http: hc}
}

func (c *RESTClient) do(ctx context.Context, method, path string, body, out any) error {
	req, err := c.doRequest(ctx, method, path, body)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return errors.New(err.Error())
	}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return doAPIError(method, path, resp, data)
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

func (c *RESTClient) doRequest(ctx context.Context, method, path string, body any) (*http.Request, error) {
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rdr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bot "+c.token)
	req.Header.Set("User-Agent", discordUserAgent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}

func doAPIError(method, path string, resp *http.Response, data []byte) *APIError {
	ae := &APIError{Method: method, Path: path, Status: resp.StatusCode}
	var j struct {
		Code       int     `json:"code"`
		Message    string  `json:"message"`
		RetryAfter float64 `json:"retry_after"`
	}
	_ = json.Unmarshal(data, &j)
	ae.Code = j.Code
	ae.Detail = Truncate(oneLine(j.Message, 200), 160)
	if resp.StatusCode == http.StatusTooManyRequests {
		ae.RetryAfter = doRetryAfter(j.RetryAfter, resp.Header.Get("Retry-After"))
	}
	return ae
}

func doRetryAfter(secs float64, header string) time.Duration {
	if v, perr := strconv.ParseFloat(header, 64); secs <= 0 && perr == nil {
		secs = v
	}
	if secs <= 0 {
		secs = 1
	}
	return time.Duration(secs * float64(time.Second))
}

func esc(s string) string { return url.PathEscape(s) }

func (c *RESTClient) GetChannel(ctx context.Context, id string) (Channel, error) {
	var ch Channel
	err := c.do(ctx, http.MethodGet, "/channels/"+esc(id), nil, &ch)
	return ch, err
}

func (c *RESTClient) GuildChannels(ctx context.Context, guildID string) ([]Channel, error) {
	var chs []Channel
	err := c.do(ctx, http.MethodGet, "/guilds/"+esc(guildID)+"/channels", nil, &chs)
	return chs, err
}

func (c *RESTClient) EveryoneRole(ctx context.Context, guildID string) (Perm, error) {
	var roles []struct {
		ID          string `json:"id"`
		Permissions Perm   `json:"permissions"`
	}
	if err := c.do(ctx, http.MethodGet, "/guilds/"+esc(guildID)+"/roles", nil, &roles); err != nil {
		return 0, err
	}
	for _, r := range roles {
		if r.ID == guildID {
			return r.Permissions, nil
		}
	}
	return 0, errors.New("the @everyone role is not in the guild role list")
}

var noMentions = map[string]any{"parse": []string{}}

func (c *RESTClient) CreateTextThread(ctx context.Context, channelID, name string) (string, error) {
	var out struct {
		ID string `json:"id"`
	}
	err := c.do(ctx, http.MethodPost, "/channels/"+esc(channelID)+"/threads",
		map[string]any{"name": clampName(name), "type": 11, "auto_archive_duration": threadArchive}, &out)
	if err == nil && out.ID == "" {
		err = errors.New("discord: thread create returned no id")
	}
	return out.ID, err
}

func (c *RESTClient) CreateForumPost(ctx context.Context, channelID, name, content string, tagIDs []string) (string, string, error) {
	var out struct {
		ID      string `json:"id"`
		Message struct {
			ID string `json:"id"`
		} `json:"message"`
	}
	msg := map[string]any{"content": clampContent(content), "allowed_mentions": noMentions}
	body := map[string]any{"name": clampName(name), "auto_archive_duration": threadArchive, "message": msg}
	if len(tagIDs) > 0 {
		body["applied_tags"] = tagIDs
	}
	if err := c.do(ctx, http.MethodPost, "/channels/"+esc(channelID)+"/threads", body, &out); err != nil {
		return "", "", err
	}
	if out.ID == "" {
		return "", "", errors.New("discord: forum post create returned no id")
	}
	first := out.Message.ID
	if first == "" {
		first = out.ID
	}
	return out.ID, first, nil
}

func (c *RESTClient) PostMessage(ctx context.Context, channelID, content string) (string, error) {
	var out struct {
		ID string `json:"id"`
	}
	err := c.do(ctx, http.MethodPost, "/channels/"+esc(channelID)+"/messages",
		map[string]any{"content": clampContent(content), "allowed_mentions": noMentions}, &out)
	if err == nil && out.ID == "" {
		err = errors.New("discord: message create returned no id")
	}
	return out.ID, err
}

func (c *RESTClient) EditMessage(ctx context.Context, channelID, msgID, content string) error {
	return c.do(ctx, http.MethodPatch, "/channels/"+esc(channelID)+"/messages/"+esc(msgID),
		map[string]any{"content": clampContent(content), "allowed_mentions": noMentions}, nil)
}

func (c *RESTClient) PinMessage(ctx context.Context, channelID, msgID string) error {
	return c.do(ctx, http.MethodPut, "/channels/"+esc(channelID)+"/pins/"+esc(msgID), nil, nil)
}

func (c *RESTClient) RenameThread(ctx context.Context, threadID, name string) error {
	return c.do(ctx, http.MethodPatch, "/channels/"+esc(threadID), map[string]any{"name": clampName(name)}, nil)
}

func (c *RESTClient) Archive(ctx context.Context, threadID string) error {
	return c.setArchived(ctx, threadID, true)
}

func (c *RESTClient) Unarchive(ctx context.Context, threadID string) error {
	return c.setArchived(ctx, threadID, false)
}

func (c *RESTClient) setArchived(ctx context.Context, threadID string, archived bool) error {
	return c.do(ctx, http.MethodPatch, "/channels/"+esc(threadID), map[string]any{"archived": archived}, nil)
}

func clampName(s string) string    { return Truncate(oneLine(s, MaxThreadName*2), MaxThreadName) }
func clampContent(s string) string { return Truncate(s, maxMessage) }

func EveryoneCanView(guildID string, base Perm, ch Channel) bool {
	p := uint64(base)
	if p&permAdministrator != 0 {
		return true
	}
	for _, ow := range ch.Overwrites {
		if ow.Type == 0 && ow.ID == guildID {
			p = (p &^ uint64(ow.Deny)) | uint64(ow.Allow)
		}
	}
	return p&permViewChannel != 0
}

var ErrPublic = errors.New("the channel is readable by @everyone, and prompts are internal")

type RoleAPI interface {
	EveryoneRole(ctx context.Context, guildID string) (Perm, error)
}

func CheckPrivate(ctx context.Context, api RoleAPI, ch Channel) error {
	if ch.GuildID == "" {
		return errors.New("the channel has no guild id, so the @everyone check is not possible")
	}
	base, err := api.EveryoneRole(ctx, ch.GuildID)
	if err != nil {
		if _, ok := IsRateLimit(err); ok {
			return err
		}
		return fmt.Errorf("cannot check the @everyone role: %w", err)
	}
	if EveryoneCanView(ch.GuildID, base, ch) {
		return ErrPublic
	}
	return nil
}
