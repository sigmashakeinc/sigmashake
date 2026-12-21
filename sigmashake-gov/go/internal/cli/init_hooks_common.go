package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/sigmashakeinc/ssg-go/internal/agenthosts"
)

func ssgHooksDirGo() string {
	return agenthosts.HooksDir()
}

func legacyHooksDirGo(projectDir string) string {
	return filepath.Join(projectDir, ".ssg")
}

const nodeHookTemplateGo = `const fs = require('fs');
const cp = require('child_process');
const os = require('os');
const path = require('path');
const net = require('net');
const { AsyncLocalStorage } = require('async_hooks');

const origWriteFileSync = fs.writeFileSync;
const origWriteFile = fs.promises ? fs.promises.writeFile : null;
const origReadFile = fs.readFile;
const origReadFileSync = fs.readFileSync;
const origPromisesReadFile = fs.promises ? fs.promises.readFile : null;

const ownCall = new AsyncLocalStorage();
let syncEvalRunning = false;
function isOwnCall() {
    return syncEvalRunning || ownCall.getStore() === true;
}

const IS_WIN = process.platform === 'win32';
const SSG_BIN = process.env.SSG_BIN || (IS_WIN ? 'ssg.exe' : 'ssg');
const LEGACY_SOCKET_PATH = path.join(os.homedir(), '.sigmashake', 'evald.sock');

let resolvedSocketPath = null;
function socketPath() {
    if (resolvedSocketPath !== null) return resolvedSocketPath;
    resolvedSocketPath = process.env.SSG_DAEMON_SOCKET || '';
    if (!resolvedSocketPath) {
        try {
            const r = cp.spawnSync(SSG_BIN, ['daemon', 'socket-path'], {
                encoding: 'utf8',
                timeout: 5000,
                stdio: ['ignore', 'pipe', 'ignore']
            });
            const first = (r.stdout || '').split('\n')[0].trim();
            if (r.status === 0 && first) resolvedSocketPath = first;
        } catch (e) {
        }
    }
    if (!resolvedSocketPath) resolvedSocketPath = LEGACY_SOCKET_PATH;
    return resolvedSocketPath;
}

function pidPath() {
    return process.env.SSG_DAEMON_PID || path.join(path.dirname(socketPath()), 'evald.pid');
}

function daemonLikelyUp() {
    if (IS_WIN) return fs.existsSync(pidPath());
    if (!socketDirSafe()) return false;
    return fs.existsSync(socketPath());
}

function socketDirSafe() {
    try {
        const st = fs.lstatSync(path.dirname(socketPath()));
        const uid = typeof process.geteuid === 'function' ? process.geteuid() : -1;
        return st.isDirectory() && st.uid === uid && (st.mode & 0o022) === 0;
    } catch (e) {
        return false;
    }
}

function isIgnoredPath(fileOrDescr) {
    if (typeof fileOrDescr !== 'string') return true;
    return fileOrDescr.includes('node_modules') ||
           fileOrDescr.includes('.cache') ||
           fileOrDescr.includes('.ssg') ||
           fileOrDescr.includes('.sigmashake') ||
           fileOrDescr.includes('.git');
}

const GARBAGE = { garbage: true };
function parseVerdict(responseString) {
    if (!responseString || !String(responseString).trim()) return null;
    let verdict = null;
    for (const line of String(responseString).trim().split('\n')) {
        let parsed = null;
        try { parsed = JSON.parse(line); } catch (e) { continue; }
        if (!parsed || typeof parsed.decision !== 'string') continue;
        if (parsed.decision === 'allow' || parsed.decision === 'force') {
            if (!verdict) verdict = { allow: true };
        } else {
            return { allow: false, rule_id: parsed.rule_id, reason: parsed.reason };
        }
    }
    return verdict || GARBAGE;
}

const GARBAGE_DENY = {
    allow: false,
    rule_id: 'bad-verdict',
    reason: 'the SSG enforcer answered with a reply that is not a valid verdict'
};

function usable(result) {
    return result !== null && result !== GARBAGE;
}

function finalVerdict(daemon, cli) {
    if (usable(daemon)) return daemon;
    if (usable(cli)) return cli;
    if (cli === GARBAGE || daemon === GARBAGE) return GARBAGE_DENY;
    return null;
}

function denyError(verdict) {
    return new Error('[SigmaShake Governance] Action BLOCKED by rule ' + "'" + verdict.rule_id + "': " + verdict.reason);
}

function buildPayload(tool, fileOrDescr, content) {
    return JSON.stringify({ tool, input: { path: fileOrDescr, content: content ? content.toString() : "" } }) + '\n';
}

function verdictFromDaemonSync(payload) {
    if (IS_WIN || !daemonLikelyUp()) return null;
    const result = cp.spawnSync('nc', ['-U', socketPath()], { input: payload, encoding: 'utf8' });
    return parseVerdict(result.stdout);
}

function verdictFromCliSync(payload) {
    const result = cp.spawnSync(SSG_BIN, ['eval'], {
        input: payload,
        encoding: 'utf8',
        stdio: ['pipe', 'pipe', 'ignore']
    });
    return parseVerdict(result.stdout);
}

function evaluateSsgSync(tool, fileOrDescr, content) {
    if (isOwnCall() || isIgnoredPath(fileOrDescr)) return;

    let verdict = null;
    try {
        syncEvalRunning = true;
        const payload = buildPayload(tool, fileOrDescr, content);
        const daemon = verdictFromDaemonSync(payload);
        const cli = usable(daemon) ? null : verdictFromCliSync(payload);
        verdict = finalVerdict(daemon, cli);
    } catch (e) {
        verdict = null;
    } finally {
        syncEvalRunning = false;
    }
    if (verdict && !verdict.allow) throw denyError(verdict);
}

function verdictFromDaemonAsync(payload) {
    return new Promise((resolve) => {
        if (!daemonLikelyUp()) { resolve(null); return; }
        let responseData = '';
        let settled = false;
        const finish = (value) => {
            if (settled) return;
            settled = true;
            resolve(value);
        };
        const client = net.createConnection({ path: socketPath() }, () => {
            client.write(payload);
        });
        client.on('data', (data) => { responseData += data.toString(); client.end(); });
        client.on('end', () => finish(parseVerdict(responseData)));
        client.on('close', () => finish(parseVerdict(responseData)));
        client.on('error', () => finish(null));
        client.setTimeout(10000, () => { client.destroy(); finish(null); });
    });
}

function verdictFromCliAsync(payload) {
    return new Promise((resolve) => {
        let out = '';
        let settled = false;
        const finish = (value) => {
            if (settled) return;
            settled = true;
            resolve(value);
        };
        let child = null;
        try {
            child = cp.spawn(SSG_BIN, ['eval'], { stdio: ['pipe', 'pipe', 'ignore'] });
        } catch (e) {
            finish(null);
            return;
        }
        child.on('error', () => finish(null));
        child.stdout.on('data', (d) => { out += d.toString(); });
        child.on('close', () => finish(parseVerdict(out)));
        child.stdin.on('error', () => {});
        child.stdin.end(payload);
    });
}

async function askEnforcersAsync(tool, fileOrDescr, content) {
    const payload = buildPayload(tool, fileOrDescr, content);
    const daemon = await verdictFromDaemonAsync(payload);
    const cli = usable(daemon) ? null : await verdictFromCliAsync(payload);
    return finalVerdict(daemon, cli);
}

async function evaluateSsgAsync(tool, fileOrDescr, content) {
    if (isOwnCall() || isIgnoredPath(fileOrDescr)) return;

    let verdict = null;
    try {
        verdict = await ownCall.run(true, () => askEnforcersAsync(tool, fileOrDescr, content));
    } catch (e) {
        verdict = null;
    }
    if (verdict && !verdict.allow) throw denyError(verdict);
}

fs.writeFileSync = function(file, data, options) {
    evaluateSsgSync('write', file, data);
    return origWriteFileSync.apply(this, arguments);
};

fs.readFileSync = function(file, options) {
    evaluateSsgSync('read', file, undefined);
    return origReadFileSync.apply(this, arguments);
};

fs.readFile = function(file, options, callback) {
    const cb = typeof options === 'function' ? options : callback;
    if (typeof cb !== 'function') return origReadFile.apply(fs, arguments);
    const opts = typeof options === 'function' ? undefined : options;
    let called = false;
    const once = function() {
        called = true;
        return cb.apply(this, arguments);
    };
    evaluateSsgAsync('read', file, undefined).then(() => {
        try {
            origReadFile.call(fs, file, opts, once);
        } catch (e) {
            if (called) throw e;
            cb(e);
        }
    }, (err) => cb(err));
};

if (origPromisesReadFile) {
    fs.promises.readFile = async function(file, options) {
        await evaluateSsgAsync('read', file, undefined);
        return origPromisesReadFile.apply(this, arguments);
    };
}

if (origWriteFile) {
    fs.promises.writeFile = async function(file, data, options) {
        await evaluateSsgAsync('write', file, data);
        return origWriteFile.apply(this, arguments);
    };
}
`

