package server

import (
	"log"
	"net/http"

	"github.com/sigmashakeinc/ssg-go/internal/chatbridge"
)

type chatbridgeMirrorJSON struct {
	Enabled        bool   `json:"enabled"`
	Running        bool   `json:"running"`
	ChannelID      string `json:"channel_id,omitempty"`
	Host           string `json:"host"`
	Commands       string `json:"commands"`
	MirrorBindings int    `json:"mirror_bindings"`
	BlockedReason  string `json:"mirror_blocked_reason,omitempty"`
	Note           string `json:"note,omitempty"`
}

func (m *chatbridgeManager) mirrorSnapshot() chatbridgeMirrorJSON {
	v := m.view()
	m.mu.Lock()
	running := m.cancel != nil
	m.mu.Unlock()
	out := chatbridgeMirrorJSON{
		Enabled: v.cfg.Discord.Mirror, Running: running, ChannelID: v.cfg.MirrorChannel(),
		Host: v.cfg.HostLabel(), Commands: v.cfg.CommandsMode(),
		MirrorBindings: v.rt.MirrorBindings(), BlockedReason: v.rt.MirrorBlockedReason(),
	}
	switch {
	case !out.Enabled:
	case v.cfg.Discord.BotToken == "":
		out.Note = "no Discord bot token in the chatbridge config"
	case out.ChannelID == "":
		out.Note = "no channel: set channel_id or discord.channel_ids"
	case !running:
		out.Note = "the bridge is not running (check the config)"
	case !containsID(v.cfg.Discord.ChannelIDs, out.ChannelID):
		out.Note = "the channel is not in discord.channel_ids: mirror threads are read-only"
	}
	return out
}

func containsID(list []string, id string) bool {
	for _, v := range list {
		if v == id {
			return true
		}
	}
	return false
}

func (m *chatbridgeManager) handleMirrorState(w http.ResponseWriter, _ *http.Request) {
	if !m.gateOK(w) {
		return
	}
	writeJSON(w, http.StatusOK, m.mirrorSnapshot())
}

func (m *chatbridgeManager) handleMirrorSet(w http.ResponseWriter, req *http.Request) {
	if !m.gateOK(w) {
		return
	}
	var patch chatbridge.MirrorPatch
	if err := readJSONBody(req, &patch); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if err := patch.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := chatbridge.SaveMirror(chatbridge.ConfigPath(), patch); err != nil {
		log.Printf("[chatbridge] save mirror settings: %v", err)
		writeError(w, http.StatusInternalServerError, "could not store the settings")
		return
	}
	m.reload()
	writeJSON(w, http.StatusOK, m.mirrorSnapshot())
}
