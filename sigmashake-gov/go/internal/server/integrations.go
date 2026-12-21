package server

import "time"

var (
	startDiscordApprovalsFn = StartDiscordApprovalsLive
	startChatBridgeFn       = (*Server).StartChatBridge
)

var chatbridgeBootWaitHook func()

var chatbridgeBootWaitMax = 2 * time.Second

func (s *Server) StartIntegrations(baseURL string) {
	var m *chatbridgeManager
	if s.router != nil {
		m = s.router.chatbridge
	}
	m.expectBootStart()
	if discordApprovalsConfiguredFn() && s.discordPending.CompareAndSwap(false, true) {
		discordStartPending.Add(1)
	}
	s.afterAccept("discord+chatbridge", func(closed func() bool) func() {
		defer m.bootStarted()
		stopDiscord := func() func() {
			defer s.clearDiscordPending()
			return startDiscordApprovalsFn(baseURL, s.Token)
		}()
		if !closed() {
			startChatBridgeFn(s)
		}
		return func() {
			stopDiscord()
			m.stop()
		}
	}, func() {
		s.clearDiscordPending()
		m.bootStarted()
	})
}

var discordApprovalsConfiguredFn = func() bool {
	cfg := readDiscordApprovalsConfig(evalModeDashboardConfigPath())
	return cfg.botMode() && cfg.interactive && len(cfg.approvers) > 0
}

func (s *Server) clearDiscordPending() {
	if s.discordPending.CompareAndSwap(true, false) {
		discordStartPending.Add(-1)
	}
}
