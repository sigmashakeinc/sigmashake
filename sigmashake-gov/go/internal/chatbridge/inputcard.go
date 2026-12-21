package chatbridge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
)

const (
	ButtonPrimary   = 1
	ButtonSecondary = 2
	ButtonSuccess   = 3
	ButtonDanger    = 4
)

const (
	inputIDPrefix       = "ssginput:"
	buttonsPerRow       = 5
	maxCardButtons      = 25
	maxCustomIDLen      = 100
	maxButtonLabelRunes = 80
	maxSessionToken     = 48
)

const (
	actEsc    = "esc"
	actReply  = "rep"
	actModal  = "mod"
	actEnter  = "ent"
	actYes    = "y"
	actNo     = "n"
	actOption = "o"
)

type InputButton struct {
	Label    string `json:"label"`
	CustomID string `json:"custom_id"`
	Style    int    `json:"style"`
	Disabled bool   `json:"disabled,omitempty"`
}

type InputCard struct {
	Content      string
	MentionUsers []string
	Rows         [][]InputButton
	ClearButtons bool
}

type Interaction struct {
	ID        string
	AppID     string
	Token     string
	Type      int
	CustomID  string
	UserID    string
	UserName  string
	ChannelID string
	MessageID string
	Values    map[string]string
}

const (
	InteractionComponent   = 3
	InteractionModalSubmit = 5
)

type InputNotifier interface {
	PostInputCard(ctx context.Context, channelID string, c InputCard) (string, error)
	EditInputCard(ctx context.Context, channelID, messageID string, c InputCard) error
	AckInteraction(ctx context.Context, ia Interaction) error
	ReplyInteraction(ctx context.Context, ia Interaction, text string) error
	FollowupInteraction(ctx context.Context, ia Interaction, text string) error
	OpenInputModal(ctx context.Context, ia Interaction, customID, title, label string) error
	SetInteractionHandler(func(Interaction))
}

const modalTextField = "text"

func sessionToken(sessionID string) string {
	if len(sessionID) <= maxSessionToken && sessionID != "" && !strings.ContainsAny(sessionID, ": \t\n") {
		return sessionID
	}
	sum := sha256.Sum256([]byte(sessionID))
	return "h" + hex.EncodeToString(sum[:])[:16]
}

func inputCustomID(sessionID, fingerprint, action string) string {
	id := inputIDPrefix + sessionToken(sessionID) + ":" + fingerprint + ":" + action
	if len(id) > maxCustomIDLen {
		id = inputIDPrefix + "h" + hashHex(sessionID, 16) + ":" + fingerprint + ":" + action
	}
	return id
}

func hashHex(s string, n int) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:n]
}

func parseInputCustomID(id string) (token, fingerprint, action string, ok bool) {
	rest, found := strings.CutPrefix(id, inputIDPrefix)
	if !found {
		return "", "", "", false
	}
	parts := strings.Split(rest, ":")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return "", "", "", false
	}
	return parts[0], parts[1], parts[2], true
}

func clipExact(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	if n <= 1 {
		return string(r[:max(n, 0)])
	}
	return string(r[:n-1]) + "…"
}

func inputButtons(sessionID string, p inputPrompt, disabled bool) [][]InputButton {
	if p.secret() {
		return nil
	}
	fp := p.Fingerprint
	btn := func(label, act string, style int) InputButton {
		return InputButton{Label: clipExact(label, maxButtonLabelRunes), CustomID: inputCustomID(sessionID, fp, act), Style: style, Disabled: disabled}
	}
	var head, tail []InputButton
	switch p.Kind {
	case inputKindMenu:
		for _, o := range p.Options {
			if o.Num < 1 || o.Num > 9 {
				continue
			}
			head = append(head, btn(strconv.Itoa(o.Num)+". "+o.Text, actOption+strconv.Itoa(o.Num), ButtonSecondary))
		}
		tail = []InputButton{btn("Esc", actEsc, ButtonSecondary)}
	case inputKindYesNo:
		head = []InputButton{btn("Yes", actYes, ButtonSuccess), btn("No", actNo, ButtonDanger)}
		tail = []InputButton{btn("Esc", actEsc, ButtonSecondary), btn("Reply…", actReply, ButtonPrimary)}
	case inputKindEnter:
		head = []InputButton{btn("Enter", actEnter, ButtonSuccess)}
		tail = []InputButton{btn("Esc", actEsc, ButtonSecondary)}
	}
	if room := maxCardButtons - len(tail); len(head) > room {
		head = head[:room]
	}
	all := append(head, tail...)
	var rows [][]InputButton
	for i := 0; i < len(all); i += buttonsPerRow {
		rows = append(rows, all[i:min(i+buttonsPerRow, len(all))])
	}
	return rows
}

func disabledRows(rows [][]InputButton) [][]InputButton {
	out := make([][]InputButton, len(rows))
	for i, row := range rows {
		out[i] = make([]InputButton, len(row))
		for j, b := range row {
			b.Disabled = true
			out[i][j] = b
		}
	}
	return out
}