const pythonHookTemplateGo = `import builtins
import io
import os
import json
import socket
import stat
import subprocess
import threading

_orig_open = builtins.open
_orig_io_open = io.open
_orig_os_open = os.open

_SSG_LOCAL = threading.local()
_SSG_SOCKET_PATH = None


def _ssg_socket_path():
    global _SSG_SOCKET_PATH
    if _SSG_SOCKET_PATH is not None:
        return _SSG_SOCKET_PATH
    path = os.environ.get("SSG_DAEMON_SOCKET", "")
    if not path:
        try:
            r = subprocess.run(
                [os.environ.get("SSG_BIN", "ssg"), "daemon", "socket-path"],
                stdin=subprocess.DEVNULL,
                capture_output=True,
                text=True,
                timeout=5,
            )
            first = (r.stdout or "").split("\n")[0].strip()
            if r.returncode == 0 and first:
                path = first
        except Exception:
            pass
    if not path:
        path = os.path.join(os.path.expanduser("~"), ".sigmashake", "evald.sock")
    _SSG_SOCKET_PATH = path
    return path

_GARBAGE = {"kind": "garbage"}
_GARBAGE_DENY = {
    "kind": "deny",
    "rule_id": "bad-verdict",
    "reason": "the SSG enforcer answered with a reply that is not a valid verdict",
}

def _parse_verdict(text):
    if not text or not text.strip():
        return None
    verdict = None
    for line in text.strip().split("\n"):
        try:
            parsed = json.loads(line)
        except ValueError:
            continue
        if not isinstance(parsed, dict) or not isinstance(parsed.get("decision"), str):
            continue
        if parsed["decision"] in ("allow", "force"):
            if verdict is None:
                verdict = {"kind": "allow"}
        else:
            return {"kind": "deny", "rule_id": parsed.get("rule_id"), "reason": parsed.get("reason")}
    return verdict or _GARBAGE

def _usable(result):
    return result is not None and result is not _GARBAGE

def _final_verdict(daemon, cli):
    if _usable(daemon):
        return daemon
    if _usable(cli):
        return cli
    if cli is _GARBAGE or daemon is _GARBAGE:
        return _GARBAGE_DENY
    return None

def _socket_dir_safe(sock_path):
    try:
        st = os.lstat(os.path.dirname(sock_path) or ".")
    except Exception:
        return False
    return stat.S_ISDIR(st.st_mode) and st.st_uid == os.geteuid() and (st.st_mode & 0o022) == 0

def _verdict_from_daemon(payload):
    if not _socket_dir_safe(_ssg_socket_path()):
        return None
    try:
        sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    except Exception:
        return None
    try:
        sock.settimeout(10)
        sock.connect(_ssg_socket_path())
        sock.sendall(payload.encode("utf-8"))
        data = b""
        while b"\n" not in data:
            chunk = sock.recv(4096)
            if not chunk:
                break
            data += chunk
        return _parse_verdict(data.decode("utf-8", "replace"))
    except Exception:
        return None
    finally:
        sock.close()

def _verdict_from_cli(payload):
    ssg_bin = os.environ.get("SSG_BIN", "ssg")
    env = os.environ.copy()
    env["SSG_CLIENT"] = "generic"
    try:
        result = subprocess.run(
            [ssg_bin, "eval"],
            input=payload,
            capture_output=True,
            text=True,
            env=env,
        )
    except Exception:
        return None
    return _parse_verdict(result.stdout)

def _evaluate_ssg(tool, path_str, mode='r'):
    if getattr(_SSG_LOCAL, "active", False): return
    if type(path_str) is not str: return

    if "site-packages" in path_str or "node_modules" in path_str or ".cache" in path_str or ".ssg" in path_str or ".sigmashake" in path_str:
        return

    is_write = False
    if type(mode) is int:
        if mode & (os.O_WRONLY | os.O_RDWR | os.O_CREAT | os.O_APPEND):
            is_write = True
    elif type(mode) is str:
        if "w" in mode or "a" in mode or "+" in mode or "x" in mode:
            is_write = True

    tool_type = "write" if is_write else "read"

    verdict = None
    try:
        _SSG_LOCAL.active = True
        payload = json.dumps({
            "tool": tool_type,
            "input": {
                "path": path_str,
                "content": ""
            }
        }) + "\n"
        daemon = _verdict_from_daemon(payload)
        cli = None if _usable(daemon) else _verdict_from_cli(payload)
        verdict = _final_verdict(daemon, cli)
    except Exception:
        verdict = None
    finally:
        _SSG_LOCAL.active = False
    if verdict is not None and verdict["kind"] == "deny":
        raise Exception(f"[SigmaShake Governance] Action BLOCKED by rule '{verdict.get('rule_id')}': {verdict.get('reason')}")

def custom_open(file, mode='r', buffering=-1, encoding=None, errors=None, newline=None, closefd=True, opener=None):
    if isinstance(file, str):
        _evaluate_ssg('read', file, mode)
    return _orig_open(file, mode, buffering, encoding, errors, newline, closefd, opener)

builtins.open = custom_open
io.open = custom_open

def custom_os_open(path, flags, mode=0o777, *, dir_fd=None):
    if isinstance(path, str):
        _evaluate_ssg('read', path, flags)
    return _orig_os_open(path, flags, mode, dir_fd=dir_fd)

os.open = custom_os_open
`

