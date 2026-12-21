package server

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

var hpAgyHelpCache = struct {
	sync.Mutex
	m map[hpVerKey]string
}{m: map[hpVerKey]string{}}

func init() {
	hpRegisterProbe("S3", func(c *hpCtx) {
		for _, hid := range []string{"cursor", "opencode", "antigravity", "agy"} {
			if col := c.Cols[hid]; col != nil {
				hpEmitColumn(c, col)
			}
		}
	})
	hpRegisterEnhancer("agy", hpEnhanceAgy)
	hpCacheResets = append(hpCacheResets, func() {
		hpAgyHelpCache.Lock()
		hpAgyHelpCache.m = map[hpVerKey]string{}
		hpAgyHelpCache.Unlock()
	})
}

var hpAgyApprovalFlagRE = lazyRe(`(?i)(yolo|auto-?accept|approval[- ]mode|permission[- ]mode|dangerously|skip[- ]permissions|always[- ]approve)`)

func hpAgyHelpText(path string) string {
	key, ok := hpFileKey(path)
	if ok {
		hpAgyHelpCache.Lock()
		v, hit := hpAgyHelpCache.m[key]
		hpAgyHelpCache.Unlock()
		if hit {
			return v
		}
	}
	out, err := hpRunCapture(5*time.Second, path, "--help")
	text := ""
	if err == nil {
		text = string(out)
		if len(text) > 64<<10 {
			text = text[:64<<10]
		}
	}
	if ok {
		hpAgyHelpCache.Lock()
		hpAgyHelpCache.m[key] = text
		hpAgyHelpCache.Unlock()
	}
	return text
}

func hpEnhanceAgy(c *hpCtx, col *hpColumn) {
	if col.loc.Kind != "cli" {
		return
	}
	help := hpAgyHelpText(col.loc.Path)
	var note string
	switch {
	case strings.TrimSpace(help) == "":
		note = "The agy --help output could not be read on this host."
	case hpAgyApprovalFlagRE().MatchString(help):
		note = fmt.Sprintf("The agy --help output mentions an approval or bypass flag (%q): the catalog 'none' claim needs a re-audit.",
			hpAgyApprovalFlagRE().FindString(help))
	default:
		note = "The agy --help output on this host lists no approval-mode or bypass flag."
	}
	for _, cp := range []string{"approval-modes", "bypass-mode-guard"} {
		col.extra[cp] = note
	}
}
