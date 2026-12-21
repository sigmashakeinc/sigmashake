package chatbridge

import (
	"context"
	"errors"
	"strconv"
	"strings"
)

func (r *Router) handleInputInteraction(ia Interaction) {
	token, fp, act, ok := parseInputCustomID(ia.CustomID)
	if !ok {
		return
	}
	ctx := r.baseContext(context.Background())
	w := r.iw
	w.mu.Lock()
	n := w.notifier
	w.mu.Unlock()
	if n == nil {
		return
	}
	if reason := r.inputRefusal(ia); reason != "" {
		if !w.refuseOK(ia.UserID, r.now()) {
			return
		}
		w.mu.Lock()
		w.refused++
		w.mu.Unlock()
		r.deny(Inbound{ChannelID: ia.ChannelID, UserID: ia.UserID}, "discord", reason)
		r.auditAccess(AccessRecord{Provider: "discord", UserID: ia.UserID, Action: AccessActionNeedsInput, Reason: reason})
		text := "Not allowed: your Discord user cannot answer prompts. Nothing was typed."
		if err := n.ReplyInteraction(ctx, ia, text); err != nil {
			w.fail("reply: " + r.reason(err))
		}
		return
	}
	if act == actReply && ia.Type == InteractionComponent {
		r.inputOpenModal(ctx, n, ia, token, fp)
		return
	}
	if err := n.AckInteraction(ctx, ia); err != nil {
		w.fail("ack: " + r.reason(err))
		return
	}
	r.inputAnswer(ctx, n, ia, token, fp, act)
}

func (r *Router) inputRefusal(ia Interaction) string {
	switch {
	case !r.iw.cardChannelOK(ia.ChannelID, ia.MessageID, r.cfg.channelAllowed("discord", ia.ChannelID)):
		return "channel"
	case !r.cfg.userAllowed("discord", ia.UserID):
		return "user"
	}
	return ""
}

func (r *Router) inputLiveMeta(token string) (SessionMeta, bool) {
	lister, ok := r.sp.(SessionLister)
	if !ok {
		return SessionMeta{}, false
	}
	for _, m := range lister.LiveSessions() {
		if sessionToken(m.ID) == token && r.sp.Alive(m.ID) {
			return m, true
		}
	}
	return SessionMeta{}, false
}

func (w *inputWatch) boundPost(sessionID, messageID, slot string) *inputPost {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.posts[sessionID]
	if p == nil || p.messageID != messageID || p.slot() != slot || p.answered || p.unverified {
		return nil
	}
	return p
}

func (r *Router) inputCurrent(sessionID, fp string) (inputPrompt, bool, error) {
	scr, err := r.sp.Screen(sessionID, screenLines)
	if err != nil {
		return inputPrompt{}, false, err
	}
	cur, found := detectNeedsInput(sessionID, scr)
	return cur, found && cur.Fingerprint == fp, nil
}

const (
	msgStale       = "Already answered, or the prompt changed. Nothing was typed."
	msgPasswordLoc = "Password prompts are answered locally. Nothing was typed."
	msgReplyYesNo  = "Reply is only available for yes/no prompts. Nothing was typed."
	msgShell       = "The shell, not a program, reads the keyboard. Nothing was typed."
	msgUngoverned  = "This session is ungoverned: the reply box is disabled. Nothing was typed."
)

func (r *Router) inputOpenModal(ctx context.Context, n InputNotifier, ia Interaction, token, fp string) {
	w := r.iw
	reply := func(text string) {
		if err := n.ReplyInteraction(ctx, ia, text); err != nil {
			w.fail("reply: " + r.reason(err))
		}
	}
	m, ok := r.inputLiveMeta(token)
	if !ok || w.boundPost(m.ID, ia.MessageID, fp) == nil {
		reply(msgStale)
		return
	}
	promptFP, _ := splitSlot(fp)
	cur, same, err := r.inputCurrent(m.ID, promptFP)
	if msg := inputModalRefusal(m, cur, same, err); msg != "" {
		reply(msg)
		return
	}
	name := sanitizeTitle(redactNeedsInput(r.bus, m.Title))
	if name == "" {
		name = m.ID
	}
	if err := n.OpenInputModal(ctx, ia, inputCustomID(m.ID, fp, actModal), "Reply to "+name, "Text to type, then Enter"); err != nil {
		w.fail("modal: " + r.reason(err))
	}
}

