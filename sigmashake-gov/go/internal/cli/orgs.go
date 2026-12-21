package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/spf13/cobra"
)

var orgsAPIBase = ""

func orgsBase() string {
	if orgsAPIBase != "" {
		return orgsAPIBase
	}
	return os.Getenv("SSG_HUB_API_URL")
}

const orgsHTTPTimeout = 5 * time.Second

func orgsConfiguredOrigin() string {
	u, err := url.Parse(orgsBase())
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func orgsStripCredentialsOnRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	if req == nil || req.URL == nil || req.URL.Scheme+"://"+req.URL.Host != orgsConfiguredOrigin() {
		if req != nil {
			req.Header.Del("Authorization")
		}
	}
	return nil
}

func orgsHTTPClient() *http.Client {
	return &http.Client{Timeout: orgsHTTPTimeout, CheckRedirect: orgsStripCredentialsOnRedirect}
}

var errOrgsExit = errors.New("orgs command failed (see message above)")

func orgsGetToken() (string, error) {
	tok := hubReadAuthToken()
	if tok == "" {
		fmt.Fprintln(os.Stderr, "Not authenticated. Set SSG_API_KEY.")
		return "", errOrgsExit
	}
	return tok, nil
}

func orgsRequest(method, path string, body any) (map[string]any, error) {
	if orgsBase() == "" {
		return nil, errHubDiscontinued
	}
	token, err := orgsGetToken()
	if err != nil {
		return nil, err
	}

	reqBody, err := orgsEncodeRequestBody(body)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequest(method, orgsBase()+path, reqBody)
	if err != nil {
		return nil, fmt.Errorf("orgs: building request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := orgsHTTPClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("network error: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("orgs: reading response: %w", err)
	}
	data := map[string]any{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &data)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, orgsStatusError(resp.StatusCode, data)
	}
	return data, nil
}

func orgsEncodeRequestBody(body any) (io.Reader, error) {
	if body == nil {
		return nil, nil
	}
	b, merr := json.Marshal(body)
	if merr != nil {
		return nil, fmt.Errorf("orgs: encoding request body: %w", merr)
	}
	return bytes.NewReader(b), nil
}

func orgsStatusError(status int, data map[string]any) error {
	msg := fmt.Sprintf("HTTP %d", status)
	if m, ok := data["message"]; ok && m != nil {
		msg = orgsSanitize(orgsStr(m))
	} else if e, ok := data["error"]; ok && e != nil {
		msg = orgsSanitize(orgsStr(e))
	}
	return errors.New(msg)
}

func orgsStr(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

func orgsSanitize(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			return ' '
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, s)
}

func orgsTruncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func orgsArray(data map[string]any, key string) []any {
	if arr, ok := data[key].([]any); ok {
		return arr
	}
	return nil
}

func orgsMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

func orgsRunCreate(args []string, name, domain string) error {
	if len(args) == 0 || args[0] == "" {
		fmt.Fprintln(os.Stderr, "Usage: ssg orgs create <slug> [--name=<display-name>] [--domain=<domain>]")
		return errOrgsExit
	}
	slug := args[0]

	nm := name
	if nm == "" {
		nm = slug
	}
	body := map[string]any{"name": nm, "slug": slug}
	if domain != "" {
		body["domain"] = domain
	}

	data, err := orgsRequest(http.MethodPost, "/orgs", body)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return errOrgsExit
	}
	org := orgsMap(data["org"])
	fmt.Println("✅ Organization created")
	fmt.Printf("   Slug:   %s\n", orgsSanitize(orgsStr(org["slug"])))
	fmt.Printf("   Name:   %s\n", orgsSanitize(orgsStr(org["name"])))
	fmt.Printf("   ID:     %s\n", orgsSanitize(orgsStr(org["id"])))
	fmt.Println()
	fmt.Println("Push your first private ruleset:")
	fmt.Printf("   ssg push --private --org %s --name my-policies\n", orgsSanitize(orgsStr(org["slug"])))
	return nil
}

