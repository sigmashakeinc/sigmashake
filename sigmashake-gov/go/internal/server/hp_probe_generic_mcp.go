package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

var hpMCPTimeout = 3 * time.Second

const hpMCPTTL = 10 * time.Minute

type hpMCPKey = hpVerKey

type hpMCPEntry struct {
	res hpMCPResult
	at  time.Time
}

var hpMCPCache = struct {
	sync.Mutex
	m map[hpMCPKey]hpMCPEntry
}{m: map[hpMCPKey]hpMCPEntry{}}

var hpMCPNow = time.Now

func init() {
	hpMCPHandshake = hpMCPFactFor
	hpRegisterProbe("S4", func(c *hpCtx) {
		if col := c.Cols["generic-mcp"]; col != nil {
			hpEmitColumn(c, col)
		}
	})
	hpRegisterEnhancer("generic-mcp", hpEnhanceGenericMCP)
	hpCacheResets = append(hpCacheResets, func() {
		hpMCPCache.Lock()
		hpMCPCache.m = map[hpMCPKey]hpMCPEntry{}
		hpMCPCache.Unlock()
	})
}

var hpMCPProbeMu sync.Mutex

func hpMCPCached(key hpMCPKey) (hpMCPResult, bool) {
	hpMCPCache.Lock()
	defer hpMCPCache.Unlock()
	e, hit := hpMCPCache.m[key]
	if hit && hpMCPNow().Sub(e.at) < hpMCPTTL {
		return e.res, true
	}
	return hpMCPResult{}, false
}

func hpMCPFactFor(c *hpCtx) hpMCPResult {
	ssg := hpSsgBinary()
	if ssg == "" {
		return hpMCPResult{Reason: "no runnable ssg binary: the MCP server cannot start"}
	}
	key, ok := hpFileKey(ssg)
	if ok {
		if res, hit := hpMCPCached(key); hit {
			return res
		}
	}
	hpMCPProbeMu.Lock()
	defer hpMCPProbeMu.Unlock()
	if ok {
		if res, hit := hpMCPCached(key); hit {
			return res
		}
	}
	res := hpMCPProbe(ssg)
	if ok {
		hpMCPCache.Lock()
		hpMCPCache.m[key] = hpMCPEntry{res: res, at: hpMCPNow()}
		hpMCPCache.Unlock()
	}
	return res
}

type hpRPCLine struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result"`
}

func hpMCPScratchEnv(scratch, ssg string) []string {
	return []string{
		"PATH=" + os.Getenv("PATH"),
		"SSG_BIN=" + ssg,
		"HOME=" + scratch,
		"USERPROFILE=" + scratch,
		"SIGMASHAKE_TEST_DIR=" + scratch,
		"SIGMASHAKE_HOME=" + filepath.Join(scratch, ".sigmashake"),
		"SSG_DB_PATH=" + filepath.Join(scratch, "rules.db"),
		"XDG_CONFIG_HOME=" + filepath.Join(scratch, "config"),
		"XDG_DATA_HOME=" + filepath.Join(scratch, "data"),
		"TMPDIR=" + scratch,
	}
}

type hpMCPSession struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	lines chan string
}

func hpStartMCP(ctx context.Context, ssg, scratch string) (*hpMCPSession, error) {
	hpExecCount.Add(1)
	cmd := exec.CommandContext(ctx, ssg, "mcp-server")
	winhide.Hide(cmd)
	cmd.Env = hpMCPScratchEnv(scratch, ssg)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	s := &hpMCPSession{cmd: cmd, stdin: stdin, lines: make(chan string, 8)}
	go s.readLines(ctx, stdout)
	return s, nil
}

func (s *hpMCPSession) readLines(ctx context.Context, stdout io.Reader) {
	rd := bufio.NewReaderSize(stdout, 64<<10)
	for {
		line, err := rd.ReadString('\n')
		if text := strings.TrimSpace(line); text != "" {
			select {
			case s.lines <- text:
			case <-ctx.Done():
				return
			}
		}
		if err != nil {
			close(s.lines)
			return
		}
	}
}

func (s *hpMCPSession) stop() {
	if s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
	}
	_ = s.stdin.Close()
	_ = s.cmd.Wait()
}

func (s *hpMCPSession) send(msg string) bool {
	_, err := io.WriteString(s.stdin, msg+"\n")
	return err == nil
}

type hpMCPAnswers struct {
	serverName       string
	tools            []string
	gotInit, gotList bool
}

