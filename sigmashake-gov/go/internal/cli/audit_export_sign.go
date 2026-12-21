package cli

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

const (
	auditSigSchemaVersion = 1
	auditSigDomain        = "ssg-audit-export-v1"
	auditSigSuffix        = ".sig.json"
)

type auditSigFile struct {
	SchemaVersion        int    `json:"schema_version"`
	SHA256               string `json:"sha256"`
	Signature            string `json:"signature"`
	PublicKeyFingerprint string `json:"public_key_fingerprint"`
	Created              string `json:"created"`
}

func auditSigPath(outPath string) string { return outPath + auditSigSuffix }

func auditSigMessage(sha256Hex string) []byte {
	return []byte(auditSigDomain + "\n" + sha256Hex)
}

func auditKeyFingerprint(spkiDER []byte) string {
	sum := sha256.Sum256(spkiDER)
	return hex.EncodeToString(sum[:])
}

func auditExportSignPrepare(outPath string) (ed25519.PrivateKey, error) {
	if outPath == "" || outPath == "-" {
		return nil, errors.New("--sign needs --out <file>: a signature never covers stdout")
	}
	priv, err := keysLoadPrivateKey()
	if err != nil {
		return nil, fmt.Errorf("cannot sign: %w", err)
	}
	return priv, nil
}

func auditExportSignedToFile(path string, priv ed25519.PrivateKey, write func(io.Writer) (int64, error)) (int64, error) {
	pubDER, err := x509.MarshalPKIXPublicKey(priv.Public())
	if err != nil {
		return 0, fmt.Errorf("encode public key: %w", err)
	}

	h := sha256.New()
	dataTmp, n, err := auditExportWriteTemp(path, func(w io.Writer) (int64, error) {
		return write(io.MultiWriter(w, h))
	})
	if err != nil {
		return n, err
	}

	shaHex := hex.EncodeToString(h.Sum(nil))
	sigJSON, err := json.MarshalIndent(auditSigFile{
		SchemaVersion:        auditSigSchemaVersion,
		SHA256:               shaHex,
		Signature:            hex.EncodeToString(ed25519.Sign(priv, auditSigMessage(shaHex))),
		PublicKeyFingerprint: auditKeyFingerprint(pubDER),
		Created:              time.Now().UTC().Format(time.RFC3339),
	}, "", "  ")
	if err != nil {
		_ = os.Remove(dataTmp)
		return n, fmt.Errorf("encode signature file: %w", err)
	}
	sigJSON = append(sigJSON, '\n')

	sigPath := auditSigPath(path)
	sigTmp, _, err := auditExportWriteTemp(sigPath, func(w io.Writer) (int64, error) {
		m, werr := w.Write(sigJSON)
		return int64(m), werr
	})
	if err != nil {
		_ = os.Remove(dataTmp)
		return n, fmt.Errorf("write signature file: %w", err)
	}

	if err := os.Rename(dataTmp, path); err != nil {
		_ = os.Remove(dataTmp)
		_ = os.Remove(sigTmp)
		return n, fmt.Errorf("rename: %w", err)
	}
	if err := os.Rename(sigTmp, sigPath); err != nil {
		_ = os.Remove(sigTmp)
		_ = os.Remove(path)
		return n, fmt.Errorf("rename signature file: %w", err)
	}
	return n, nil
}