func orgsRunList(jsonOut bool) error {
	data, err := orgsRequest(http.MethodGet, "/me/orgs", nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return errOrgsExit
	}
	orgs := orgsArray(data, "orgs")

	if jsonOut {
		b, _ := json.MarshalIndent(orgs, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	if len(orgs) == 0 {
		fmt.Println("No organizations found. Create one with: ssg orgs create <slug>")
		return nil
	}
	fmt.Printf("Organizations (%d):\n\n", len(orgs))
	for _, item := range orgs {
		o := orgsMap(item)
		fmt.Printf("  %s (%s)\n", orgsSanitize(orgsStr(o["name"])), orgsSanitize(orgsStr(o["slug"])))
		fmt.Printf("    Role: %s\n", orgsSanitize(orgsStr(o["role"])))
		if hu := o["hub_url"]; hu != nil && orgsStr(hu) != "" {
			fmt.Printf("    URL:  %s\n", orgsSanitize(orgsStr(hu)))
		}
		fmt.Printf("    API:  ssg orgs rulesets %s\n", orgsSanitize(orgsStr(o["slug"])))
		fmt.Println()
	}
	return nil
}

func orgsRunMembers(args []string, jsonOut bool) error {
	if len(args) == 0 || args[0] == "" {
		fmt.Fprintln(os.Stderr, "Usage: ssg orgs members <slug>")
		return errOrgsExit
	}
	slug := args[0]

	data, err := orgsRequest(http.MethodGet, "/orgs/"+url.PathEscape(slug)+"/members", nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return errOrgsExit
	}
	members := orgsArray(data, "members")

	if jsonOut {
		b, _ := json.MarshalIndent(members, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	if len(members) == 0 {
		fmt.Printf("No members found in org '%s'.\n", slug)
		return nil
	}
	fmt.Printf("Members of org '%s':\n", slug)
	for _, item := range members {
		m := orgsMap(item)
		fmt.Printf("  %-32s  %s\n", orgsSanitize(orgsStr(m["user_id"])), orgsSanitize(orgsStr(m["role"])))
	}
	return nil
}

func orgsRunInvite(args []string, role string) error {
	if len(args) < 2 || args[0] == "" || args[1] == "" {
		fmt.Fprintln(os.Stderr, "Usage: ssg orgs invite <slug> <user-id> [--role=admin|member|viewer]")
		return errOrgsExit
	}
	slug, userID := args[0], args[1]
	if role == "" {
		role = "member"
	}

	_, err := orgsRequest(http.MethodPost, "/orgs/"+url.PathEscape(slug)+"/members", map[string]any{
		"user_id": userID,
		"role":    role,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return errOrgsExit
	}
	fmt.Printf("✅ %s invited to '%s' as %s\n", userID, slug, role)
	return nil
}

func orgsRunRemove(args []string) error {
	if len(args) < 2 || args[0] == "" || args[1] == "" {
		fmt.Fprintln(os.Stderr, "Usage: ssg orgs remove <slug> <user-id>")
		return errOrgsExit
	}
	slug, userID := args[0], args[1]

	_, err := orgsRequest(http.MethodDelete, "/orgs/"+url.PathEscape(slug)+"/members/"+url.PathEscape(userID), nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return errOrgsExit
	}
	fmt.Printf("✅ %s removed from '%s'\n", userID, slug)
	return nil
}

func orgsRunRulesets(args []string, jsonOut bool) error {
	if len(args) == 0 || args[0] == "" {
		fmt.Fprintln(os.Stderr, "Usage: ssg orgs rulesets <slug>")
		return errOrgsExit
	}
	slug := args[0]

	data, err := orgsRequest(http.MethodGet, "/orgs/"+url.PathEscape(slug)+"/rulesets", nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return errOrgsExit
	}
	rulesets := orgsArray(data, "rulesets")

	if jsonOut {
		b, _ := json.MarshalIndent(rulesets, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	if len(rulesets) == 0 {
		fmt.Printf("No rulesets found in org '%s'.\n", slug)
		fmt.Println()
		fmt.Printf("Publish one: ssg push --private --org %s --name my-policies\n", slug)
		return nil
	}
	fmt.Printf("Rulesets in org '%s':\n", slug)
	for _, item := range rulesets {
		r := orgsMap(item)
		vis := "🌐 public "
		if orgsStr(r["visibility"]) == "org" {
			vis = "🔒 private"
		}
		version := "1"
		if v, ok := r["version"]; ok && v != nil {
			version = orgsSanitize(orgsStr(v))
		}
		fmt.Printf("  %s  %-40s  %s  (v%s, %s rules)\n",
			vis, orgsSanitize(orgsStr(r["title"])), orgsSanitize(orgsStr(r["id"])), version, orgsSanitize(orgsStr(r["rule_count"])))
	}
	return nil
}

func orgsRunAudit(args []string, limit int, jsonOut bool) error {
	if len(args) == 0 || args[0] == "" {
		fmt.Fprintln(os.Stderr, "Usage: ssg orgs audit <slug>")
		return errOrgsExit
	}
	slug := args[0]
	if limit <= 0 {
		limit = 50
	}

	data, err := orgsRequest(http.MethodGet, fmt.Sprintf("/orgs/%s/audit?limit=%d", url.PathEscape(slug), limit), nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return errOrgsExit
	}
	entries := orgsArray(data, "entries")

	if jsonOut {
		b, _ := json.MarshalIndent(entries, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	if len(entries) == 0 {
		fmt.Printf("No audit events found for org '%s'.\n", slug)
		return nil
	}
	fmt.Printf("Audit log for org '%s' (last %d events):\n", slug, len(entries))
	for _, item := range entries {
		e := orgsMap(item)
		ts := orgsTruncate(orgsSanitize(orgsStr(e["timestamp"])), 19)
		summary := orgsTruncate(orgsSanitize(orgsStr(e["summary"])), 60)
		fmt.Printf("  %s  %-24s  %-20s  %s\n", ts, orgsSanitize(orgsStr(e["actor"])), orgsSanitize(orgsStr(e["action"])), summary)
	}
	return nil
}

func orgsRunExport(args []string) error {
	return orgsRunExportOut(args, "")
}

const orgsDownloadTimeout = 5 * time.Minute

func orgsDownloadClient() *http.Client {
	return &http.Client{Timeout: orgsDownloadTimeout, CheckRedirect: orgsStripCredentialsOnRedirect}
}

func orgsDownloadExport(rawURL, outPath, token string) error {
	target, err := orgsResolveDownloadURL(rawURL)
	if err != nil {
		return err
	}

	req, err := http.NewRequest(http.MethodGet, target.String(), nil)
	if err != nil {
		return fmt.Errorf("orgs: building download request: %w", err)
	}
	if target.Scheme+"://"+target.Host == orgsConfiguredOrigin() {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := orgsDownloadClient().Do(req)
	if err != nil {
		return fmt.Errorf("download failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("download failed: HTTP %d", resp.StatusCode)
	}

	return orgsWriteExportFile(outPath, resp.Body)
}

func orgsResolveDownloadURL(rawURL string) (*url.URL, error) {
	base, err := url.Parse(orgsBase())
	if err != nil {
		return nil, fmt.Errorf("orgs: bad Hub API base: %w", err)
	}
	target, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || strings.TrimSpace(rawURL) == "" {
		return nil, errors.New("the Hub returned no usable download URL")
	}
	target = base.ResolveReference(target)
	if target.Scheme != "https" && target.Scheme != "http" {
		return nil, fmt.Errorf("the download URL has an unsupported scheme %q", orgsSanitize(target.Scheme))
	}
	return target, nil
}

func orgsWriteExportFile(outPath string, body io.Reader) error {
	tmp, err := os.CreateTemp(filepath.Dir(outPath), ".ssg-orgs-export-*")
	if err != nil {
		return fmt.Errorf("cannot write %s: %w", outPath, err)
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("cannot set the mode of %s: %w", outPath, err)
	}
	if _, err := io.Copy(tmp, body); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("download failed: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fmt.Errorf("cannot write %s: %w", outPath, err)
	}
	if err := os.Rename(tmpName, outPath); err != nil {
		cleanup()
		return fmt.Errorf("cannot write %s: %w", outPath, err)
	}
	return nil
}

func orgsRunExportOut(args []string, outPath string) error {
	if len(args) == 0 || args[0] == "" {
		fmt.Fprintln(os.Stderr, "Usage: ssg orgs export <slug> [--out <file>]")
		return errOrgsExit
	}
	slug := args[0]

	fmt.Printf("Requesting export for org '%s'...\n", slug)
	data, err := orgsRequest(http.MethodPost, "/orgs/"+url.PathEscape(slug)+"/export", nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return errOrgsExit
	}
	fmt.Println("✅ Export prepared.")
	fmt.Printf("   Download URL: %s\n", orgsSanitize(orgsStr(data["download_url"])))
	fmt.Printf("   Expires in:   %s days\n", orgsSanitize(orgsStr(data["expires_in_days"])))

	if outPath != "" {
		token, terr := orgsGetToken()
		if terr != nil {
			return terr
		}
		if derr := orgsDownloadExport(orgsStr(data["download_url"]), outPath, token); derr != nil {
			fmt.Fprintln(os.Stderr, orgsSanitize(derr.Error()))
			return errOrgsExit
		}
		fmt.Printf("✅ Saved export to %s (mode 0600).\n", orgsSanitize(outPath))
		return nil
	}

	fmt.Println()
	fmt.Println("To save the export, run: ssg orgs export <slug> --out <file>")
	fmt.Println("To check the token first, run: ssg auth status")
	return nil
}

func newOrgsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "orgs <subcommand>",
		Short: "Organization management: create, members, invite, remove, rulesets, audit, export",
		Long: `Organization management: create, members, invite, remove, rulesets, audit, export

Subcommands:
  ssg orgs create <slug> [--name=<display>] [--domain=<domain>]
                          Create an organization
  ssg orgs list           Show your organizations
  ssg orgs members <slug> List members of an org [--json]
  ssg orgs invite <slug> <user-id> [--role=admin|member|viewer]
                          Add a user to an org
  ssg orgs remove <slug> <user-id> Remove a user from an org
  ssg orgs rulesets <slug> List org rulesets (private + public) [--json]
  ssg orgs audit <slug>   View org audit log [--limit=N] [--json]
  ssg orgs export <slug> [--out <file>]
                          Request a data export (30-day download link);
                          --out downloads it to a file (mode 0600)`,
	}
	cmd.AddCommand(
		newOrgsCreateCmd(),
		newOrgsListCmd(),
		newOrgsMembersCmd(),
		newOrgsInviteCmd(),
		newOrgsRemoveCmd(),
		newOrgsRulesetsCmd(),
		newOrgsAuditCmd(),
		newOrgsExportCmd(),
	)
	return cmd
}

func newOrgsCreateCmd() *cobra.Command {
	var name, domain string
	cmd := &cobra.Command{
		Use:   "create <slug>",
		Short: "Create an organization",
		RunE: func(_ *cobra.Command, args []string) error {
			return orgsRunCreate(args, name, domain)
		},
	}
	f := cmd.Flags()
	f.StringVar(&name, "name", "", "display name (defaults to the slug)")
	f.StringVar(&domain, "domain", "", "org email domain")
	return cmd
}

func newOrgsListCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "Show your organizations",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return orgsRunList(jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func newOrgsMembersCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "members <slug>",
		Short: "List members of an org",
		RunE: func(_ *cobra.Command, args []string) error {
			return orgsRunMembers(args, jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func newOrgsInviteCmd() *cobra.Command {
	var role string
	cmd := &cobra.Command{
		Use:   "invite <slug> <user-id>",
		Short: "Add a user to an org",
		RunE: func(_ *cobra.Command, args []string) error {
			return orgsRunInvite(args, role)
		},
	}
	cmd.Flags().StringVar(&role, "role", "member", "role to grant: admin|member|viewer")
	return cmd
}

func newOrgsRemoveCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "remove <slug> <user-id>",
		Short: "Remove a user from an org",
		RunE: func(_ *cobra.Command, args []string) error {
			return orgsRunRemove(args)
		},
	}
	return cmd
}

func newOrgsRulesetsCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "rulesets <slug>",
		Short: "List org rulesets (private + public)",
		RunE: func(_ *cobra.Command, args []string) error {
			return orgsRunRulesets(args, jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func newOrgsAuditCmd() *cobra.Command {
	var (
		jsonOut bool
		limit   int
	)
	cmd := &cobra.Command{
		Use:   "audit <slug>",
		Short: "View org audit log",
		RunE: func(_ *cobra.Command, args []string) error {
			return orgsRunAudit(args, limit, jsonOut)
		},
	}
	f := cmd.Flags()
	f.IntVar(&limit, "limit", 50, "maximum number of audit entries to fetch")
	f.BoolVar(&jsonOut, "json", false, "machine-readable JSON output")
	return cmd
}

func newOrgsExportCmd() *cobra.Command {
	var out string
	cmd := &cobra.Command{
		Use:   "export <slug>",
		Short: "Request a data export (30-day download link)",
		RunE: func(_ *cobra.Command, args []string) error {
			return orgsRunExportOut(args, out)
		},
	}
	cmd.Flags().StringVar(&out, "out", "", "download the export to this file (mode 0600); the token goes only to the API origin")
	return cmd
}
