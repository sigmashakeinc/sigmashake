package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

type termVertexUsage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

type termVertexResult struct {
	OK        bool             `json:"ok"`
	Status    int              `json:"status"`
	Model     string           `json:"model"`
	Region    string           `json:"region"`
	Auth      string           `json:"auth"`
	ErrorCode string           `json:"error_code"`
	Message   string           `json:"message"`
	Usage     *termVertexUsage `json:"usage"`
}

func termVertexTest() ([]byte, termVertexResult, error) {
	raw, err := termCall("POST", "/api/terminal/inference/vertex-test", map[string]any{})
	if err != nil {
		return nil, termVertexResult{}, err
	}
	var res termVertexResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, termVertexResult{}, errors.New("the vertex test answered with a bad body")
	}
	return raw, res, nil
}

func termVertexSummary(res termVertexResult) string {
	var b strings.Builder
	state := "FAILED"
	if res.OK {
		state = "OK"
	}
	fmt.Fprintf(&b, "vertex connection test: %s\n", state)
	fmt.Fprintf(&b, "  auth:   %s\n  region: %s\n  model:  %s\n", res.Auth, res.Region, res.Model)
	if res.Status != 0 {
		fmt.Fprintf(&b, "  status: %d\n", res.Status)
	}
	if res.Usage != nil {
		fmt.Fprintf(&b, "  usage:  %d input tokens, %d output tokens\n", res.Usage.InputTokens, res.Usage.OutputTokens)
	}
	if res.ErrorCode != "" {
		fmt.Fprintf(&b, "  code:   %s\n", res.ErrorCode)
	}
	if res.Message != "" {
		fmt.Fprintf(&b, "  %s\n", res.Message)
	}
	return b.String()
}

func newTerminalVertexCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "vertex",
		Short: "Check the Vertex AI (Google Cloud) backend for Gemini",
	}
	cmd.AddCommand(newTerminalVertexTestCmd())
	return cmd
}

func newTerminalVertexTestCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "test [--json]",
		Short: "Send one small Gemini request through the credential a Gemini pane would use",
		Long: "Call generateContent (8 output tokens, the message \"ok\") on the Gemini model of the\n" +
			"first enabled Vertex AI credential in the running `ssg serve`, on the credential's\n" +
			"location (global by default). The command prints the model that answered and the\n" +
			"result, and exits non-zero when the request fails. The output holds no secret.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			raw, res, err := termVertexTest()
			if err != nil {
				return err
			}
			if jsonOut {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), strings.TrimSpace(string(raw)))
			} else {
				_, _ = fmt.Fprint(cmd.OutOrStdout(), termVertexSummary(res))
			}
			if !res.OK {
				cmd.SilenceUsage = true
				return errors.New("the vertex connection test failed")
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "print the full response as JSON")
	return cmd
}