func inputModalRefusal(m SessionMeta, cur inputPrompt, same bool, err error) string {
	switch {
	case err != nil:
		return "The screen is not available. Nothing was typed."
	case !same:
		return msgStale
	case cur.secret():
		return msgPasswordLoc
	case shellForeground(m):
		return msgShell
	case m.Ungoverned:
		return msgUngoverned
	case cur.Kind != inputKindYesNo:
		return msgReplyYesNo
	}
	return ""
}

func inputWho(ia Interaction) string {
	name := sanitizeTitle(strings.NewReplacer("`", "'", "@", "", "<", "", ">", "", "*", "", "_", "").Replace(ia.UserName))
	if name == "" {
		return "someone"
	}
	return name
}

func (r *Router) inputAnswer(ctx context.Context, n InputNotifier, ia Interaction, token, fp, act string) {
	w := r.iw
	followup := func(text string) {
		if err := n.FollowupInteraction(ctx, ia, text); err != nil {
			w.fail("followup: " + r.reason(err))
		}
	}
	m, ok := r.inputLiveMeta(token)
	if !ok {
		followup(msgStale)
		return
	}
	sid := m.ID
	if !w.tryClaim(sid) {
		followup("Another input for this session is in flight. Nothing was typed.")
		return
	}
	defer w.release(sid)
	releaseLane := holdInputLane(ctx, r.sp, sid, r.laneWait)
	defer releaseLane()

	post := w.boundPost(sid, ia.MessageID, fp)
	if post == nil {
		followup(msgStale)
		r.inputClearStale(ctx, n, sid, ia)
		return
	}
	promptFP, _ := splitSlot(fp)
	cur, ok := r.inputAnswerCheck(sid, m, act, promptFP, followup)
	if !ok {
		return
	}

	what, ok := r.inputType(ctx, ia, m, cur, act, promptFP, followup)
	releaseLane()
	if !ok {
		return
	}
	r.markInput(sid)
	r.pub(Event{Kind: EvSessionInput, Provider: "discord", ChannelID: ia.ChannelID, User: ia.UserID,
		SessionID: sid, Agent: m.Agent, Text: what})
	r.auditAccess(AccessRecord{Provider: "discord", UserID: ia.UserID, Action: AccessActionNeedsInput, SessionID: sid, Allowed: true})
	r.inputAnswerClose(ctx, n, ia, sid, post, promptFP, what)
}

func (r *Router) inputAnswerCheck(sid string, m SessionMeta, act, promptFP string, followup func(string)) (inputPrompt, bool) {
	cur, same, err := r.inputCurrent(sid, promptFP)
	if err != nil {
		followup("The screen is not available. Nothing was typed.")
		return cur, false
	}
	if !same {
		followup(msgStale)
		return cur, false
	}
	if cur.secret() {
		followup(msgPasswordLoc)
		return cur, false
	}
	if act != actEsc && shellForeground(m) {
		followup(msgShell)
		return cur, false
	}
	return cur, true
}

func (r *Router) inputAnswerClose(ctx context.Context, n InputNotifier, ia Interaction, sid string, post *inputPost, promptFP, what string) {
	w := r.iw
	_ = r.sleep(ctx, r.verifyDelay)
	_, stillOpen, err := r.inputCurrent(sid, promptFP)
	stillOpen = stillOpen && err == nil
	who := inputWho(ia)
	if stillOpen {
		r.inputQueueEdit(ctx, n, ia.ChannelID, ia.MessageID,
			composeContent(post.body, who+" sent "+what+", but the prompt is still open."), post.rows)
	} else {
		r.inputQueueEdit(ctx, n, ia.ChannelID, ia.MessageID,
			composeContent(post.body, "Answered by "+who+": "+what), disabledRows(post.rows))
	}
	w.mu.Lock()
	if w.posts[sid] == post {
		post.answered = !stillOpen
		w.saveLocked()
	}
	if !stillOpen {
		w.answered++
	}
	w.mu.Unlock()
}

