package daemon

import (
	"encoding/json"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/netallow"
	"github.com/sigmashakeinc/ssg-go/internal/procancestry"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

var relaxProcSource procancestry.Source = procancestry.Host

type relaxEvaluator interface {
	EvalRelaxedCwd(tool string, input json.RawMessage, pid int, cwd string, rweEnable bool, relax func(ruleID string) bool) (res *wire.EvalResult, matched, relaxed bool, err error)
}

func (d *Daemon) netAllowStore() *netallow.Store {
	if s := d.netAllow.Load(); s != nil {
		return s
	}
	d.netAllow.CompareAndSwap(nil, netallow.NewStore(netallow.StorePath()))
	return d.netAllow.Load()
}

func (d *Daemon) paneRelaxes(pane string, pid int) bool {
	root, ok := d.netAllowStore().Root(pane)
	return ok && procancestry.IsAncestor(relaxProcSource, root.PID, root.Start, pid)
}

func (d *Daemon) evalForRequest(req *reqIn, input json.RawMessage) (*wire.EvalResult, bool, error) {
	rwe := config.HookRuleWriteEnforcement()
	if pane := req.TerminalSessionID; pane != "" {
		if re, ok := d.eval.(relaxEvaluator); ok && d.paneRelaxes(pane, req.PID) {
			res, matched, relaxed, err := re.EvalRelaxedCwd(req.Tool, input, req.PID, req.Cwd, rwe, netallow.IsEgressAskRuleID)
			if err == nil && !matched && relaxed {
				return &wire.EvalResult{
					Decision: wire.Allow,
					RuleID:   netallow.RuleID,
					Reason:   netallow.Reason,
				}, true, nil
			}
			return res, matched, err
		}
	}
	return evalWithCwd(d.eval, req.Tool, input, req.PID, req.Cwd, rwe)
}