func (a *hpMCPAnswers) done() bool { return a.gotInit && a.gotList }

func (a *hpMCPAnswers) take(line string) {
	var msg hpRPCLine
	if json.Unmarshal([]byte(line), &msg) != nil {
		return
	}
	switch strings.TrimSpace(string(msg.ID)) {
	case "1":
		var r struct {
			ServerInfo struct {
				Name string `json:"name"`
			} `json:"serverInfo"`
		}
		if json.Unmarshal(msg.Result, &r) == nil {
			a.serverName, a.gotInit = r.ServerInfo.Name, true
		}
	case "2":
		var r struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		}
		if json.Unmarshal(msg.Result, &r) == nil {
			for _, t := range r.Tools {
				a.tools = append(a.tools, t.Name)
			}
			a.gotList = true
		}
	}
}

func (s *hpMCPSession) await(ctx context.Context) (*hpMCPAnswers, string) {
	ans := &hpMCPAnswers{}
	for !ans.done() {
		select {
		case <-ctx.Done():
			return nil, fmt.Sprintf("MCP handshake timed out after %s (child killed by pid)", hpMCPTimeout)
		case line, ok := <-s.lines:
			if !ok {
				return nil, "MCP handshake failed: ssg mcp-server exited before it answered tools/list"
			}
			ans.take(line)
		}
	}
	return ans, ""
}

func hpMCPVerdict(ssg string, ans *hpMCPAnswers, ms int64) hpMCPResult {
	for _, name := range ans.tools {
		if name == "ssg_evaluate" {
			return hpMCPResult{
				OK: true, Ms: ms,
				Detail: fmt.Sprintf("%s mcp-server answered initialize (%s) and tools/list (%d tools, ssg_evaluate listed) in %d ms; no tool was called",
					filepath.Base(ssg), ans.serverName, len(ans.tools), ms),
			}
		}
	}
	return hpMCPResult{Reason: fmt.Sprintf("MCP handshake answered, but tools/list (%d tools) does not list ssg_evaluate", len(ans.tools)), Ms: ms}
}

func hpMCPProbe(ssg string) hpMCPResult {
	scratch, err := os.MkdirTemp("", "ssg-hp-mcp-")
	if err != nil {
		return hpMCPResult{Reason: "MCP handshake not run: no scratch dir (" + err.Error() + ")"}
	}
	defer func() { _ = os.RemoveAll(scratch) }()
	ctx, cancel := context.WithTimeout(context.Background(), hpMCPTimeout)
	defer cancel()
	t0 := time.Now()
	s, err := hpStartMCP(ctx, ssg, scratch)
	if err != nil {
		return hpMCPResult{Reason: "MCP handshake not run: ssg mcp-server did not start (" + err.Error() + ")"}
	}
	defer s.stop()
	if !s.send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"ssg-harness-parity-probe","version":"1"}}}`) ||
		!s.send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`) ||
		!s.send(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`) {
		return hpMCPResult{Reason: "MCP handshake failed: ssg mcp-server closed its stdin"}
	}
	ans, reason := s.await(ctx)
	if ans == nil {
		return hpMCPResult{Reason: reason}
	}
	return hpMCPVerdict(ssg, ans, time.Since(t0).Milliseconds())
}

func hpEnhanceGenericMCP(c *hpCtx, col *hpColumn) {
	col.aFn = func(c *hpCtx) hpFactInfo {
		if c.DB == nil {
			return hpFactInfo{Text: "no audit DB handle in this call (zero-option snapshot)"}
		}
		mcp := hpMemoDo(c.Memo, "mcp", func() (hpMCPRows, bool) {
			rows, last, ok := hpAuditMCPRowsRead(c.bg, c.DB, c.now())
			return hpMCPRows{rows: rows, last: last}, ok
		})
		rows, last := mcp.rows, mcp.last
		if rows == 0 {
			return hpFactInfo{Text: "no audit rows with source mcp in 7 d"}
		}
		return hpFactInfo{Text: fmt.Sprintf("%d MCP-routed audit rows (source mcp) in 7 d, last %d; no transcript join source for generic-mcp, so attribution is unproven", rows, last)}
	}
	col.sFn = func(c *hpCtx) hpFactInfo {
		return hpFactInfo{Text: "SSG sets SSG_SESSION_ID once per ssg mcp-server process (cli/mcp_server.go:175-178): the id names one MCP connection, not an agent session, and the host supplies no session id"}
	}
	col.extra["session-scoping"] = "Decided partial: session = one ssg mcp-server process, not an agent session."
}