func (r *Router) inputClearStale(ctx context.Context, n InputNotifier, sessionID string, ia Interaction) {
	if ia.MessageID == "" {
		return
	}
	w := r.iw
	w.mu.Lock()
	cur := w.posts[sessionID]
	current := cur != nil && cur.messageID == ia.MessageID
	pending := false
	for _, j := range w.retire {
		pending = pending || (j.channel == ia.ChannelID && j.message == ia.MessageID)
	}
	w.mu.Unlock()
	if current || pending {
		return
	}
	r.inputQueueEdit(ctx, n, ia.ChannelID, ia.MessageID, "", nil)
}

func (r *Router) inputType(ctx context.Context, ia Interaction, m SessionMeta, cur inputPrompt, act, fp string, followup func(string)) (string, bool) {
	switch {
	case act == actEsc:
		return r.inputTypeEsc(ctx, ia, m, followup)

	case strings.HasPrefix(act, actOption) && cur.Kind == inputKindMenu:
		return r.inputTypeOption(m.ID, ia.UserID, cur, act, followup)

	case actIsYesNo(act) && cur.Kind == inputKindYesNo:
		return r.inputTypeYesNo(ctx, m.ID, ia.UserID, cur, act, fp, followup)

	case act == actEnter && cur.Kind == inputKindEnter:
		if err := r.writeAnswer(m.ID, "\r"); err != nil {
			return r.inputTypeFail(m.ID, ia.UserID, err, followup)
		}
		return "Enter", true

	case act == actModal:
		return r.inputTypeModal(ctx, ia, m, cur, fp, followup)
	}
	followup("That button does not fit the prompt. Nothing was typed.")
	return "", false
}

func actIsYesNo(act string) bool { return act == actYes || act == actNo }

func (r *Router) inputTypeFail(sid, user string, err error, followup func(string)) (string, bool) {
	r.auditPartial("discord", user, AccessActionNeedsInput, sid, err)
	r.pub(Event{Kind: EvError, Provider: "discord", SessionID: sid, Text: "write: " + err.Error()})
	followup("Could not send the input to the session: " + r.reason(err))
	return "", false
}

func inputTypeLate(sent bool, text string) string {
	if sent {
		return text
	}
	return text + " (the prompt closed before Enter, so Enter was not sent)"
}

func (r *Router) inputTypeEsc(ctx context.Context, ia Interaction, m SessionMeta, followup func(string)) (string, bool) {
	t := r.transport("discord")
	b := Binding{Provider: "discord", ChannelID: ia.ChannelID, SessionID: m.ID, Agent: m.Agent, State: BindingActive}
	if t == nil || !r.writeKey(ctx, t, Inbound{Provider: "discord", ChannelID: ia.ChannelID, UserID: ia.UserID}, b, escKey, "key Escape") {
		followup("Could not send Esc to the session.")
		return "", false
	}
	return "Esc", true
}

func (r *Router) inputTypeOption(sid, user string, cur inputPrompt, act string, followup func(string)) (string, bool) {
	opt, picked, _ := chooseOption(cur.Menu, strings.TrimPrefix(act, actOption))
	if !picked {
		followup("No such option. Nothing was typed.")
		return "", false
	}
	if err := r.writeAnswer(sid, strconv.Itoa(opt.Num)); err != nil {
		return r.inputTypeFail(sid, user, err, followup)
	}
	return "option " + strconv.Itoa(opt.Num) + ": " + clipExact(redactNeedsInput(r.bus, opt.Text), 80), true
}

