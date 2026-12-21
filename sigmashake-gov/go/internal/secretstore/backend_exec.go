package secretstore

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

var execTimeout = 3 * time.Second

const execWaitDelay = 250 * time.Millisecond

var (
	securityBin   = "/usr/bin/security"
	secretToolBin = "secret-tool"
	busctlBin     = "busctl"
	gdbusBin      = "gdbus"
)

const (
	maxValueBytes   = 4096
	securityMaxLine = 3500

	secretServiceAlias = "/org/freedesktop/secrets/aliases/default"
	secretServiceName  = "org.freedesktop.secrets"
	secretCollection   = "org.freedesktop.Secret.Collection"
)

type execResult struct {
	stdout    []byte
	code      int
	stderrLen int
}

func timeoutError(bin string) *UnavailableError {
	return &UnavailableError{
		Reason:      ReasonTimeout,
		Remediation: "the OS keychain tool did not answer within " + execTimeout.String() + "; unlock the keychain, or use token_store=file",
		Cause:       errors.New("exec timeout: " + bin),
	}
}

func deniedError(op string, cause error) *UnavailableError {
	return &UnavailableError{
		Reason:      ReasonDenied,
		Remediation: "the OS keychain refused the " + op + "; unlock the keychain, or use token_store=file",
		Cause:       cause,
	}
}

func toolMissingError(tool string, cause error) *UnavailableError {
	return &UnavailableError{
		Reason:      ReasonToolMissing,
		Remediation: tool + " is not available; install it, or use token_store=file",
		Cause:       cause,
	}
}

func runTool(bin string, args []string, stdin []byte) (execResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), execTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	winhide.Hide(cmd)
	cmd.WaitDelay = execWaitDelay
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil && ctx.Err() != nil {
		return execResult{}, timeoutError(bin)
	}
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return execResult{stdout: stdout.Bytes(), code: ee.ExitCode(), stderrLen: stderr.Len()}, nil
		}
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			return execResult{}, toolMissingError(bin, err)
		}
		return execResult{}, deniedError("call", err)
	}
	return execResult{stdout: stdout.Bytes(), stderrLen: stderr.Len()}, nil
}

func trimNL(b []byte) []byte {
	b = bytes.TrimSuffix(b, []byte("\n"))
	return bytes.TrimSuffix(b, []byte("\r"))
}

func checkValue(v []byte) error {
	if len(v) == 0 {
		return errors.New("secretstore: empty secret")
	}
	if len(v) > maxValueBytes {
		return errors.New("secretstore: secret is too long for the OS keystore backend")
	}
	for _, c := range v {
		if c < 0x21 || c > 0x7e || c == '"' || c == '\\' {
			return errors.New("secretstore: secret has a character the OS keystore backend cannot carry (store it as base64url or hex)")
		}
	}
	return nil
}

func checkQuotable(s string) error {
	if s == "" || strings.ContainsAny(s, "\"'\\\r\n\x00") {
		return errors.New("secretstore: service or account has a character the macOS Keychain backend cannot quote")
	}
	return nil
}

type guardFn func(what string)

func (g guardFn) forbid(what string) {
	if g != nil {
		g(what)
	}
}

type securityBackend struct {
	bin   string
	guard guardFn
}

func newSecurityBackend(guard func(string)) osBackend {
	return &securityBackend{bin: securityBin, guard: guard}
}

func (b *securityBackend) name() string { return "macos-keychain" }

func (b *securityBackend) probe() error {
	b.guard.forbid("macOS Keychain probe")
	res, err := runTool(b.bin, []string{"show-keychain-info"}, nil)
	if err != nil {
		return err
	}
	if res.code != 0 {
		return &UnavailableError{
			Reason:      ReasonLocked,
			Remediation: "the macOS login keychain is not usable; unlock it, or use token_store=file",
		}
	}
	return nil
}

func (b *securityBackend) get(it Item) ([]byte, error) {
	b.guard.forbid("macOS Keychain read")
	if err := checkQuotable(it.Service); err != nil {
		return nil, err
	}
	if err := checkQuotable(it.Account); err != nil {
		return nil, err
	}
	res, err := runTool(b.bin, []string{"find-generic-password", "-s", it.Service, "-a", it.Account, "-w"}, nil)
	if err != nil {
		return nil, err
	}
	switch res.code {
	case 0:
		v := trimNL(res.stdout)
		if len(v) == 0 {
			return nil, ErrNotFound
		}
		return append([]byte(nil), v...), nil
	case 44:
		return nil, ErrNotFound
	}
	return nil, deniedError("read", nil)
}

func (b *securityBackend) put(it Item, v []byte) error {
	b.guard.forbid("macOS Keychain write")
	if err := checkQuotable(it.Service); err != nil {
		return err
	}
	if err := checkQuotable(it.Account); err != nil {
		return err
	}
	if err := checkValue(v); err != nil {
		return err
	}
	line := `add-generic-password -U -s "` + it.Service + `" -a "` + it.Account + `" -w "` + string(v) + "\"\n"
	if len(line) > securityMaxLine {
		return errors.New("secretstore: secret is too long for a `security -i` line")
	}
	res, err := runTool(b.bin, []string{"-i"}, []byte(line))
	if err != nil {
		return err
	}
	if res.code != 0 || res.stderrLen > 0 {
		return deniedError("write", nil)
	}
	return nil
}

