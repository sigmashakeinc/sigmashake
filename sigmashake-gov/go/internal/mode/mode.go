package mode

import (
	"encoding/json"
	"os"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

const (
	On    = "on"
	Soft  = "soft"
	Audit = "audit"
	Off   = "off"
)

func Valid(v string) bool {
	switch v {
	case On, Soft, Audit, Off:
		return true
	}
	return false
}

const stateFileName = "mode-state.json"

func Effective() string {
	data, err := os.ReadFile(config.Path(stateFileName))
	if err != nil {
		return On
	}
	var raw struct {
		Mode    string  `json:"mode"`
		RearmAt float64 `json:"rearmAt"`
	}
	if json.Unmarshal(data, &raw) != nil || !Valid(raw.Mode) {
		return On
	}
	if raw.RearmAt > 0 && time.Now().UnixMilli() >= int64(raw.RearmAt) {
		return On
	}
	return raw.Mode
}

func Apply(res *wire.EvalResult, m string) {
	if res == nil {
		return
	}
	switch m {
	case Audit:
		if res.Decision == wire.Block || res.Decision == wire.Ask || res.Decision == wire.Force {
			res.Decision = wire.Log
			res.Substitute = ""
			res.Run = ""
			res.Webhook = ""
		}
	case Soft:
		switch res.Decision {
		case wire.Block:
			res.Decision = wire.Ask
		case wire.Ask:
			res.Decision = wire.Log
		case wire.Force:
			res.Decision = wire.Log
			res.Substitute = ""
			res.Run = ""
			res.Webhook = ""
		}
	}
}