func (r *Router) inputTypeYesNo(ctx context.Context, sid, user string, cur inputPrompt, act, fp string, followup func(string)) (string, bool) {
	word := cur.NoWord
	if act == actYes {
		word = cur.YesWord
	}
	return r.inputTypeSubmit(ctx, sid, user, word, word, fp, followup)
}

func (r *Router) inputTypeSubmit(ctx context.Context, sid, user, line, desc, fp string, followup func(string)) (string, bool) {
	sent, err := r.submitChecked(ctx, sid, line, fp)
	if errors.Is(err, errPromptMoved) {
		followup(msgStale)
		return "", false
	}
	if err != nil {
		return r.inputTypeFail(sid, user, err, followup)
	}
	return inputTypeLate(sent, desc), true
}

func (r *Router) inputTypeModal(ctx context.Context, ia Interaction, m SessionMeta, cur inputPrompt, fp string, followup func(string)) (string, bool) {
	if m.Ungoverned {
		followup(msgUngoverned)
		return "", false
	}
	if cur.Kind != inputKindYesNo {
		followup(msgReplyYesNo)
		return "", false
	}
	line := sanitizeInput(ia.Values[modalTextField])
	switch {
	case line == "":
		followup("Nothing to send: the reply has no text.")
		return "", false
	case strings.HasPrefix(line, "!"):
		r.deny(Inbound{ChannelID: ia.ChannelID, UserID: ia.UserID}, "discord", "shell-mode")
		followup("Shell mode (!) is disabled from chat. Nothing was typed.")
		return "", false
	}
	return r.inputTypeSubmit(ctx, m.ID, ia.UserID, line, "a typed reply ("+strconv.Itoa(len([]rune(line)))+" characters)", fp, followup)
}

var errPromptMoved = errors.New("the prompt changed before the input was typed")

const echoLines = 40

func echoOnly(base, now []string, typed string) bool {
	if len(base) == 0 || len(now) < len(base) {
		return false
	}
	last := len(base) - 1
	for i := 0; i < last; i++ {
		if now[i] != base[i] {
			return false
		}
	}
	tail := strings.Join(now[last:], "")
	if !strings.HasPrefix(tail, base[last]) {
		return false
	}
	squash := func(s string) string { return strings.Join(strings.Fields(s), "") }
	return strings.HasPrefix(squash(typed), squash(tail[len(base[last]):]))
}

func (r *Router) promptHeld(sessionID, fp string, base []string, typed string) bool {
	scr, err := r.sp.Screen(sessionID, screenLines)
	if err != nil {
		return false
	}
	if cur, found := detectNeedsInput(sessionID, scr); found && cur.Fingerprint == fp {
		return true
	}
	return echoOnly(base, lastNonEmptyLines(normalizeInputScreen(scr), echoLines), typed)
}

func (r *Router) submitChecked(ctx context.Context, sessionID, line, fp string) (bool, error) {
	scr, err := r.sp.Screen(sessionID, screenLines)
	if err != nil {
		return false, err
	}
	if cur, found := detectNeedsInput(sessionID, scr); !found || cur.Fingerprint != fp {
		return false, errPromptMoved
	}
	base := lastNonEmptyLines(normalizeInputScreen(scr), echoLines)
	if err := r.writeAnswer(sessionID, line); err != nil {
		return false, err
	}
	if err := r.sleep(ctx, r.submitDelay); err != nil {
		return false, &textTypedError{err}
	}
	if !r.promptHeld(sessionID, fp, base, line) {
		return false, nil
	}
	if err := r.writeAnswer(sessionID, "\r"); err != nil {
		return false, &textTypedError{err}
	}
	return true, nil
}

func (r *Router) submitLine(ctx context.Context, sessionID, line string) error {
	if err := r.sp.Write(sessionID, line); err != nil {
		return err
	}
	if err := r.sleep(ctx, r.submitDelay); err != nil {
		return &textTypedError{err}
	}
	if err := r.sp.Write(sessionID, "\r"); err != nil {
		return &textTypedError{err}
	}
	return nil
}
