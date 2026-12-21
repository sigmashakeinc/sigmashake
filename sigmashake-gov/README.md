<p align="center">
  <a href="https://sigmashake.com">
    <img src="https://docs.sigmashake.com/img/hero.png" alt="SigmaShake — AI Agent Guardrails" width="900"/>
  </a>
</p>

<h1 align="center">@sigmashake/ssg</h1>

<p align="center">
  <strong>AI Agent Guardrails.</strong> Sub-2ms governance for every AI agent. Local-first. Open source (Apache-2.0) and free.
</p>

<p align="center">
  <a href="https://www.npmjs.com/package/@sigmashake/ssg"><img src="https://img.shields.io/npm/v/@sigmashake/ssg?color=CB3837&logo=npm" alt="npm version"/></a>
  <a href="https://www.npmjs.com/package/@sigmashake/ssg"><img src="https://img.shields.io/npm/dm/@sigmashake/ssg?color=CB3837" alt="npm downloads"/></a>
  <a href="https://pypi.org/project/sigmashake/"><img src="https://img.shields.io/pypi/v/sigmashake?color=3776AB&logo=pypi&logoColor=white" alt="PyPI"/></a>
  <a href="https://github.com/orgs/sigmashakeinc/packages/container/package/ssg"><img src="https://img.shields.io/badge/ghcr.io-sigmashakeinc%2Fssg-0db7ed?logo=docker&logoColor=white" alt="Docker"/></a>
  <a href="https://github.com/sigmashakeinc/sigmashake/releases"><img src="https://img.shields.io/github/v/release/sigmashakeinc/sigmashake?logo=github" alt="GitHub release"/></a>
  <a href="./LICENSE"><img src="https://img.shields.io/badge/license-Apache--2.0-blue" alt="License: Apache-2.0"/></a>
  <a href="https://docs.sigmashake.com"><img src="https://img.shields.io/badge/docs-docs.sigmashake.com-4a9eff?logo=readthedocs&logoColor=white" alt="Docs"/></a>
  <a href="https://discord.gg/ghWA8Xhs4T"><img src="https://img.shields.io/badge/discord-join-5865F2?logo=discord&logoColor=white" alt="Discord"/></a>
</p>

<p align="center">
  <a href="#install">Install</a> ·
  <a href="#quick-start">Quick start</a> ·
  <a href="#see-it-in-action">Demos</a> ·
  <a href="#documentation">Docs</a> ·
  <a href="https://discord.gg/ghWA8Xhs4T">Discord</a>
</p>

---

## Open source and free

SSG is open source under the Apache License 2.0. It is free. No license, subscription or account is needed to use it.

