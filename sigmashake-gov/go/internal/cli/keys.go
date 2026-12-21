package cli

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
	"github.com/spf13/cobra"
)

func keysKeysDir() string { return config.Path("keys") }

func keysPrivatePath() string { return filepath.Join(keysKeysDir(), "signing.key") }

func keysPublicPath() string { return filepath.Join(keysKeysDir(), "signing.pub") }

func keysHaveKeys() bool {
	if _, err := os.Stat(keysPrivatePath()); err != nil {
		return false
	}
	if _, err := os.Stat(keysPublicPath()); err != nil {
		return false
	}
	return true
}

func keysLoadPublicKeyHex() (string, error) {
	raw, err := os.ReadFile(keysPublicPath())
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("No public key found. Run: ssg keys generate")
		}
		return "", fmt.Errorf("Failed to load public key: %v", err)
	}
	pub, perr := x509.ParsePKIXPublicKey(raw)
	if perr != nil {
		return "", fmt.Errorf("Failed to load public key: %v", perr)
	}
	if _, ok := pub.(ed25519.PublicKey); !ok {
		return "", fmt.Errorf("Failed to load public key: not an Ed25519 key")
	}
	return hex.EncodeToString(raw), nil
}

func keysLoadPrivateKey() (ed25519.PrivateKey, error) {
	raw, err := os.ReadFile(keysPrivatePath())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("No signing key found. Run: ssg keys generate")
		}
		return nil, fmt.Errorf("Signing failed: %v", err)
	}
	key, perr := x509.ParsePKCS8PrivateKey(raw)
	if perr != nil {
		return nil, fmt.Errorf("Signing failed: %v", perr)
	}
	priv, ok := key.(ed25519.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("Signing failed: not an Ed25519 private key")
	}
	return priv, nil
}

func keysHardenWindowsACL(dir string) {
	if runtime.GOOS != "windows" {
		return
	}
	user := os.Getenv("USERNAME")
	if user == "" {
		user = os.Getenv("USER")
	}
	if user == "" {
		fmt.Fprintln(os.Stderr, "keys: could not determine current user for ACL hardening; skipping")
		return
	}
	cmd := exec.Command("icacls", dir, "/inheritance:r", "/grant:r", user+":(OI)(CI)F")
	winhide.Hide(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "keys: icacls hardening of %s failed (non-fatal): %v: %s\n", dir, err, strings.TrimSpace(string(out)))
	}
}

func newKeysCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "keys <subcommand>",
		Short: "Ed25519 signing-key management (generate/show/sign/verify/register)",
		Long: `ssg keys — Ed25519 signing key management

Subcommands:
  generate    Generate a new Ed25519 key pair
  show        Print the public key (hex)
  register    Upload public key to a hub server that you run (needs SSG_HUB_API_URL and auth)
  sign        Sign stdin content, print signature (hex)
  verify      Verify: stdin = content + signature + publickey (one per line)

Examples:
  ssg keys generate
  ssg keys register
  ssg keys show
  cat .sigmashake/rules/*.rules | ssg keys sign

See also:
  ssg hub audit <ruleset-id>  — Verify a ruleset's transparency log chain`,
		RunE: unknownSubcommandRunE,
	}
	cmd.AddCommand(
		newKeysGenerateCmd(),
		newKeysShowCmd(),
		newKeysSignCmd(),
		newKeysVerifyCmd(),
		newKeysRegisterCmd(),
	)
	return cmd
}

func newKeysGenerateCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "generate",
		Short: "Generate a new Ed25519 key pair (fails if keys already exist)",
		RunE: func(_ *cobra.Command, _ []string) error {
			return keysRunGenerate()
		},
	}
}

func newKeysShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show",
		Short: "Print the public key (hex)",
		RunE: func(_ *cobra.Command, _ []string) error {
			return keysRunShow()
		},
	}
}

func newKeysSignCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "sign",
		Short: "Read stdin, sign with the private key, print hex signature",
		RunE: func(_ *cobra.Command, _ []string) error {
			return keysRunSign()
		},
	}
}

func newKeysVerifyCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "verify",
		Short: "Verify stdin (content + signature + publickey, one per line)",
		RunE: func(_ *cobra.Command, _ []string) error {
			return keysRunVerify()
		},
	}
}

func newKeysRegisterCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "register",
		Short: keysRegisterShort,
		RunE: func(_ *cobra.Command, _ []string) error {
			return keysRunRegister()
		},
	}
}

const keysRegisterShort = "Upload the public key to a hub server that you run (needs SSG_HUB_API_URL and auth)"

const keysShareHint = "To enable verified rulesets on a hub server that you run, set SSG_HUB_API_URL and run: ssg keys register"

const keysAlreadyExistMsg = "Signing keys already exist. To regenerate, delete only ~/.sigmashake/keys/signing.key and ~/.sigmashake/keys/signing.pub; never delete the keys directory: it also holds the audit keyring."

func keysRunGenerate() error {
	if keysHaveKeys() {
		fmt.Fprintln(os.Stderr, keysAlreadyExistMsg)
		return errHubExit
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: Key generation failed: %v\n", err)
		return errHubExit
	}

	privDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: Key generation failed: %v\n", err)
		return errHubExit
	}
	pubDER, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: Key generation failed: %v\n", err)
		return errHubExit
	}

	if err := os.MkdirAll(keysKeysDir(), 0o700); err != nil {
		fmt.Fprintf(os.Stderr, "Error: Key generation failed: %v\n", err)
		return errHubExit
	}
	if err := atomicWriteMode(keysPrivatePath(), string(privDER), 0o600); err != nil {
		fmt.Fprintf(os.Stderr, "Error: Key generation failed: %v\n", err)
		return errHubExit
	}
	if err := os.WriteFile(keysPublicPath(), pubDER, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "Error: Key generation failed: %v\n", err)
		return errHubExit
	}

	keysHardenWindowsACL(keysKeysDir())

	pubHex := hex.EncodeToString(pubDER)
	fmt.Println("Ed25519 signing key pair generated.")
	fmt.Printf("Public key: %s...\n", keysHexPreview(pubHex))
	fmt.Println("Private key: ~/.sigmashake/keys/signing.key (mode 0600)")
	fmt.Println("Public key:  ~/.sigmashake/keys/signing.pub")
	fmt.Println("")
	fmt.Println(keysShareHint)
	return nil
}

func keysHexPreview(hexStr string) string {
	if len(hexStr) <= 32 {
		return hexStr
	}
	return hexStr[:32]
}

func keysRunShow() error {
	pubHex, err := keysLoadPublicKeyHex()
	if err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		return errHubExit
	}
	fmt.Println(pubHex)
	return nil
}

func keysRunSign() error {
	raw, err := io.ReadAll(os.Stdin)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: Signing failed: %v\n", err)
		return errHubExit
	}
	input := string(raw)
	if strings.TrimSpace(input) == "" {
		fmt.Fprintln(os.Stderr, "Usage: cat rules.rules | ssg keys sign")
		return errHubExit
	}

	priv, err := keysLoadPrivateKey()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return errHubExit
	}

	sig := ed25519.Sign(priv, []byte(input))
	fmt.Println(hex.EncodeToString(sig))
	return nil
}

func keysRunVerify() error {
	raw, err := io.ReadAll(os.Stdin)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: Verification failed: %v\n", err)
		return errHubExit
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) < 3 {
		fmt.Fprintln(os.Stderr, `Usage: echo "<content>\n<signature>\n<publickey>" | ssg keys verify`)
		return errHubExit
	}
	sigHex := lines[len(lines)-2]
	pubKeyHex := lines[len(lines)-1]
	content := strings.Join(lines[:len(lines)-2], "\n")

	valid, verr := keysVerifySignature(content, sigHex, pubKeyHex)
	if verr != nil {
		fmt.Fprintf(os.Stderr, "Error: Verification failed: %v\n", verr)
		return errHubExit
	}
	if valid {
		fmt.Println("VALID")
		return nil
	}
	fmt.Println("INVALID")
	return errHubExit
}

