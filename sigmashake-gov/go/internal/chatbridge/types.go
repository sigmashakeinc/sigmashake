package chatbridge

import (
	"context"
	"time"
)

type Inbound struct {
	Provider    string `json:"provider"`
	ChannelID   string `json:"channel_id"`
	ThreadID    string `json:"thread_id"`
	MessageID   string `json:"message_id"`
	UserID      string `json:"user_id"`
	UserName    string `json:"user_name"`
	Text        string `json:"text"`
	MentionsBot bool   `json:"mentions_bot"`
	Kind        string `json:"kind,omitempty"`
}

const KindThreadRename = "thread.rename"

const (
	StateDisconnected = "disconnected"
	StateConnecting   = "connecting"
	StateConnected    = "connected"
	StateDegraded     = "degraded"
)

type ConnStatus struct {
	State  string    `json:"state"`
	Detail string    `json:"detail"`
	Since  time.Time `json:"since"`
}

type Transport interface {
	Name() string
	Run(ctx context.Context, in chan<- Inbound) error
	Reply(ctx context.Context, channelID, threadID, text string) error
	StartThread(ctx context.Context, channelID, messageID, title string) (threadID string, err error)
	Status() ConnStatus
}

type AgentInfo struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type SpawnRequest struct {
	Agent      string
	Project    string
	ProjectDir string
	Account    string
	Title      string
}

type SessionInfo struct {
	ID      string    `json:"id"`
	Agent   string    `json:"agent"`
	Project string    `json:"project"`
	Account string    `json:"account"`
	Title   string    `json:"title,omitempty"`
	Host    string    `json:"host,omitempty"`
	Cwd     string    `json:"cwd,omitempty"`
	Live    bool      `json:"live,omitempty"`
	Created time.Time `json:"created,omitempty"`
}

type Spawner interface {
	Agents() []AgentInfo
	Accounts() []string
	Spawn(SpawnRequest) (SessionInfo, error)
	Write(sessionID, text string) error
	SetTitle(sessionID, expect, title string) (bool, error)
	Alive(sessionID string) bool
	Stop(sessionID string) error
	Screen(sessionID string, maxLines int) (string, error)
	Subscribe(sessionID string) (<-chan []byte, func(), error)
	TranscriptPath(sessionID string) (string, bool)
}
