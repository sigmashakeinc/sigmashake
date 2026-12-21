package chatbridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"strings"
	"time"
	"unicode/utf16"
)

const (
	defaultUsageBoardInterval = 3 * time.Minute
	usageBoardPinRetry        = 10 * time.Minute
	usageBoardMaxChars        = 2000
	usageBoardHotPct          = 80
)

type UsageWindow struct {
	Label string
	Pct   *float64
}

type UsageRow struct {
	ID     string
	Plan   string
	Status string
	Known  bool
	Stale  bool
	Err    string

	SessionPct *float64
	WeeklyPct  *float64

	SessionResetsAt int64
	WeeklyResetsAt  int64
	LimitedUntil    int64

	Extra []UsageWindow
}

func usageBoardHost(host string) string { return strings.Join(strings.Fields(host), " ") }

func usageBoardMarker(host string) string {
	return "📊 **Claude account usage · " + usageBoardHost(host) + "**"
}

func boardPct(p *float64) string {
	if p == nil {
		return "—"
	}
	return fmt.Sprintf("%d%%", int(math.Round(*p)))
}

func dTime(ms int64, style string) string { return fmt.Sprintf("<t:%d:%s>", ms/1000, style) }

func usageIcon(r UsageRow) string {
	switch {
	case r.Status == "limited":
		return "🔴"
	case r.Status == "disabled" || r.Status == "signed_out" || !r.Known:
		return "⚪"
	}
	hot := 0.0
	for _, p := range []*float64{r.SessionPct, r.WeeklyPct} {
		if p != nil && *p > hot {
			hot = *p
		}
	}
	if hot >= usageBoardHotPct {
		return "🟡"
	}
	return "🟢"
}

func usageHead(r UsageRow) string {
	head := usageIcon(r) + " **" + mdEscape(r.ID) + "**"
	if r.Plan != "" {
		head += " (" + mdEscape(r.Plan) + ")"
	}
	return head + " — "
}

func usageStateText(r UsageRow) string {
	switch {
	case r.Status == "limited":
		return ""
	case r.Status == "disabled":
		return "disabled"
	case r.Status == "signed_out":
		return "signed out"
	case !r.Known:
		return "usage unknown"
	}
	return ""
}

func usageLimitedText(r UsageRow) string {
	switch {
	case r.Status != "limited":
		return ""
	case r.LimitedUntil > 0:
		return "limited until " + dTime(r.LimitedUntil, "f") + " (" + dTime(r.LimitedUntil, "R") + ") · "
	}
	return "limited · "
}

func usageFiveText(r UsageRow) string {
	five := "5h **" + boardPct(r.SessionPct) + "**"
	if r.SessionResetsAt > 0 {
		five += " · resets " + dTime(r.SessionResetsAt, "t") + " (" + dTime(r.SessionResetsAt, "R") + ")"
	}
	return five
}

func usageWeekSuffix(r UsageRow) string {
	var sfx strings.Builder
	for _, e := range r.Extra {
		sfx.WriteString(" · " + mdEscape(e.Label) + " " + boardPct(e.Pct))
	}
	if r.Stale {
		sfx.WriteString(" · ⚠ stale")
	}
	if r.Err != "" {
		sfx.WriteString(" · ⚠ " + mdEscape(r.Err))
	}
	return sfx.String()
}

func usageWeekLine(r UsageRow, detail bool) string {
	week := "　week **" + boardPct(r.WeeklyPct) + "**"
	if r.WeeklyResetsAt > 0 {
		week += " · resets " + dTime(r.WeeklyResetsAt, "f")
	}
	if detail {
		week += usageWeekSuffix(r)
	}
	return week
}

func usageRowLines(r UsageRow, detail bool) []string {
	head := usageHead(r)
	if text := usageStateText(r); text != "" {
		return []string{head + text}
	}
	return []string{head + usageLimitedText(r) + usageFiveText(r), usageWeekLine(r, detail)}
}