- Source: [github.com/sigmashakeinc/sigmashake](https://github.com/sigmashakeinc/sigmashake)
- Releases: [github.com/sigmashakeinc/sigmashake/releases](https://github.com/sigmashakeinc/sigmashake/releases)
- Update manifest: [cli-latest.json](https://github.com/sigmashakeinc/sigmashake/releases/download/updates/cli-latest.json)

## What is SSG?

SSG is SigmaShake's AI agent governance CLI. It evaluates every tool call your AI agent is about to make against a set of local rules — blocking dangerous operations, asking for approval on risky ones, and recording everything to a queryable audit log. It runs locally in sub-2 milliseconds and works with 12 adapters: **Claude Code**, **Cursor**, **Grok**, **Grok Bot**, **GitHub Copilot**, **Codex**, **Antigravity**, **Pi**, **Aider**, **OpenCode**, **Replit**, and a **generic** stdin/stdout fallback.

## See it in action

### 🛡️ Real-time approval dashboard

A local dashboard at `http://localhost:5599` shows pending approvals, blocked commands, and a live audit stream.

![SSG approval dashboard — rule evaluation in action](https://docs.sigmashake.com/img/demos/eval-demo.gif)

### 🌍 Optional rules hub

Install rulesets from a hub that you run. Set `SSG_HUB_API_URL` to its address. With none set, ssg makes no hub request. The commands `ssg hub list`, `uninstall`, and `prune` work on local files and need no hub.

> 🎥 [Watch the full dashboard tour](https://docs.sigmashake.com/img/demos/dashboard_demo.webm) (WebM, 208 KB) · or read the [dashboard docs](https://docs.sigmashake.com/dashboard).

## Why teams pick SSG

- 🏠 **Local-first evaluation** — no outbound AI calls for governance
- ⚡ **Sub-2ms rule eval** — faster than the network call it gates
- 🧩 **Works everywhere** — Claude Code, Cursor, Copilot, Codex, Antigravity, Pi
- 🔍 **Queryable audit trail** — every decision stored locally; searchable from the CLI
- 🌐 **Hub rulesets** — install rule packs from a hub that you set up (optional)
- 🏢 **Fleet-ready** — SSO, org policies, and SIEM forwarding when you set a fleet server URL (`SSG_FLEET_API_URL`)

## Install

Install from GitHub. The install script downloads the release binary from GitHub Releases and checks its signature.

```bash
curl -fsSL https://github.com/sigmashakeinc/sigmashake/releases/latest/download/install.sh | sh
ssg --help
```

On Windows, use PowerShell:

```powershell
irm https://github.com/sigmashakeinc/sigmashake/releases/latest/download/install.ps1 | iex
```

You can also download a binary by hand from [GitHub Releases](https://github.com/sigmashakeinc/sigmashake/releases), or install with a package manager:

```bash
pnpm add -g @sigmashake/ssg
```

### Every channel

| Channel | Install |
|---------|---------|
| npm | `pnpm add -g @sigmashake/ssg` |
| PyPI | `pip install sigmashake` |
| Homebrew | `brew install sigmashakeinc/tap/ssg` |
| winget | `winget install SigmaShake.SSG` |
| Docker (OS-agnostic) | `docker run --rm -i ghcr.io/sigmashakeinc/ssg:latest eval < call.json` |

The Docker image at `ghcr.io/sigmashakeinc/ssg` is also the install path for musl distros (Alpine, Chimera) and hosts running glibc < 2.24. See the [Docker guide](https://docs.sigmashake.com/getting-started) for usage.

## Quick start

```bash
ssg init       # install adapters for detected AI clients + local config
ssg setup      # guided ruleset selection
ssg serve      # start the local approval dashboard at localhost:5599
```

Evaluate a single tool call from the shell:

```bash
echo '{"tool":"Bash","input":{"command":"rm -rf /"}}' | ssg eval
```

Wire SSG into a specific client (or every supported one):

```bash
ssg init --client=claude-code    # or: cursor | copilot | codex | antigravity | pi
ssg init --client=all            # install every adapter regardless of detection
ssg init --no-devkit             # skip the devkit tools install (also skipped when CI or SSG_DEVKIT=off is set)
```

The devkit commands (`ssg devkit status`, `ssg devkit install`) are free. They run the one-command install, the host wiring and the updates. The tools `stk`, `headroom` and `wt` are free developer utilities. With `ssg init --yes`, or with no terminal, `ssg init` starts the install in the background. Set `SSG_DEVKIT=off` to stop it.

### First run & data location

`ssg init` asks for no acceptance. ssg is open source ([Apache-2.0](https://github.com/sigmashakeinc/sigmashake/blob/main/LICENSE)).

| Flag / env | Description |
|---|---|
| `--accept-terms` | Accepted for compatibility. It does nothing. |
| `--home <dir>` | Portable data-home directory (default `~/.sigmashake`); sets `SIGMASHAKE_HOME` for the run and persists `dataHome` in `wizard.json`. |
| `--data-dir <dir>` | Alias for `--home`. |
| `SIGMASHAKE_HOME` | Env-var equivalent of `--home`; honored identically. |

The three Desktop shells (Linux, macOS, Windows) use the same `ssg serve` wizard.

## Documentation

Full reference and guides at **[docs.sigmashake.com](https://docs.sigmashake.com)**.

| Get started | Integrate |
|---|---|
| 🚀 [Getting started](https://docs.sigmashake.com/getting-started) | 🔌 [MCP server](https://docs.sigmashake.com/mcp) |
| ⚡ [Intro](https://docs.sigmashake.com/) | 🤖 [Claude Code](https://docs.sigmashake.com/claude-code-integration) |
| 📺 [Dashboard](https://docs.sigmashake.com/dashboard) | 🧩 [Every adapter](https://docs.sigmashake.com/adapters) |

| Author rules | Operate |
|---|---|
| 📝 [Rule syntax](https://docs.sigmashake.com/rule-syntax) | 💻 [CLI reference](https://docs.sigmashake.com/cli) |
| 🌍 Hub: set `SSG_HUB_API_URL` | 🏗️ [Architecture](https://docs.sigmashake.com/architecture) |
| 📦 [Publishing rulesets](https://docs.sigmashake.com/publishing) | 🏢 Fleet: set `SSG_FLEET_API_URL` |

## Supported AI clients

`ssg init` configures, out of the box:

<p align="center">
  <img src="https://img.shields.io/badge/Claude_Code-000000?logo=anthropic&logoColor=white" alt="Claude Code"/>
  <img src="https://img.shields.io/badge/Cursor-000000?logo=cursor&logoColor=white" alt="Cursor"/>
  <img src="https://img.shields.io/badge/GitHub_Copilot-24292e?logo=github&logoColor=white" alt="GitHub Copilot"/>
  <img src="https://img.shields.io/badge/Codex-412991?logo=openai&logoColor=white" alt="Codex"/>
  <img src="https://img.shields.io/badge/Antigravity-111111" alt="Antigravity"/>
  <img src="https://img.shields.io/badge/Pi-7C3AED" alt="Pi"/>
</p>

## Useful commands

| Command | What it does |
|---|---|
| `ssg init` | Install agent adapters and local configuration |
| `ssg setup` | Walk through recommended setup and ruleset selection |
| `ssg serve` | Start the local approval dashboard |
| `ssg changelog` | Show recent SSG release notes |
| `ssg eval` | Evaluate a tool call from stdin (JSON) |
| `ssg audit search` | Query local audit history for agents, tools, and actions |
| `ssg audit export` | Export the local audit log as JSON Lines or CSV (`--since`, `--until`, `--format`, `--out`, `--session`, `--decision`). |
| `ssg allow <domain\|pkg>...` | Batch-allowlist domains or packages; interactive TTY checklist of pending ASKs. An owned domain (a domain that you run) is set in the dashboard Network tab only (not in the terminal Network rules strip) |
| `ssg rule ...` | List, search, enable, disable, and edit rules |
| `ssg hub ...` | Search, install, update, and audit Hub rulesets (needs `SSG_HUB_API_URL`; `list`, `uninstall`, and `prune` are local) |
| `ssg doctor` | Headline **ARMED** or **UNGUARDED** — first intercept |
| `ssg demo` | Simulated FORCE / DENY / ASK / ALLOW intercept (under a minute) |
| `ssg mcp-server` | Start the local MCP server for agent integrations |
| `ssg terminal spawn` | Create a governed terminal session and launch an agent (`--agent`, `--prompt`, `--prompt-file`, `--cwd`) |
| `ssg terminal state <id>` | Show the state of a governed terminal session (`--screen`, `--idle-after`) |
| `ssg terminal send <id>` | Type text into an existing governed terminal session (`--text` or `--stdin`, `--enter`, `--self`, `--json`) |

## Governed terminal API

`ssg serve` has three routes for governed terminal sessions. Send the token in the `X-SigmaShake-Token` header. The `ssg terminal` commands send it for you.

### POST /api/terminal/sessions

This route creates a session. It accepts four new fields:

- `prompt`: the text to give to the agent. It needs an `agent`.
- `cwd`: the absolute path of an existing directory.
- `resumeSessionId`: an optional UUID of a Claude Code conversation. See below.
- `acceptTrustFor`: an optional string. It lets the server accept the Claude Code folder-trust dialog for one folder.
- `closeOnDone`: an optional boolean. It applies to a task window only: agent `claude` with a non-empty `prompt`. Such a window closes itself when the Claude work is done, unless the request says `false`. A window with no `prompt` never closes itself, and `true` does not change that. See "closeOnDone" below.

A create can carry a `requestId` (8 to 128 characters of `A-Z a-z 0-9 _ -`). If the client gives up on the request, it sends `POST /api/terminal/sessions/cancel-create` with the same `{"requestId":"..."}`. The server then ends that session if no client is attached to it. A create with a canceled id answers `409` (`SSG-TERM-0018`), and a second create with the same id answers `409` (`SSG-TERM-0019`). A bad id answers `400` (`SSG-TERM-0017`).

The server types the launch line into the governed PTY. The guard evaluates that line. A prompt cannot start with `-`. The prompt limit is 32 KiB. An ungoverned session refuses a prompt or a `cwd` (409).

If the request has a `prompt`, the response has `launched: true`. This means that the server will type the line after the answer, not that it did. A `cwd` alone does not set `launched`.

The shell starts in the requested `cwd`, and the server does not type a `cd`. A user rc file (`~/.zshrc`, `~/.bashrc`, PowerShell profile) that runs `cd` or `Set-Location` now changes the directory of a new session.

`resumeSessionId` (optional, agent `claude` only) is the UUID of an existing Claude Code conversation. The pane launches `claude --remote-control --resume '<id>'` and keeps the id, so a restart of `ssg serve` resumes the same conversation. Text that is not a UUID, an empty value, or any other agent gives 400 (`SSG-TERM-0003`). The response `launch` holds the resume command, or the server types it when there is a `prompt`.

#### closeOnDone

A task window (agent `claude`, non-empty `prompt`) closes through the same path as `DELETE /api/terminal/sessions/{id}`, so the client removes the tab. A second close answers `404`. The server saves the flag with the session, so a restart keeps it. The check runs in the snapshot tick (every 5 seconds). The window closes 120 seconds after the work is done:

- The last hook is a Stop that reported no background task, no timer and no live subagent, and the Claude process is idle. A permission prompt, a question, a busy turn, a live timer, or a crashed Claude keeps the window.
- Or the last hook is a SessionEnd with the reason `prompt_input_exit` (the operator ended Claude), and no Claude process runs. The reasons `clear`, `resume`, `logout` and `other` never close a window.
- Any later hook (except the idle_prompt notification) or a keystroke of the operator starts the 120 seconds again. Output of the PTY does not. After a restart of `ssg serve`, the 120 seconds count from the start at the earliest.
- A window that was done before a restart still closes after Claude resumes. The resume (SessionStart with the source `resume`) keeps the quiet Stop as the last hook, and the 120 seconds count from the resume at the earliest. The transcript must show no turn after that Stop, and Claude must be idle. A window that was cut off (a background task, a live subagent, a timer, or an unknown timer count at the last Stop) stays open after the resume. The sources `startup`, `clear` and `compact` start the 120 seconds again as any other hook does.

#### acceptTrustFor

Claude Code shows a folder-trust dialog the first time it runs in a folder. The first choice is "No, exit". A blind Enter therefore ends Claude. Use `acceptTrustFor` to accept the dialog for a folder that you trust.

- The `agent` must be `claude`.
- The value must be an absolute path.
- The value must equal the `cwd` after `filepath.Clean`.
- Any other value returns `SSG-TERM-0006` (400). The server creates no session.

The server then runs one watcher for the session. The watcher works for 30 seconds from the spawn at most. It acts only when the rendered screen shows the trust dialog, and the path after "Accessing workspace:" equals the cleaned value exactly. The watcher sends Down once. It reads the screen again. It sends Enter once, only when the selection marker is on "Yes, I trust this folder". It accepts at most once for each session. It writes one line to the server log when it accepts. It writes one line when the dialog shows another folder. It stops when a Claude input box shows (the folder is trusted already), or when the 30 seconds end. A partial repaint after Down does not stop it. The watcher sends nothing in any other case.

| Code | HTTP | Cause |
|---|---|---|
| `SSG-TERM-0006` | 400 | The `prompt` is not valid, or `acceptTrustFor` is not valid (see above). |
| `SSG-TERM-0007` | 400 | The `cwd` is not valid. |
| `SSG-TERM-0008` | 413 | The `prompt` is larger than 32 KiB. |
| `SSG-TERM-0009` | 409 | The session is not governed. |

```bash
curl -X POST "http://localhost:5599/api/terminal/sessions" \
  -H "X-SigmaShake-Token: $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"agent":"claude","prompt":"Fix the failing test","cwd":"/home/dev/app"}'
```

```bash
ssg terminal spawn --agent claude --prompt "Fix the failing test" --cwd /home/dev/app
```

### GET /api/terminal/sessions/{id}

This route returns the state of one session. It accepts two query values:

- `screen`: an integer from 0 to 500. It adds the last N lines of terminal text.
- `idleAfter`: a number of seconds from 1 to 3600. The default is 5. It sets the time without output before the state is `idle`.

The response has these fields: `state` (`starting`, `running`, `idle`, or `dormant`), `alive`, `lastOutputAt`, `idleSeconds`, `liveAgentSupported`, and `screen`.

The state `exited` does not occur. A stopped shell becomes `dormant`.

A bad query value returns `SSG-TERM-0010` (400).

```bash
curl "http://localhost:5599/api/terminal/sessions/$ID?screen=40&idleAfter=10" \
  -H "X-SigmaShake-Token: $TOKEN"
```

```bash
ssg terminal state "$ID" --screen 40 --idle-after 10
```

### POST /api/terminal/sessions/{id}/ask

This route types one line into a Claude Code pane. It sends Enter as a separate write. It returns `{reply, model, ms}` for that turn only. The route needs the dashboard token.

Before the server writes any byte to the PTY, the rendered screen must show an empty Claude prompt box. A dialog (for example the folder-trust dialog), a draft, an unknown screen and a screen that cannot be read all return `SSG-TERM-0015` (409). The server writes zero bytes in that case. A pane with no live Claude process (for example a plain shell) returns `SSG-TERM-0012` (422) before the screen check.

| Code | HTTP | Cause |
|---|---|---|
| `SSG-TERM-0011` | 409 | Another ask runs on the session. |
| `SSG-TERM-0012` | 422 | The pane does not run Claude Code. |
| `SSG-TERM-0013` | 504 | The turn did not end in time. |
| `SSG-TERM-0014` | 502 | The write or the wait failed. |
| `SSG-TERM-0015` | 409 | The pane is not at an empty Claude prompt. |

## Authentication

Local rule evaluation, local dashboard usage, and local audit inspection work **without signing in**. Signing in is optional.

## Community & support

- 💬 **Discord** — [discord.gg/ghWA8Xhs4T](https://discord.gg/ghWA8Xhs4T)
- 🐛 **Report an issue** — [github.com/sigmashakeinc/sigmashake/issues](https://github.com/sigmashakeinc/sigmashake/issues)
- 🏢 **Support** — [support@sigmashake.com](mailto:support@sigmashake.com)

## License

Apache License 2.0. See [`LICENSE`](./LICENSE) for the full text and [`NOTICE`](./NOTICE) for attribution. Contributions are welcome at [github.com/sigmashakeinc/sigmashake](https://github.com/sigmashakeinc/sigmashake).

<p align="center">
  <sub>Copyright 2024-2026 SigmaShake contributors · <a href="https://sigmashake.com">sigmashake.com</a> · <a href="https://docs.sigmashake.com/policies/privacy-policy">Privacy</a></sub>
</p>
