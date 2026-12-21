package accept

import (
	"context"
	"log"
	"time"
)

const gatewayBreakerFor = 10 * time.Minute

func (c *ClaudeJudge) gatewayBreakerOpen() bool {
	c.acctMu.Lock()
	defer c.acctMu.Unlock()
	if c.gwUntil.IsZero() {
		return false
	}
	if c.clock().Before(c.gwUntil) {
		return true
	}
	c.gwUntil = time.Time{}
	log.Printf("[accept/judge] gateway breaker closed: the judge tries the gateway again")
	return false
}

func (c *ClaudeJudge) openGatewayBreaker(err error) {
	c.setGatewayBreaker(err)
	c.dropGatewayWarm()
}

func (c *ClaudeJudge) setGatewayBreaker(err error) {
	now := c.clock()
	c.acctMu.Lock()
	defer c.acctMu.Unlock()
	if now.Before(c.gwUntil) {
		return
	}
	c.gwUntil = now.Add(gatewayBreakerFor)
	log.Printf("[accept/judge] gateway breaker open for %s (%s): the judge uses the local Claude accounts",
		gatewayBreakerFor, gatewayFailReason(err))
}

func (c *ClaudeJudge) dropGatewayWarm() {
	c.pool.mu.Lock()
	defer c.pool.mu.Unlock()
	if w := c.pool.slot; w != nil && w.key == gatewayKey {
		killWarm(w)
		c.pool.slot = nil
	}
}

func (c *ClaudeJudge) GatewayBreakerUntil() time.Time {
	if !c.gatewayBreakerOpen() {
		return time.Time{}
	}
	c.acctMu.Lock()
	defer c.acctMu.Unlock()
	return c.gwUntil
}

func (c *ClaudeJudge) judgeGatewayFirst(ctx context.Context, bin, prompt string, timeout time.Duration) (Verdict, error) {
	v, err := c.judgeCold(ctx, bin, prompt, timeout, gatewayKey)
	if !gatewayFailed(err) {
		if err != nil && ctx.Err() == nil {
			log.Printf("[accept/judge] path=gateway account %s failed, no local fallback: %v", gatewayKey, err)
		}
		return v, err
	}
	c.openGatewayBreaker(err)
	return c.judgeLocal(ctx, bin, prompt, timeout, err)
}