func renderUsageBoard(host string, now time.Time, rows []UsageRow, detail bool) string {
	lines := []string{
		usageBoardMarker(host),
		"Updated " + dTime(now.UnixMilli(), "R") + " · times show in your local time zone",
	}
	var next *UsageRow
	for i := range rows {
		r := &rows[i]
		if r.Status == "limited" && r.LimitedUntil > 0 && (next == nil || r.LimitedUntil < next.LimitedUntil) {
			next = r
		}
	}
	if next != nil {
		lines = append(lines, "Next free: **"+mdEscape(next.ID)+"** "+dTime(next.LimitedUntil, "R"))
	}
	lines = append(lines, "")
	if len(rows) == 0 {
		lines = append(lines, "No Claude accounts are registered.")
	}
	for _, r := range rows {
		lines = append(lines, usageRowLines(r, detail)...)
	}
	return strings.Join(lines, "\n")
}

func utf16Len(s string) int { return len(utf16.Encode([]rune(s))) }

func RenderUsageBoard(host string, now time.Time, rows []UsageRow) string {
	out := renderUsageBoard(host, now, rows, true)
	if utf16Len(out) <= usageBoardMaxChars {
		return out
	}
	out = renderUsageBoard(host, now, rows, false)
	if utf16Len(out) <= usageBoardMaxChars {
		return out
	}
	lines := strings.Split(out, "\n")
	for len(lines) > 1 && utf16Len(strings.Join(lines, "\n")+"\n…") > usageBoardMaxChars {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n") + "\n…"
}

type UsageBoardOptions struct {
	Channels  []string
	Host      string
	Interval  time.Duration
	Source    func(ctx context.Context) ([]UsageRow, error)
	StatePath string
	Bus       *EventBus
	Now       func() time.Time
}

type usageBoardState struct {
	Messages   map[string]string `json:"messages"`
	PinPending map[string]bool   `json:"pin_pending,omitempty"`
}

type usageBoard struct {
	d   *Discord
	opt UsageBoardOptions

	st      usageBoardState
	ready   map[string]bool
	lastPin map[string]time.Time
	lastErr map[string]string
}

func RunUsageBoard(ctx context.Context, d *Discord, opt UsageBoardOptions) {
	if d == nil || opt.Source == nil || len(opt.Channels) == 0 {
		return
	}
	if opt.Interval <= 0 {
		opt.Interval = defaultUsageBoardInterval
	}
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if opt.StatePath == "" {
		opt.StatePath = UsageBoardStatePath()
	}
	b := &usageBoard{d: d, opt: opt, ready: map[string]bool{}, lastPin: map[string]time.Time{}, lastErr: map[string]string{}}
	b.loadState()
	b.tick(ctx)
	t := time.NewTicker(opt.Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			b.tick(ctx)
		}
	}
}

func (b *usageBoard) loadState() {
	b.st = usageBoardState{Messages: map[string]string{}, PinPending: map[string]bool{}}
	raw, err := os.ReadFile(b.opt.StatePath)
	if err != nil {
		return
	}
	var f usageBoardState
	if json.Unmarshal(raw, &f) != nil {
		return
	}
	for k, v := range f.Messages {
		if v != "" {
			b.st.Messages[k] = v
		}
	}
	for k, v := range f.PinPending {
		b.st.PinPending[k] = v
	}
}

func (b *usageBoard) saveState() {
	raw, err := json.MarshalIndent(b.st, "", "  ")
	if err == nil {
		err = writeFileAtomic0600(b.opt.StatePath, ".usage-board-*.tmp", raw)
	}
	if err != nil {
		b.report("state", "usage board: cannot save the state file: "+safeErr(err))
	}
}

func (b *usageBoard) report(key, text string) {
	if b.lastErr[key] == text {
		return
	}
	b.lastErr[key] = text
	b.opt.Bus.Publish(Event{Kind: EvError, Provider: "discord", Text: text})
}

func (b *usageBoard) tick(ctx context.Context) {
	rows, err := b.opt.Source(ctx)
	if err != nil {
		if ctx.Err() == nil {
			b.report("source", "usage board: usage source failed: "+safeErr(err))
		}
		return
	}
	delete(b.lastErr, "source")
	text := RenderUsageBoard(b.opt.Host, b.opt.Now(), rows)
	for _, ch := range b.opt.Channels {
		if ctx.Err() != nil {
			return
		}
		b.updateChannel(ctx, ch, text)
	}
}

