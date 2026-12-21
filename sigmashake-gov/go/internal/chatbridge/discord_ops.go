package chatbridge

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/agentthreads"
)

type ThreadOps interface {
	CreateThread(ctx context.Context, channelID, name string) (threadID string, err error)
	RenameThread(ctx context.Context, threadID, name string) error
	SetThreadArchived(ctx context.Context, threadID string, archived bool) error
	CheckChannelPrivate(ctx context.Context, channelID string) error
}

type RateLimitNotifier interface {
	OnRateLimit(fn func(retryAfter time.Duration))
}

const (
	renameTimeout      = 20 * time.Second
	maxThreadNameRunes = 100
)

func (d *Discord) restM(ctx context.Context, method, path string, body, out any) error {
	return d.restReq(ctx, method, path, path, body, out)
}

func threadName(name string) string {
	name = strings.Join(strings.Fields(name), " ")
	if r := []rune(name); len(r) > maxThreadNameRunes {
		name = strings.TrimSpace(string(r[:maxThreadNameRunes]))
	}
	if name == "" {
		name = "ssg session"
	}
	return name
}

func (d *Discord) CreateThread(ctx context.Context, channelID, name string) (string, error) {
	var out struct {
		ID string `json:"id"`
	}
	err := d.rest(ctx, "/channels/"+url.PathEscape(channelID)+"/threads",
		map[string]any{"name": threadName(name), "auto_archive_duration": 1440, "type": 11}, &out)
	if err != nil {
		return "", err
	}
	if out.ID == "" {
		return "", errors.New("discord: thread create returned no id")
	}
	return out.ID, nil
}

func (d *Discord) RenameThread(ctx context.Context, threadID, name string) error {
	ctx, cancel := context.WithTimeout(ctx, renameTimeout)
	defer cancel()
	sent := threadName(name)
	prev, had := d.reserveName(threadID, sent)
	err := d.restM(ctx, http.MethodPatch, "/channels/"+url.PathEscape(threadID),
		map[string]any{"name": sent}, nil)
	if err != nil {
		d.releaseName(threadID, sent, prev, had)
	}
	return err
}

func (d *Discord) SetThreadArchived(ctx context.Context, threadID string, archived bool) error {
	return d.restM(ctx, http.MethodPatch, "/channels/"+url.PathEscape(threadID),
		map[string]any{"archived": archived}, nil)
}

func (d *Discord) CheckChannelPrivate(ctx context.Context, channelID string) error {
	api := agentthreads.NewRESTClient(d.token, d.opts.RESTBase, d.http)
	ch, err := api.GetChannel(ctx, channelID)
	if err != nil {
		return err
	}
	if ch.Type != agentthreads.ChannelText {
		return errors.New("the channel is not a text channel")
	}
	return agentthreads.CheckPrivate(ctx, api, ch)
}

func (d *Discord) OnRateLimit(fn func(time.Duration)) { d.rateHook.Store(&fn) }

func (d *Discord) noteRateLimit(wait time.Duration) {
	if fn := d.rateHook.Load(); fn != nil && *fn != nil {
		(*fn)(wait)
	}
}

var (
	_ ThreadOps         = (*Discord)(nil)
	_ RateLimitNotifier = (*Discord)(nil)
)