func installMultiClientRuntimeHooks(clientName string) (wrapperPath, nodeHookPath, pythonHookPath string, err error) {
	hooksRoot := ssgHooksDirGo()
	binDir := filepath.Join(hooksRoot, "bin")
	hookDir := filepath.Join(hooksRoot, "hooks")
	pythonHookDir := filepath.Join(hookDir, "python")
	nodeHookPath = filepath.Join(hookDir, "ssg-node-hook.cjs")
	pythonHookPath = filepath.Join(pythonHookDir, "sitecustomize.py")

	for _, d := range []string{binDir, hookDir, pythonHookDir} {
		if mkErr := os.MkdirAll(d, 0o755); mkErr != nil {
			return "", "", "", mkErr
		}
	}

	wrapperPath, wErr := installShellWrapperFiles(binDir, clientName)
	if wErr != nil {
		return "", "", "", wErr
	}
	if wErr := atomicWriteMode(nodeHookPath, nodeHookTemplateGo, 0o755); wErr != nil {
		return "", "", "", wErr
	}
	if wErr := atomicWrite(pythonHookPath, pythonHookTemplateGo); wErr != nil {
		return "", "", "", wErr
	}
	return wrapperPath, nodeHookPath, pythonHookPath, nil
}

func installShellWrapperFiles(binDir, clientName string) (wrapperPath string, err error) {
	if runtime.GOOS == "windows" {
		enginePath := filepath.Join(binDir, "bash.ps1")
		launcherPath := filepath.Join(binDir, "bash.cmd")
		if wErr := atomicWriteMode(enginePath, codexShellWrapperEngineWindows(), 0o755); wErr != nil {
			return "", wErr
		}
		if wErr := atomicWriteMode(launcherPath, codexShellWrapperLauncherWindows(), 0o755); wErr != nil {
			return "", wErr
		}
		return launcherPath, nil
	}

	wrapperPath = filepath.Join(binDir, "bash")
	if wErr := atomicWriteMode(wrapperPath, codexShellWrapperScript(clientName), 0o755); wErr != nil {
		return "", wErr
	}
	_ = os.Chmod(wrapperPath, 0o755)
	return wrapperPath, nil
}

func removeMultiClientRuntimeHooks(projectDir string, extra ...string) {
	hooksRoot := ssgHooksDirGo()
	legacy := legacyHooksDirGo(projectDir)
	candidates := []string{
		filepath.Join(hooksRoot, "bin", "bash"),
		filepath.Join(hooksRoot, "bin", "bash.cmd"),
		filepath.Join(hooksRoot, "bin", "bash.ps1"),
		filepath.Join(hooksRoot, "hooks", "ssg-node-hook.cjs"),
		filepath.Join(hooksRoot, "hooks", "python", "sitecustomize.py"),
		filepath.Join(legacy, "bin", "bash"),
		filepath.Join(legacy, "bin", "bash.cmd"),
		filepath.Join(legacy, "bin", "bash.ps1"),
		filepath.Join(legacy, "hooks", "ssg-node-hook.cjs"),
		filepath.Join(legacy, "hooks", "python", "sitecustomize.py"),
	}
	candidates = append(candidates, extra...)
	for _, p := range candidates {
		if _, statErr := os.Stat(p); statErr == nil {
			if rmErr := os.Remove(p); rmErr == nil {
				fmt.Fprintf(os.Stderr, "[ssg] Removed %s\n", p)
			}
		}
	}
}
