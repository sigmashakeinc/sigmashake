package chatbridge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
)

const (
	callbackMessage        = 4
	callbackDeferredUpdate = 6
	callbackModal          = 9
	flagEphemeral          = 64
)

var _ InputNotifier = (*Discord)(nil)

const maxInteractionWorkers = 16

func (d *Discord) SetInteractionHandler(h func(Interaction)) {
	d.mu.Lock()
	d.onIA = h
	d.mu.Unlock()
}

type discordInteraction struct {
	ID        string `json:"id"`
	AppID     string `json:"application_id"`
	Token     string `json:"token"`
	Type      int    `json:"type"`
	ChannelID string `json:"channel_id"`
	Message   struct {
		ID string `json:"id"`
	} `json:"message"`
	Member struct {
		User struct {
			ID       string `json:"id"`
			Username string `json:"username"`
		} `json:"user"`
	} `json:"member"`
	User struct {
		ID       string `json:"id"`
		Username string `json:"username"`
	} `json:"user"`
	Data struct {
		CustomID   string `json:"custom_id"`
		Components []struct {
			Components []struct {
				CustomID string `json:"custom_id"`
				Value    string `json:"value"`
			} `json:"components"`
		} `json:"components"`
	} `json:"data"`
}

func (d *Discord) dispatchInteraction(raw json.RawMessage) {
	var di discordInteraction
	if json.Unmarshal(raw, &di) != nil || di.ID == "" || di.Token == "" {
		return
	}
	if di.Type != InteractionComponent && di.Type != InteractionModalSubmit {
		return
	}
	d.mu.Lock()
	h := d.onIA
	d.mu.Unlock()
	if h == nil {
		return
	}
	d.runInteraction(h, interactionOf(di))
}

func interactionOf(di discordInteraction) Interaction {
	ia := Interaction{ID: di.ID, AppID: di.AppID, Token: di.Token, Type: di.Type, CustomID: di.Data.CustomID,
		UserID: di.Member.User.ID, UserName: di.Member.User.Username,
		ChannelID: di.ChannelID, MessageID: di.Message.ID}
	if ia.UserID == "" {
		ia.UserID, ia.UserName = di.User.ID, di.User.Username
	}
	for _, row := range di.Data.Components {
		for _, c := range row.Components {
			if ia.Values == nil {
				ia.Values = map[string]string{}
			}
			ia.Values[c.CustomID] = c.Value
		}
	}
	return ia
}

func (d *Discord) runInteraction(h func(Interaction), ia Interaction) {
	if d.iaSem == nil {
		go h(ia)
		return
	}
	select {
	case d.iaSem <- struct{}{}:
		go func() {
			defer func() { <-d.iaSem }()
			h(ia)
		}()
	default:
	}
}

func discordButtons(rows [][]InputButton) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		comps := make([]map[string]any, 0, len(row))
		for _, b := range row {
			comps = append(comps, map[string]any{"type": 2, "style": b.Style, "label": b.Label,
				"custom_id": b.CustomID, "disabled": b.Disabled})
		}
		out = append(out, map[string]any{"type": 1, "components": comps})
	}
	return out
}

func (d *Discord) PostInputCard(ctx context.Context, channelID string, c InputCard) (string, error) {
	mentions := c.MentionUsers
	if mentions == nil {
		mentions = []string{}
	}
	body := map[string]any{"content": c.Content, "allowed_mentions": map[string]any{"users": mentions}}
	if len(c.Rows) > 0 {
		body["components"] = discordButtons(c.Rows)
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := d.rest(ctx, "/channels/"+url.PathEscape(channelID)+"/messages", body, &out); err != nil {
		return "", err
	}
	if out.ID == "" {
		return "", errors.New("discord: message create returned no id")
	}
	return out.ID, nil
}

func (d *Discord) EditInputCard(ctx context.Context, channelID, messageID string, c InputCard) error {
	body := map[string]any{"allowed_mentions": map[string]any{"parse": []string{}}}
	if c.Content != "" {
		body["content"] = c.Content
	}
	switch {
	case c.ClearButtons:
		body["components"] = []any{}
	case c.Rows != nil:
		body["components"] = discordButtons(c.Rows)
	}
	path := "/channels/" + url.PathEscape(channelID) + "/messages/" + url.PathEscape(messageID)
	return d.restReq(ctx, http.MethodPatch, path, path, body, nil)
}

func (d *Discord) callback(ctx context.Context, ia Interaction, typ int, data map[string]any) error {
	body := map[string]any{"type": typ}
	if data != nil {
		body["data"] = data
	}
	return d.restReq(ctx, http.MethodPost,
		"/interactions/"+url.PathEscape(ia.ID)+"/"+url.PathEscape(ia.Token)+"/callback",
		"/interactions/<id>/<token>/callback", body, nil)
}

func (d *Discord) AckInteraction(ctx context.Context, ia Interaction) error {
	return d.callback(ctx, ia, callbackDeferredUpdate, nil)
}

func (d *Discord) ReplyInteraction(ctx context.Context, ia Interaction, text string) error {
	return d.callback(ctx, ia, callbackMessage, map[string]any{"content": text, "flags": flagEphemeral,
		"allowed_mentions": map[string]any{"parse": []string{}}})
}

func (d *Discord) FollowupInteraction(ctx context.Context, ia Interaction, text string) error {
	if ia.AppID == "" {
		return errors.New("discord: application id unknown")
	}
	return d.restReq(ctx, http.MethodPost,
		"/webhooks/"+url.PathEscape(ia.AppID)+"/"+url.PathEscape(ia.Token),
		"/webhooks/<app>/<token>",
		map[string]any{"content": text, "flags": flagEphemeral, "allowed_mentions": map[string]any{"parse": []string{}}}, nil)
}

func (d *Discord) OpenInputModal(ctx context.Context, ia Interaction, customID, title, label string) error {
	return d.callback(ctx, ia, callbackModal, map[string]any{
		"custom_id": customID,
		"title":     clipExact(title, 45),
		"components": []any{map[string]any{"type": 1, "components": []any{map[string]any{
			"type": 4, "custom_id": modalTextField, "label": clipExact(label, 45),
			"style": 2, "required": true, "min_length": 1, "max_length": 1000,
		}}}},
	})
}
