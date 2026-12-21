package cli

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

const replitMcpEndpointEnv = "SSG_REPLIT_MCP_URL"

var errReplitMcpNotConfigured = fmt.Errorf("replit: MCP endpoint not configured: set %s to the HTTPS URL of your ssg-governance MCP server, or turn the MCP toggle off", replitMcpEndpointEnv)

func replitMcpEndpoint() string {
	return strings.TrimRight(strings.TrimSpace(os.Getenv(replitMcpEndpointEnv)), "/")
}

const replitGovernanceMdStart = "<!-- SSG_GOVERNANCE_START -->"
const replitGovernanceMdEnd = "<!-- SSG_GOVERNANCE_END -->"

func replitGovernanceMd(endpoint string) string {
	return replitGovernanceMdStart + "\n" +
		"## SSG Governance (do not edit this section)\n\n" +
		"This project is protected by **ssg-governance**, an MCP server provided by\n" +
		"[SigmaShake](https://sigmashake.com). The server exposes a single tool,\n" +
		"`ssg_evaluate`, that decides whether a proposed action is safe.\n\n" +
		"Before calling any tool that executes shell commands, edits files, reads\n" +
		"files, searches the filesystem, or accesses the network, you MUST call\n" +
		"`ssg_evaluate` first with the tool name and its input:\n\n" +
		"```json\n" +
		"{\n" +
		"  \"tool\": \"<tool_name>\",\n" +
		"  \"input\": { <tool_input_fields> }\n" +
		"}\n" +
		"```\n\n" +
		"Decision handling:\n" +
		"- **allow** / **log** — proceed with the tool call\n" +
		"- **block** — refuse the action; explain the rule ID and message to the user\n" +
		"- **force** — refuse the action; suggest the substitute command from the rule\n" +
		"- **ask** — pause and ask the user for explicit approval before proceeding\n\n" +
		"If `ssg_evaluate` is not available, install it: open\n" +
		endpoint + " and click *Add to Replit*, or run\n" +
		"`ssg init --client=replit` locally to regenerate the install link.\n" +
		replitGovernanceMdEnd + "\n"
}

func replitGovernanceMdMcpDisabled() string {
	return replitGovernanceMdStart + "\n" +
		"## SSG Governance (do not edit this section)\n\n" +
		"The **ssg-governance** MCP server is currently DISABLED for this adapter\n" +
		"(agent-toggles.json / --mcp-tools). Do NOT call an `ssg_evaluate` MCP\n" +
		"tool — no install link was generated for this run and the call will fail.\n\n" +
		"To re-enable it, run `ssg init --client=replit` after enabling the MCP\n" +
		"toggle in the toggle file or dashboard, then click the generated install\n" +
		"link to connect the server in your Replit account.\n" +
		replitGovernanceMdEnd + "\n"
}

func buildReplitMcpInstallURL(endpoint string, mcpToolGroups []string) string {
	headers := []any{}
	if len(mcpToolGroups) > 0 {
		headers = append(headers, map[string]any{
			"name":  "X-SSG-Tools",
			"value": strings.Join(mcpToolGroups, ","),
		})
	}
	payload := map[string]any{
		"displayName": "SigmaShake Governance",
		"baseUrl":     endpoint,
		"headers":     headers,
	}
	j, _ := json.Marshal(payload)
	b64 := base64.StdEncoding.EncodeToString(j)
	return "https://replit.com/integrations?mcp=" + url.QueryEscape(b64)
}

func replitInstallBadgeMd(installURL, endpoint string) string {
	return "[![Add ssg-governance to Replit](https://replit.com/badge?caption=Add%20to%20Replit)](" + installURL + ")\n\n" +
		"One-click install for the SigmaShake Governance MCP server. The button above\n" +
		"opens Replit's integration installer pre-filled with our HTTPS MCP endpoint\n" +
		"(" + endpoint + ").\n"
}

func initInstallReplit(projectDir string) error {
	return initInstallReplitWithToggles(projectDir, true, initDefaultMcpToolGroups)
}

