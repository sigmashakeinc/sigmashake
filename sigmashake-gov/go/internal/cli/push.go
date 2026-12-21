package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/visibility"
	"github.com/spf13/cobra"
)

func pushHubAPIBase() string {
	return os.Getenv("SSG_HUB_API_URL")
}

const pushChunkSize = 10

var errPushExit = errors.New("push command failed (see message above)")

func newPushCmd() *cobra.Command {
	var (
		path       string
		desc       string
		orgSlug    string
		rulesetNm  string
		packKind   string
		wantPublic bool
		wantPriv   bool
		assumeYes  bool
	)
	cmd := &cobra.Command{
		Use:   "push",
		Short: "Push local .rules files to SigmaShake Hub",
		Long: `Native ruleset push to SigmaShake Hub — bypasses 'gh' CLI and Git,
pushing directly to the Hub API with chunking.

Rulesets default to PUBLIC, which seeds the open ecosystem. A private push
requires --org <slug> and --name <ruleset-name>.`,
		Example: `  ssg push
  ssg push --path ./my-rules --desc "Team governance rules"
  ssg push --private --org acme --name team-policies
  ssg push --public --yes`,
		RunE: func(_ *cobra.Command, _ []string) error {
			return pushRun(pushOpts{
				path:       path,
				desc:       desc,
				orgSlug:    strings.TrimSpace(orgSlug),
				rulesetNm:  strings.TrimSpace(rulesetNm),
				packKind:   strings.TrimSpace(packKind),
				wantPublic: wantPublic,
				wantPriv:   wantPriv,
				assumeYes:  assumeYes,
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&path, "path", "", "rules directory to push (default: .sigmashake/rules)")
	f.StringVar(&desc, "desc", "My Governance Rules", "ruleset title")
	f.StringVar(&orgSlug, "org", "", "org slug (required with --private)")
	f.StringVar(&rulesetNm, "name", "", "stable ruleset name within the org (required with --private)")
	f.StringVar(&packKind, "kind", "", "Hub v2 pack kind (server-validated; default 'rules' when omitted)")
	f.BoolVar(&wantPublic, "public", false, "publish publicly to the community hub")
	f.BoolVar(&wantPriv, "private", false, "publish privately, org-scoped (requires --org and --name)")
	f.BoolVar(&assumeYes, "yes", false, "accepted for compatibility; no confirmation is asked")
	return cmd
}

type pushOpts struct {
	path       string
	desc       string
	orgSlug    string
	rulesetNm  string
	packKind   string
	wantPublic bool
	wantPriv   bool
	assumeYes  bool
}

type pushRuleFile struct {
	Filename string `json:"filename"`
	Content  string `json:"content"`
}

func pushRun(o pushOpts) error {
	rulesPath := pushRulesPathOrDefault(o.path)
	title := pushTitleOrDefault(o.desc)

	vis := visibility.ResolveShareVisibility(o.wantPublic, o.wantPriv)
	isPrivate := vis.Visibility == visibility.Private

	if isPrivate && (o.orgSlug == "" || o.rulesetNm == "") {
		pushExplainPrivateArgs(o)
		return errPushExit
	}

	token := hubReadAuthToken()
	if token == "" {
		fmt.Fprintln(os.Stderr, "Not authenticated. Set SSG_API_KEY.")
		return errPushExit
	}

	allRules, err := pushCollectRules(rulesPath)
	if err != nil {
		return err
	}

	if !pushConfirmVisibility(vis) {
		fmt.Println("Aborted — nothing was published.")
		return errPushExit
	}

	totalChunks := (len(allRules) + pushChunkSize - 1) / pushChunkSize
	fmt.Printf("\U0001f680 Pushing %d rules in %d chunk(s) to SigmaShake Hub [%s]...\n", len(allRules), totalChunks, pushModeLabel(isPrivate, o.orgSlug))

	sessionID, err := pushInitSession(o, title, totalChunks, isPrivate, token)
	if err != nil {
		return err
	}

	if err := pushSendChunks(allRules, totalChunks, sessionID, token); err != nil {
		return err
	}

	fmt.Println("\U0001f3c1 Finalizing ruleset...")
	result, err := pushAPIRequest("/push/finalize", map[string]any{"session_id": sessionID}, token)
	if err != nil {
		fmt.Fprintf(os.Stderr, "\n❌ Push failed: %s\n", err.Error())
		return errPushExit
	}

	pushPrintSuccess(result)
	return nil
}

func pushRulesPathOrDefault(path string) string {
	if path == "" {
		return hubDefaultRulesDir()
	}
	return path
}

func pushModeLabel(isPrivate bool, orgSlug string) string {
	if isPrivate {
		return fmt.Sprintf("private (org: %s)", orgSlug)
	}
	return "public"
}

func pushTitleOrDefault(desc string) string {
	if desc == "" {
		return "My Governance Rules"
	}
	return desc
}

func pushConfirmVisibility(vis visibility.Resolution) bool {
	fmt.Fprintln(os.Stdout, visibility.FormatVisibilityNotice(vis, visibility.ArtifactRuleset))
	return true
}

func pushExplainPrivateArgs(o pushOpts) {
	if o.orgSlug == "" {
		fmt.Fprintln(os.Stderr, "Error: --private requires --org <slug>. Create one first: ssg orgs create <slug>")
		return
	}
	fmt.Fprintln(os.Stderr, "Error: --private requires --name <ruleset-name> (used as stable identifier within the org).")
}

func pushCollectRules(rulesPath string) ([]pushRuleFile, error) {
	if _, err := os.Stat(rulesPath); err != nil {
		fmt.Fprintf(os.Stderr, "Rules directory not found: %s\n", rulesPath)
		return nil, errPushExit
	}
	entries, err := os.ReadDir(rulesPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Rules directory not found: %s\n", rulesPath)
		return nil, errPushExit
	}
	var allRules []pushRuleFile
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".rules") {
			continue
		}
		content, err := os.ReadFile(filepath.Join(rulesPath, e.Name()))
		if err != nil {
			fmt.Fprintf(os.Stderr, "Rules directory not found: %s\n", rulesPath)
			return nil, errPushExit
		}
		allRules = append(allRules, pushRuleFile{Filename: e.Name(), Content: string(content)})
	}
	if len(allRules) == 0 {
		fmt.Fprintf(os.Stderr, "No .rules files found in %s\n", rulesPath)
		return nil, errPushExit
	}
	return allRules, nil
}

func pushInitSession(o pushOpts, title string, totalChunks int, isPrivate bool, token string) (string, error) {
	initBody := map[string]any{
		"title":        title,
		"total_chunks": totalChunks,
	}
	if isPrivate {
		initBody["visibility"] = "org"
		initBody["org"] = o.orgSlug
		initBody["name"] = o.rulesetNm
	}
	if o.packKind != "" {
		initBody["kind"] = o.packKind
	}
	initResult, err := pushAPIRequest("/push/init", initBody, token)
	if err != nil {
		fmt.Fprintf(os.Stderr, "\n❌ Push failed: %s\n", err.Error())
		return "", errPushExit
	}
	sessionID, _ := initResult["session_id"].(string)
	if sessionID == "" {
		fmt.Fprintln(os.Stderr, "\n❌ Push failed: Hub push init returned an invalid session_id")
		return "", errPushExit
	}
	return sessionID, nil
}

func pushSendChunks(allRules []pushRuleFile, totalChunks int, sessionID, token string) error {
	for i := 0; i < totalChunks; i++ {
		start := i * pushChunkSize
		end := start + pushChunkSize
		if end > len(allRules) {
			end = len(allRules)
		}
		chunk := allRules[start:end]
		fmt.Printf("  Uploading chunk %d/%d... ", i+1, totalChunks)

		if chunkErr := pushSendChunkWithRetry(sessionID, i, chunk, token); chunkErr != nil {
			fmt.Fprintf(os.Stderr, "\n❌ Push failed: %s\n", chunkErr.Error())
			return errPushExit
		}
	}
	return nil
}

func pushSendChunkWithRetry(sessionID string, index int, chunk []pushRuleFile, token string) error {
	var chunkErr error
	retries := 3
	for retries > 0 {
		_, chunkErr = pushAPIRequest("/push/chunk", map[string]any{
			"session_id":  sessionID,
			"chunk_index": index,
			"rules":       chunk,
		}, token)
		if chunkErr == nil {
			fmt.Println("✓")
			break
		}
		retries--
		if retries == 0 {
			break
		}
		fmt.Printf("(retry %d)... ", 3-retries)
		pushRetrySleep(time.Duration(1000*(3-retries)) * time.Millisecond)
	}
	return chunkErr
}

var pushRetrySleep = time.Sleep

func pushPrintSuccess(result map[string]any) {
	fmt.Printf("\n%s\n", strings.Repeat("─", 60))
	fmt.Println("✅ Successfully published to SigmaShake Hub!")
	fmt.Printf("   ID:      %s\n", pushResultString(result["ruleset_id"]))
	fmt.Printf("   Rules:   %s\n", pushResultString(result["rule_count"]))
	fmt.Printf("   URL:     %s\n", pushResultString(result["hub_url"]))
	if result["visibility"] == "org" {
		fmt.Println("   Access:  \U0001f512 Private (org members only)")
		fmt.Println("\nInstall on another machine:")
		fmt.Printf("   ssg hub pull %s\n", pushResultString(result["ruleset_id"]))
	}
	fmt.Println(strings.Repeat("─", 60))
}

func pushResultString(v any) string {
	if v == nil {
		return "undefined"
	}
	switch t := v.(type) {
	case string:
		return t
	case float64:
		if t == float64(int64(t)) {
			return fmt.Sprintf("%d", int64(t))
		}
		return fmt.Sprintf("%v", t)
	default:
		return fmt.Sprintf("%v", t)
	}
}

func pushAPIRequest(path string, body map[string]any, token string) (map[string]any, error) {
	if pushHubAPIBase() == "" {
		return nil, errHubDiscontinued
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPost, pushHubAPIBase()+path, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := hubHTTPClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	rawBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	var data map[string]any
	if len(rawBody) > 0 {
		if jerr := json.Unmarshal(rawBody, &data); jerr != nil {
			data = nil
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, pushAPIStatusError(data, resp.StatusCode)
	}
	if data == nil {
		data = map[string]any{}
	}
	return data, nil
}

func pushAPIStatusError(data map[string]any, status int) error {
	if data != nil {
		if msg, ok := data["error"].(string); ok && msg != "" {
			return errors.New(msg)
		}
	}
	return fmt.Errorf("API Error: %d", status)
}