func (b *usageBoard) updateChannel(ctx context.Context, ch, text string) {
	if !b.ready[ch] && !b.start(ctx, ch) {
		return
	}
	key := "edit:" + ch
	fail := func(what string, err error) {
		if ctx.Err() == nil {
			b.report(key, fmt.Sprintf("usage board: %s in channel %s failed: %s", what, ch, safeErr(err)))
		}
	}
	id := b.st.Messages[ch]
	if id != "" {
		err := b.d.EditMessage(ctx, ch, id, text)
		switch {
		case err == nil:
			delete(b.lastErr, key)
		case IsUnknownMessage(err):
			id = ""
			delete(b.st.Messages, ch)
			delete(b.st.PinPending, ch)
			b.saveState()
		default:
			fail("edit", err)
			return
		}
	}
	if id == "" {
		newID, err := b.d.PostMessage(ctx, ch, text)
		if err != nil {
			fail("post", err)
			return
		}
		delete(b.lastErr, key)
		b.st.Messages[ch] = newID
		b.st.PinPending[ch] = true
		delete(b.lastPin, ch)
		b.saveState()
	}
	b.tryPin(ctx, ch)
}

func (b *usageBoard) reportUnlessDone(ctx context.Context, key, text string) {
	if ctx.Err() == nil {
		b.report(key, text)
	}
}

func (b *usageBoard) resolvePin(ch, id string, pins []PinnedMessage) {
	pinned := false
	for _, p := range pins {
		pinned = pinned || p.ID == id
	}
	b.st.PinPending[ch] = !pinned
	b.saveState()
}

func (b *usageBoard) ownBoardPin(ctx context.Context, pins []PinnedMessage) (string, error) {
	marker := usageBoardMarker(b.opt.Host)
	for _, p := range pins {
		if first, _, _ := strings.Cut(p.Content, "\n"); first != marker {
			continue
		}
		bot, err := b.d.BotUserID(ctx)
		if err != nil {
			return "", err
		}
		if p.AuthorID == bot {
			return p.ID, nil
		}
	}
	return "", nil
}

func (b *usageBoard) adopt(ctx context.Context, ch string, pins []PinnedMessage) bool {
	id, err := b.ownBoardPin(ctx, pins)
	if err != nil {
		b.reportUnlessDone(ctx, "start:"+ch, "usage board: cannot read the bot user id: "+safeErr(err))
		return false
	}
	if id != "" {
		b.st.Messages[ch] = id
		b.st.PinPending[ch] = false
		b.saveState()
	}
	b.ready[ch] = true
	return true
}

func (b *usageBoard) start(ctx context.Context, ch string) bool {
	id := b.st.Messages[ch]
	if _, known := b.st.PinPending[ch]; id != "" && known {
		b.ready[ch] = true
		return true
	}
	key := "start:" + ch
	pins, err := b.d.ListPins(ctx, ch)
	if err != nil {
		b.reportUnlessDone(ctx, key, fmt.Sprintf("usage board: cannot list the pins of channel %s: %s", ch, safeErr(err)))
		return id != ""
	}
	delete(b.lastErr, key)
	if id == "" {
		return b.adopt(ctx, ch, pins)
	}
	b.resolvePin(ch, id, pins)
	b.ready[ch] = true
	return true
}

func (b *usageBoard) tryPin(ctx context.Context, ch string) {
	id := b.st.Messages[ch]
	if id == "" || !b.st.PinPending[ch] {
		return
	}
	now := b.opt.Now()
	if last, ok := b.lastPin[ch]; ok && now.Sub(last) < usageBoardPinRetry {
		return
	}
	b.lastPin[ch] = now
	key := "pin:" + ch
	err := b.d.PinMessage(ctx, ch, id)
	if err == nil {
		delete(b.lastErr, key)
		b.st.PinPending[ch] = false
		b.saveState()
		return
	}
	if ctx.Err() != nil {
		return
	}
	text := fmt.Sprintf("usage board: cannot pin the message in channel %s: %s", ch, safeErr(err))
	var de *DiscordAPIError
	if errors.As(err, &de) && de.Status == 403 {
		text += `; the bot needs the "Pin Messages" permission in that channel`
	}
	b.report(key, text)
}