func keysVerifySignature(content, signatureHex, publicKeyHex string) (bool, error) {
	pubDER, err := hex.DecodeString(publicKeyHex)
	if err != nil {
		return false, fmt.Errorf("public key is not valid hex: %w", err)
	}
	parsed, perr := x509.ParsePKIXPublicKey(pubDER)
	if perr != nil {
		return false, fmt.Errorf("invalid SPKI public key: %w", perr)
	}
	pub, ok := parsed.(ed25519.PublicKey)
	if !ok {
		return false, fmt.Errorf("public key is not an Ed25519 key")
	}
	sig, err := hex.DecodeString(signatureHex)
	if err != nil {
		return false, fmt.Errorf("signature is not valid hex: %w", err)
	}
	if len(sig) != ed25519.SignatureSize {
		return false, fmt.Errorf("signature has unexpected length %d", len(sig))
	}
	return ed25519.Verify(pub, []byte(content), sig), nil
}

const keysRegisterNotConfigured = "No hub server is configured. Set SSG_HUB_API_URL to a hub server that you run."

func keysRunRegister() error {
	if !hubAPIConfigured() {
		fmt.Fprintln(os.Stderr, keysRegisterNotConfigured)
		return errHubExit
	}

	pubHex, err := keysLoadPublicKeyHex()
	if err != nil {
		fmt.Fprintln(os.Stderr, "No signing keys found. Run: ssg keys generate")
		return errHubExit
	}

	token := hubReadAuthToken()
	if token == "" {
		fmt.Fprintln(os.Stderr, "Not authenticated. Set SSG_API_KEY.")
		return errHubExit
	}

	fmt.Println("Registering public key with your hub server...")
	fmt.Printf("  Key: %s...\n", keysHexPreview(pubHex))

	resp, ok := keysPostRegisterRequest(pubHex, token)
	if !ok {
		return errHubExit
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		fmt.Fprintf(os.Stderr, "Failed to register key: %s\n", keysRegisterErrorMessage(resp))
		return errHubExit
	}

	var data struct {
		OK          bool   `json:"ok"`
		GithubLogin string `json:"github_login"`
	}
	respBody, _ := io.ReadAll(resp.Body)
	_ = json.Unmarshal(respBody, &data)
	login := data.GithubLogin
	if login == "" {
		login = "unknown"
	}
	fmt.Printf("Key registered for @%s.\n", login)
	fmt.Println("Your rulesets will now include Ed25519 signatures on publish.")
	return nil
}

func keysPostRegisterRequest(pubHex, token string) (resp *http.Response, ok bool) {
	if !hubAPIConfigured() {
		fmt.Fprintf(os.Stderr, "Registration failed: %v\n", errHubDiscontinued)
		return nil, false
	}
	body, err := json.Marshal(map[string]string{"public_key": pubHex})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Network error: %v\n", err)
		return nil, false
	}

	req, err := http.NewRequest(http.MethodPost, hubAPIBase()+"/keys", strings.NewReader(string(body)))
	if err != nil {
		fmt.Fprintf(os.Stderr, "Network error: %v\n", err)
		return nil, false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", "ssg-cli")

	resp, err = hubHTTPClient().Do(req)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Network error: %v\n", err)
		return nil, false
	}
	return resp, true
}

func keysRegisterErrorMessage(resp *http.Response) string {
	errMsg := fmt.Sprintf("HTTP %d", resp.StatusCode)
	if data, rerr := io.ReadAll(resp.Body); rerr == nil {
		var errJSON struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(data, &errJSON) == nil && errJSON.Error != "" {
			errMsg = errJSON.Error
		}
	}
	return errMsg
}