func (b *securityBackend) delete(it Item) error {
	b.guard.forbid("macOS Keychain delete")
	if err := checkQuotable(it.Service); err != nil {
		return err
	}
	if err := checkQuotable(it.Account); err != nil {
		return err
	}
	res, err := runTool(b.bin, []string{"delete-generic-password", "-s", it.Service, "-a", it.Account}, nil)
	if err != nil {
		return err
	}
	switch res.code {
	case 0:
		return nil
	case 44:
		return ErrNotFound
	}
	return deniedError("delete", nil)
}

type secretToolBackend struct {
	secretTool string
	busctl     string
	gdbus      string
	guard      guardFn
}

func newSecretToolBackend(guard func(string)) osBackend {
	return &secretToolBackend{secretTool: secretToolBin, busctl: busctlBin, gdbus: gdbusBin, guard: guard}
}

func (b *secretToolBackend) name() string { return "secret-service" }

func noServiceError(cause error) *UnavailableError {
	return &UnavailableError{
		Reason:      ReasonNoSessionBus,
		Remediation: "the Secret Service (gnome-keyring or KWallet) did not answer on the session bus; start and unlock it, or use token_store=file",
		Cause:       cause,
	}
}

func (b *secretToolBackend) probe() error {
	b.guard.forbid("Secret Service probe")
	if strings.TrimSpace(os.Getenv("DBUS_SESSION_BUS_ADDRESS")) == "" {
		return &UnavailableError{
			Reason:      ReasonNoSessionBus,
			Remediation: "no D-Bus session bus (DBUS_SESSION_BUS_ADDRESS is not set); run inside a desktop session, or use token_store=file",
		}
	}
	if _, err := exec.LookPath(b.secretTool); err != nil {
		return toolMissingError("secret-tool (libsecret-tools)", err)
	}
	locked, err := b.collectionLocked()
	if err != nil {
		return err
	}
	if locked {
		return &UnavailableError{
			Reason:      ReasonLocked,
			Remediation: "the default Secret Service collection is locked; unlock it in your desktop session, or use token_store=file",
		}
	}
	return nil
}

func (b *secretToolBackend) collectionLocked() (bool, error) {
	if p, err := exec.LookPath(b.busctl); err == nil {
		res, rerr := runTool(p, []string{"--user", "get-property", secretServiceName, secretServiceAlias, secretCollection, "Locked"}, nil)
		if rerr != nil {
			return false, rerr
		}
		if res.code != 0 {
			return false, noServiceError(nil)
		}
		switch strings.TrimSpace(string(res.stdout)) {
		case "b false":
			return false, nil
		case "b true":
			return true, nil
		}
		return false, noServiceError(errors.New("unexpected busctl answer"))
	}
	if p, err := exec.LookPath(b.gdbus); err == nil {
		res, rerr := runTool(p, []string{"call", "--session", "--dest", secretServiceName, "--object-path", secretServiceAlias,
			"--method", "org.freedesktop.DBus.Properties.Get", secretCollection, "Locked"}, nil)
		if rerr != nil {
			return false, rerr
		}
		if res.code != 0 {
			return false, noServiceError(nil)
		}
		switch strings.TrimSpace(string(res.stdout)) {
		case "(<false>,)":
			return false, nil
		case "(<true>,)":
			return true, nil
		}
		return false, noServiceError(errors.New("unexpected gdbus answer"))
	}
	return false, toolMissingError("busctl or gdbus (needed to check the keyring lock without a prompt)", nil)
}

func (b *secretToolBackend) get(it Item) ([]byte, error) {
	b.guard.forbid("Secret Service read")
	res, err := runTool(b.secretTool, []string{"lookup", "service", it.Service, "account", it.Account}, nil)
	if err != nil {
		return nil, err
	}
	switch {
	case res.code == 0:
		v := trimNL(res.stdout)
		if len(v) == 0 {
			return nil, ErrNotFound
		}
		return append([]byte(nil), v...), nil
	case res.code == 1 && res.stderrLen == 0 && len(res.stdout) == 0:
		return nil, ErrNotFound
	}
	return nil, deniedError("read", nil)
}

func (b *secretToolBackend) put(it Item, v []byte) error {
	b.guard.forbid("Secret Service write")
	if err := checkValue(v); err != nil {
		return err
	}
	res, err := runTool(b.secretTool, []string{"store", "--label=SigmaShake", "service", it.Service, "account", it.Account}, v)
	if err != nil {
		return err
	}
	if res.code != 0 {
		return deniedError("write", nil)
	}
	return nil
}

func (b *secretToolBackend) delete(it Item) error {
	b.guard.forbid("Secret Service delete")
	res, err := runTool(b.secretTool, []string{"clear", "service", it.Service, "account", it.Account}, nil)
	if err != nil {
		return err
	}
	switch {
	case res.code == 0:
		return nil
	case res.code == 1 && res.stderrLen == 0:
		return ErrNotFound
	}
	return deniedError("delete", nil)
}