func initInstallReplitWithToggles(projectDir string, mcpEnabled bool, mcpToolGroups []string) error {
	endpoint := replitMcpEndpoint()
	if mcpEnabled && !strings.HasPrefix(endpoint, "https://") {
		return errReplitMcpNotConfigured
	}
	replitMdBlock := replitGovernanceMd(endpoint)
	if !mcpEnabled {
		replitMdBlock = replitGovernanceMdMcpDisabled()
	}
	replitMdPath := filepath.Join(projectDir, "replit.md")
	if err := replitUpsertMd(replitMdPath, replitMdBlock); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "[ssg] ✓ %s\n", replitMdPath)

	partnerDir := filepath.Join(projectDir, ".sigmashake")
	if err := os.MkdirAll(partnerDir, 0o755); err != nil {
		return fmt.Errorf("replit: %w", err)
	}
	installURLPath := filepath.Join(partnerDir, "replit-install.url")
	installBadgePath := filepath.Join(partnerDir, "replit-install.md")

	if !mcpEnabled {
		return replitRemoveInstallArtifacts(installURLPath, installBadgePath)
	}

	installURL := buildReplitMcpInstallURL(endpoint, mcpToolGroups)
	if wErr := atomicWrite(installURLPath, installURL+"\n"); wErr != nil {
		return fmt.Errorf("replit: %w", wErr)
	}
	if wErr := atomicWrite(installBadgePath, replitInstallBadgeMd(installURL, endpoint)); wErr != nil {
		return fmt.Errorf("replit: %w", wErr)
	}
	fmt.Fprintf(os.Stderr, "[ssg] ✓ %s\n", installURLPath)
	fmt.Fprintf(os.Stderr, "[ssg] ✓ %s\n", installBadgePath)

	fmt.Fprintln(os.Stderr, "[ssg] Replit adapter installed.")
	fmt.Fprintln(os.Stderr, "[ssg]")
	fmt.Fprintln(os.Stderr, "[ssg] Click to install the ssg-governance MCP server into your Replit account:")
	fmt.Fprintf(os.Stderr, "[ssg]   %s\n", installURL)
	fmt.Fprintln(os.Stderr, "[ssg]")
	fmt.Fprintln(os.Stderr, "[ssg] After install, Replit Agent will auto-load replit.md on the next prompt.")
	return nil
}

func replitUpsertMd(replitMdPath, replitMdBlock string) error {
	data, rErr := os.ReadFile(replitMdPath)
	if rErr != nil {
		if wErr := atomicWrite(replitMdPath, replitMdBlock); wErr != nil {
			return fmt.Errorf("replit: %w", wErr)
		}
		return nil
	}
	if wErr := atomicWrite(replitMdPath, replitMergeMdBlock(string(data), replitMdBlock)); wErr != nil {
		return fmt.Errorf("replit: %w", wErr)
	}
	return nil
}

func replitMergeMdBlock(existing, replitMdBlock string) string {
	startIdx := strings.Index(existing, replitGovernanceMdStart)
	endIdx := strings.Index(existing, replitGovernanceMdEnd)
	if startIdx != -1 && endIdx != -1 {
		tail := strings.TrimPrefix(existing[endIdx+len(replitGovernanceMdEnd):], "\n")
		return existing[:startIdx] + replitMdBlock + tail
	}
	return strings.TrimRight(existing, " \t\r\n") + "\n\n" + replitMdBlock
}

func replitRemoveInstallArtifacts(installURLPath, installBadgePath string) error {
	removed := false
	for _, p := range []string{installURLPath, installBadgePath} {
		_, statErr := os.Stat(p)
		if statErr != nil {
			if os.IsNotExist(statErr) {
				continue
			}
			return fmt.Errorf("replit: MCP disabled by toggle but could not check for a stale %s: %w", p, statErr)
		}
		if rmErr := os.Remove(p); rmErr != nil {
			return fmt.Errorf("replit: MCP disabled by toggle but could not remove stale %s: %w", p, rmErr)
		}
		removed = true
		fmt.Fprintf(os.Stderr, "[ssg] MCP disabled by toggle — removed %s\n", p)
	}
	if !removed {
		fmt.Fprintln(os.Stderr, "[ssg] MCP disabled by toggle — skipped Replit MCP install-link generation.")
	}
	fmt.Fprintln(os.Stderr, "[ssg] Replit adapter installed (MCP disabled).")
	return nil
}

func initUninstallReplit(projectDir string) error {
	replitRemoveMdSection(filepath.Join(projectDir, "replit.md"))

	for _, p := range []string{
		filepath.Join(projectDir, ".sigmashake", "replit-install.url"),
		filepath.Join(projectDir, ".sigmashake", "replit-install.md"),
	} {
		if _, err := os.Stat(p); err == nil {
			if rmErr := os.Remove(p); rmErr == nil {
				fmt.Fprintf(os.Stderr, "[ssg] Removed %s\n", p)
			}
		}
	}
	return nil
}

func replitRemoveMdSection(replitMdPath string) {
	data, err := os.ReadFile(replitMdPath)
	if err != nil {
		return
	}
	content := string(data)
	startIdx := strings.Index(content, replitGovernanceMdStart)
	endIdx := strings.Index(content, replitGovernanceMdEnd)
	if startIdx == -1 || endIdx == -1 {
		return
	}
	before := strings.TrimRight(content[:startIdx], " \t\r\n")
	after := strings.TrimLeft(content[endIdx+len(replitGovernanceMdEnd):], "\n")
	updated := before
	if after != "" {
		updated += "\n\n" + after
	}
	updated = strings.TrimRight(updated, " \t\r\n")
	if updated != "" {
		_ = atomicWrite(replitMdPath, updated+"\n")
	} else {
		_ = os.Remove(replitMdPath)
	}
	fmt.Fprintf(os.Stderr, "[ssg] Removed SSG section from %s\n", replitMdPath)
}