func newAuditVerifyBundleCmd() *cobra.Command {
	var pubKey string
	cmd := &cobra.Command{
		Use:   "verify-bundle <export-file>",
		Short: "Verify a signed audit export (offline)",
		Long: "Verify an export that `ssg audit export --sign` wrote. The command reads <export-file>\n" +
			"and <export-file>.sig.json. It checks the sha256 of the file and the Ed25519 signature.\n" +
			"It needs no network and no license.\n\n" +
			"--public-key takes the public key as hex (SPKI DER) or the path of a signing.pub file.\n" +
			"Without it, the command uses the local public key (~/.sigmashake/keys/signing.pub).\n\n" +
			"Exit code 0: the export is valid. Any other exit code: the export is not valid. The\n" +
			"error text gives the reason (changed file, missing signature file, wrong key).",
		Example: "  ssg audit verify-bundle audit-week.jsonl\n" +
			"  ssg audit verify-bundle audit-week.jsonl --public-key ./auditor.pub",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(c *cobra.Command, args []string) error {
			if err := auditVerifyBundle(args[0], pubKey); err != nil {
				return fmt.Errorf("ssg audit verify-bundle: %w", err)
			}
			fmt.Fprintf(c.OutOrStdout(), "VALID %s\n", args[0])
			return nil
		},
	}
	cmd.Flags().StringVar(&pubKey, "public-key", "", "public key: hex (SPKI DER) or the path of a signing.pub file (default: local key)")
	return cmd
}

func auditVerifyBundle(path, pubKeyArg string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("cannot read export file: %w", err)
	}
	defer func() { _ = f.Close() }()
	gotSHA, err := auditBundleFileSHA(f, path)
	if err != nil {
		return err
	}

	sf, err := auditBundleReadSigFile(auditSigPath(path), gotSHA)
	if err != nil {
		return err
	}
	return auditBundleCheckSignature(sf, pubKeyArg)
}

func auditBundleFileSHA(f *os.File, path string) (string, error) {
	if st, serr := f.Stat(); serr == nil && st.IsDir() {
		return "", fmt.Errorf("%q is a directory, not an export file", path)
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("cannot read export file: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func auditBundleReadSigFile(sigPath, gotSHA string) (auditSigFile, error) {
	var sf auditSigFile
	raw, err := os.ReadFile(sigPath)
	if err != nil {
		if os.IsNotExist(err) {
			return sf, fmt.Errorf("signature file %q is missing", sigPath)
		}
		return sf, fmt.Errorf("cannot read signature file: %w", err)
	}
	if err := json.Unmarshal(raw, &sf); err != nil {
		return sf, fmt.Errorf("signature file %q is not valid JSON: %w", sigPath, err)
	}
	if sf.SchemaVersion != auditSigSchemaVersion {
		return sf, fmt.Errorf("signature file has schema version %d; this build supports version %d", sf.SchemaVersion, auditSigSchemaVersion)
	}
	if sf.SHA256 != gotSHA {
		return sf, fmt.Errorf("sha256 mismatch: the export file was changed (file %s, signature file %s)", gotSHA, sf.SHA256)
	}
	return sf, nil
}

func auditBundleCheckSignature(sf auditSigFile, pubKeyArg string) error {
	pubHex, err := auditResolvePublicKey(pubKeyArg)
	if err != nil {
		return err
	}
	pubDER, err := hex.DecodeString(pubHex)
	if err != nil {
		return fmt.Errorf("public key is not valid hex: %w", err)
	}
	if fp := auditKeyFingerprint(pubDER); fp != sf.PublicKeyFingerprint {
		return fmt.Errorf("wrong key: the public key (fingerprint %s) did not sign this export (fingerprint %s)", fp, sf.PublicKeyFingerprint)
	}
	ok, err := keysVerifySignature(string(auditSigMessage(sf.SHA256)), sf.Signature, pubHex)
	if err != nil {
		return fmt.Errorf("signature cannot be checked: %w", err)
	}
	if !ok {
		return errors.New("signature is invalid for this export")
	}
	return nil
}

func auditResolvePublicKey(arg string) (string, error) {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		return keysLoadPublicKeyHex()
	}
	if st, err := os.Stat(arg); err == nil && !st.IsDir() {
		der, rerr := os.ReadFile(arg)
		if rerr != nil {
			return "", fmt.Errorf("cannot read public key file: %w", rerr)
		}
		return hex.EncodeToString(der), nil
	}
	return arg, nil
}
