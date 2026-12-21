package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"

	"github.com/spf13/cobra"
)

const hubUnpublishConfirm = "unpublish"

func newHubUnpublishCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "unpublish <ruleset-id>",
		Short: "Remove a ruleset you pushed from the hub (author or org admin)",
		Long: `Remove a ruleset that 'ssg push' published, from the hub.

Only the author, or an owner or admin of the ruleset's org, can do this. The
Hub records the removal in the transparency log. Rulesets from the signed
monorepo cannot be removed with this command. Installed copies on other
machines are not touched.

Pass --yes to confirm. Without it, nothing is sent.`,
		RunE: func(_ *cobra.Command, args []string) error {
			id := ""
			if len(args) > 0 {
				id = args[0]
			}
			return hubRunUnpublish(id, yes)
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "confirm the removal (required)")
	return cmd
}

func hubUnpublishFailure(status int, body []byte) string {
	var parsed struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &parsed) == nil && parsed.Error != "" {
		return parsed.Error
	}
	return fmt.Sprintf("hub returned HTTP %d", status)
}

func hubRunUnpublish(id string, yes bool) error {
	if id == "" {
		fmt.Fprintln(os.Stderr, "Usage: ssg hub unpublish <ruleset-id> --yes")
		return errHubExit
	}
	if !hubRulesetIDRe().MatchString(id) {
		fmt.Fprintf(os.Stderr, "ssg hub unpublish: invalid ruleset id: %s\n", id)
		return errHubExit
	}
	if !yes {
		fmt.Fprintf(os.Stderr, "ssg hub unpublish: this removes %s from the Hub. Nothing was sent.\n", id)
		fmt.Fprintf(os.Stderr, "Run again with --yes to confirm: ssg hub unpublish %s --yes\n", id)
		return errHubExit
	}

	token := hubReadAuthToken()
	if token == "" {
		fmt.Fprintln(os.Stderr, "Not authenticated. Set SSG_API_KEY.")
		return errHubExit
	}

	resp, err := hubUnpublishSend(id, token)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	return hubUnpublishReply(id, resp.StatusCode, body)
}

func hubUnpublishSend(id, token string) (*http.Response, error) {
	if !hubAPIConfigured() {
		fmt.Fprintf(os.Stderr, "ssg hub unpublish: %s\n", errHubDiscontinued)
		return nil, errHubExit
	}
	payload, err := json.Marshal(map[string]string{"confirm": hubUnpublishConfirm})
	if err != nil {
		fmt.Fprintf(os.Stderr, "ssg hub unpublish: %s\n", err)
		return nil, errHubExit
	}
	req, err := http.NewRequest(http.MethodDelete, hubAPIBase()+"/rulesets/"+url.PathEscape(id), bytes.NewReader(payload))
	if err != nil {
		fmt.Fprintf(os.Stderr, "ssg hub unpublish: %s\n", err)
		return nil, errHubExit
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", hubUserAgent)
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := hubHTTPClient().Do(req)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ssg hub unpublish: network error: %s\n", err)
		return nil, errHubExit
	}
	return resp, nil
}

func hubUnpublishReply(id string, status int, body []byte) error {
	switch {
	case status == http.StatusOK:
		fmt.Printf("Unpublished %s from the Hub.\n", id)
		return nil
	case status == http.StatusNotFound:
		fmt.Fprintf(os.Stderr, "ssg hub unpublish: ruleset not found: %s\n", id)
	case status == http.StatusUnauthorized:
		fmt.Fprintln(os.Stderr, "ssg hub unpublish: not authenticated. Set SSG_API_KEY.")
	default:
		fmt.Fprintf(os.Stderr, "ssg hub unpublish: %s\n", hubUnpublishFailure(status, body))
	}
	return errHubExit
}
