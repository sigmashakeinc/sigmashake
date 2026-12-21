# agentthreads — one Discord thread for each agent, swarm, host and account

`agentthreads` mirrors the activity of AI agents into Discord threads. It runs
inside `ssg serve`. It is off by default.

It is the only owner of the outbound side. It opens the threads and posts the
turn log. The chat bridge owns the inbound side (see "Chat bridge seam").

## What it makes

| Entity | Key | Source |
| --- | --- | --- |
| Terminal session | `session:t-<id>` | Live SS Terminal sessions of this serve, for the agents in `session_agents` (default: `claude`) |
| Agent session | `session:<id>` | ssg audit events, Claude session files |
| Subagent | `subagent:<session>/<agent>` | Claude subagent transcripts. The thread links to its parent. |
| Cloud agent | `cloud:<session id>` | The registry `~/.sigmashake/cloud-sessions.json` |
| Swarm | `swarm:<id>` | Mailbox swarm brief files (shared sources) |
| Board run | `run:<work id>` | Coordination board posts (shared sources) |
| Host | `host:<name>` | Coordination board hosts (shared sources) |
| Account | `account:<host>/<id>` | Claude account registry. Limit and failover events only. |

One key has one thread. The key map is in `<config dir>/agent-threads/state.json`
(mode 0600). It survives a restart and a re-exec. A terminal session and an
audit event with the same Claude session id share one thread.

A terminal session that the chat bridge mirror follows (`discord.mirror`, see
the chat bridge page) gets its thread from the bridge. If its agent is in
`session_agents` and the bridge thread is in this channel, this mirror uses that
thread and posts the status message and the turn log there. The bridge then does
not relay the screen (`OwnsLog`). Any other bridge thread is recorded as
`external`: this mirror posts nothing there and only points links at it, so the
links of the subagent, host and account threads reach the bridge thread. The
mark stays after the session ends. If the bridge mirror goes off while the
session lives, the mark is cleared and this mirror makes a thread. If the bridge mirror is off, or it does not
follow the session, this mirror works as before. A thread that this mirror made
before stays its thread.

### Terminal sessions

The mirror makes a thread for a terminal session only if the agent of the
session is in `session_agents`. The default list is `["claude"]`.

When the mirror starts, each live session that passes the filter gets a
thread, at any age. The mirror makes one thread for each
`create_interval_seconds`. A session that ended before the start gets no
thread. A dormant session has no live PTY, so it gets no thread. It gets one
when it lives again.

A live session can become dormant at run time. Its PTY can close by itself.
Then the terminal hub keeps the row and marks it dormant (`Session.markExited`).
The next attach wakes it.

If the session has an agent, the mirror does these things:

- It keeps the thread open.
- It posts no end line.
- It posts no second start line when the session wakes.

The end line comes in two cases. The session leaves the list, or the session is
a plain shell (no agent). A plain shell gets the end line immediately, because
it has nothing to wake.

### Cloud agents

The mirror reads `~/.sigmashake/cloud-sessions.json`. This source is on when the
mirror is on. It does not need `shared_sources`.

The path is the same file that the REST cloud list reads (`config.Path`). With
`SIGMASHAKE_TEST_DIR` or `SIGMASHAKE_HOME` set, it is under that data directory.
With no override and no home directory, the mirror has no registry path and
reports the error one time.

The thread name is `<project> · cloud: <task or slug> · <seat>`. It has at most
100 characters. The project is `sigmashake-mono`, unless the record has a
`project` field.

The mirror reads each field with care. A missing field is not an error. A field
of the wrong type is empty. The poller changes an unknown status to `unknown`
when it reads the record. So `unknown` shows in the milestone, in the state and
in the status message. The text of the status can hold a secret, so it never
goes to a post. A change from one unknown status to another posts nothing.
A file that is not a JSON array is skipped. The mirror counts it as one error,
and counts it again only when the file changes.

| Field | Use |
| --- | --- |
| `id` | The key. A record with no `id` is skipped. |
| `status` | `launched`, `sent`, `waiting`, `ready`, `collected`, `landed`, `land_failed`, `failed`, `blocked`. Each change posts a milestone. `blocked` is the old name of `land_failed`. The parser changes it to `land_failed`, so the milestone shows `land_failed`. `collected` is an active status, unless `kind` is `try` or `hedge` (see below). |
| `task`, `slug` | The title. The task goes into the first message. |
| `seat` | The end of the thread name. |
| `url` | Shown in the start milestone, but only an `https` URL, as scheme, host and path. The poller drops userinfo, query and fragment, because they can hold a token. For any other URL, the milestone says `cloud agent launched` with no URL. |
| `updatedAt`, `launchedAt` | Age of a record, for every status. The age is `updatedAt`. If `updatedAt` is not a valid time, the age is `launchedAt`. |
| `result` | The head of RESULT.md. Posted once, at the status `collected`, `landed` or `land_failed` (cut at 1500 characters). The poller removes the secrets (also the exact secrets of the mirror) before the cut. |
| `landedSha`, `error`, `blockedReason` | Shown in the final line. A `blocked` record shows `blockedReason`, or else `error`, as its error text. |
| `kind`, `until` | `kind` is `try` or `hedge` for an advisory run. `until` is the end time of a hedge. See below. |
| `workId` | Not used. |
| `attachedTerminal` | Optional. The id of the terminal session of a watcher pane that shows the agent (title `cloud · <seat> · <slug>`). See below. |

#### The cloud pane exception

A cloud record can have `attachedTerminal`. The chat bridge can have a thread
for that pane in the mirror channel. Then the log of the cloud agent goes into
that thread. The mirror makes no thread of its own. The mirror does not rename
the thread of the pane.

Every cloud agent logs into the thread of its pane. So the pane is an
exception to the `session_agents` rule. The agent of the pane does not need to
be in `session_agents`:

- `RegisterThread` stores the thread of a pane that a live (not ended) cloud
  agent attached, for any agent.
- `OwnsLog(<pane id>)` is true while the cloud agent has a thread in the mirror
  channel. The bridge then does not relay the pane.

If the pane thread is in another channel, or the field is absent, the mirror
makes its own cloud thread. The mirror never uses a thread that belongs to
another key.

A record that is older than `lookback_hours` gets no new thread. This holds for
every status. Without a valid `updatedAt` or `launchedAt`, a record with the
status `landed`, `land_failed` or `failed` gets no thread. A record with any
other status (including `collected`) gets one. The exception is a record of
kind `try` or `hedge`. After the poller reads the record, its status `collected` is
`result_collected` (state `done`), and an over hedge is `hedge_over` (state
`exited`). These two states are final, so such a record with no valid time gets
no thread.
On `landed`, `land_failed` and `failed`, the mirror posts one final line and
archives the thread.

Two kinds of record need special care:

- A seat hold (status `reserving`, id `reserve_<uuid>`) is not a session. The
  mirror skips it.
- A record with `kind` `try` or `hedge` is a Claude cloud session, so it gets a
  thread. But it never lands. Its last status is `collected`: the thread shows
  `result_collected`, posts the result, and ends. A hedge that is not final when
  its `until` time passes shows `hedge_over`, and its thread ends. If `until`
  is empty or is not a valid time, the age of the record decides: a hedge that is
  older than `lookback_hours` shows `hedge_over`. A try record that is not final
  and is older than `lookback_hours` shows `tried_stale` (state `exited`), and
  its thread ends. This covers a try whose wait timed out, or that nobody
  collected, and whose status stays `waiting`.
- `hedge_over` and `tried_stale` are not final for the poller. If the script
  collects the record later, the thread gets the milestone `result_collected` and
  the result, one time. It gets no second end line. The mirror opens the archived
  thread for the result and archives it again. This also holds after a restart
  of `ssg serve`: the poller reads the stored state `exited` of the thread.
- A record with no status shows the word `unknown` in the milestone text
  (`status: unknown`). The error text of a final line goes through the same
  redaction as the result, before the cut to 300 characters.

An old record can have no optional field at all. A field of the wrong JSON type
counts as absent. The mirror never stops for it.

## How to find a thread

The thread name is `<project> · <title> · <host>/<account>`. It has at most 100
characters. The mirror cuts the title first. It never cuts the project.

The mirror pins the first message. The message has plain `key: value` lines:

- `title`, `project`, `kind`, `key`
- `line` (governance, streaming or platform)
- `cwd` (a terminal session only; the home directory shows as `~`)
- `host`, `account`, `agent`
- `session`, `swarm`, `run`, `parent`
- `started`
- `prompt` (the first 1500 characters)

Use Discord search with a keyword, `in:`, or `has:pin`. In a forum channel, the
thread gets the tag of the project, or the tag of the product line, if that tag
exists. The mirror never creates a tag.

## Sessions that Discord binds to a thread

The chat bridge binds a terminal session to a Discord thread when a person
starts or attaches the session from Discord. The mirror reads that binding
(`Options.ThreadForSession`, read-only) so that a session gets one thread, not
two. A new terminal session waits up to 5 seconds for its binding.

- The bound thread is in the mirror channel: the mirror reuses it. It posts its
  first message, status message and milestones there, never renames it, and
  makes no thread.
- The bound thread is in another channel: the mirror makes its own thread as
  usual. The pinned first message gets a `bridge_thread: <link>` line. The mirror
  never edits the bound thread.
- The binding comes after the mirror made its thread: the mirror keeps its
  thread (it never deletes one). It adds the `bridge_thread` line with its next
  edit.

  One exception exists, so that one session has one thread. The bridge thread
  is in the mirror channel. The mirror thread is less than 2 minutes old. The
  mirror thread has only the header (no turn, no tool call, no end line). Then
  the bridge thread replaces the mirror thread. The mirror does these steps:

  1. It posts the header and the status in the bridge thread.
  2. It gives the bridge thread the mirror name one time.
  3. It posts one line "This session continues in <link>." in the old thread.
  4. It archives the old thread.

  A 429 on that line keeps the request (`pending_retire` in `state.json`), so a
  restart finishes it. The start line stays in the old thread.
- The lookup fails: the session counts as unbound, and the mirror logs the
  failure once.

One rule applies to the binding lookup and to `RegisterThread` (see "Chat
bridge seam"). One session has one thread. `state.json` is the only map from a
session to its thread. The bridge keeps its own binding list. The mirror only
reads that list. These cases follow from the rule:

- The session has the bound thread already: nothing changes.
- The bound thread is in another channel: the mirror links it and does not use
  it.
- The bridge calls `RegisterThread` for a thread in the mirror channel: the
  mirror uses the thread and gives it the mirror name one time.
- The binding lookup finds a thread of an existing binding: the mirror uses the
  thread and keeps its name.
- Discord reports a thread as gone: the mirror never uses it again.

A rolling status message in each thread shows the state, the links, and the
last milestones. A status message links to the threads of its swarm, host,
account and parent. A host, swarm or account thread lists its threads.

### Status message

The mirror edits the status message in place. The message has these lines:

- `status:` one of `🟢 working`, `🟡 waiting for input`, `⏹ ended`, `❌ failed`.
- `turn: <n> · last activity: <HH:MM> UTC · tools: <n>`. The tool count is for
  the whole session. The line shows for a Claude session that has a transcript.
- `updated:`, the links, and the last milestones.

The turn number starts again at 1 when the terminal session gets a new Claude
session id. The thread stays the same. The mirror first reads the old
transcript to its end and posts the turn that is finished or open. Then it
removes the cursor of the old transcript, after Discord accepted the last
message. The new transcript then starts at turn 1.

## What it posts

### Milestones

Start, prompt, board claim, progress, done and blocked, commit and push,
needs-input, account failover, quota limit and error. The mirror batches the
milestones. It never posts each tool call.

### Turn log

For a Claude session that has a transcript, the mirror posts one message for
each finished turn. The message has up to three parts:

1. `> **you:** <prompt>`. The first 300 characters of the prompt. One quote line
   for each prompt line. At most 6 lines.
2. The final reply of Claude as markdown. The reply is the text after the last
   tool call. The mirror cuts it at about 1700 characters. A cut ends with
   `… (reply cut — !screen for the live screen)`. The mirror closes a code
   block that the cut leaves open.
3. `🔧 Read ×3 · Edit ×1 · Bash ×2`. The count of each tool in the turn. The
   line is not there if the turn used no tool.

A turn ends at the first of these events:

- The next real user prompt. A tool result is not a prompt.
- A reply with `stop_reason` `end_turn`.
- 20 seconds with no new transcript line. The mirror does not use this rule
  while a tool call waits for its result. If more records of the same turn
  come after this rule, the mirror posts them as a continuation message. A
  continuation message has no prompt line.

A message never has more than 2000 characters. All text goes through `Redact`.

The mirror keeps one cursor for each transcript in `state.json`. The cursor
moves only after Discord accepted the message of the turn. If a message was not
sent when `ssg serve` stopped, the restart sends it. The restart never skips a
turn, and it never sends a turn twice. At the first sight of a session, the
turns that are finished already are history. The mirror does not post them.
The mirror removes the cursor when the session ends.

### Session end

When a terminal session ends, the mirror posts the last turn, and then one end
line:

`⏹ ended · <duration> · <turns> turns · last: <state>`

`<state>` is `working` or `waiting for input`. The mirror edits the status
message to `⏹ ended`. Then it archives the thread. The mirror removes the
cursor of the transcript after it sent the end line. The mirror opens an
archived thread before it posts to it. It archives the thread again, if the
session is still ended.

### Orphan threads

An orphan is a terminal session thread whose session is not live. This happens
when `ssg serve` stops before it sends the end line. A session is not live if it
is not in the session list, or if it is dormant and has no agent. A dormant
session that has an agent is live for this check: the restore sweep wakes it
after a restart of `ssg serve`. The mirror checks for orphans at each poll, and
also at the start.

The mirror ends a thread only after two polls in a row without the session.
The first poll is the grace time, because a session can come back immediately
after a restart. After the second poll, the mirror posts the end line,
archives the thread and removes the cursor. The `ended`
flag in `state.json` makes this happen one time. Sometimes the end line is sent
and only the archive is missing. Then a later run archives the thread and posts
no second end line. The mirror does not look for orphans while the terminal
source is not ready.

### Rates

- One new message for each thread in 30 seconds, at most (`post_interval_seconds`).
  A turn log message goes before a milestone batch.
- One status message for each thread, edited in place. Edits are 5 seconds apart.
- One new thread each 10 seconds, at most.
- A global backoff on HTTP 429.

## Chat bridge seam

The chat bridge does not open a second thread for a session that the mirror
owns. `*Mirror` has these methods. The `ThreadDirectory` interface of the
`chatbridge` package names them. This package does not import `chatbridge`.
The server package converts `LiveThread` to `chatbridge.ThreadRef`.

| Method | Meaning |
| --- | --- |
| `SessionForThread(threadID)` | The terminal session id of a mirror thread. |
| `RegisterThread(sessionID, agent, channelID, threadID)` | The bridge made this thread. The mirror uses it (see the rules below). |
| `OwnsLog(sessionID)` | The mirror posts the log of this session. `OwnsLog` stops the screen relay and the transcript relay of the chat bridge. It also gates every post of the bridge into a mirror thread: while it is false there, the bridge posts nothing and records a denial. |
| `ClaimsSession(sessionID, agent, channelID)` | Optional. The mirror will own the log of a thread that the bridge made a moment ago, but it has not found the thread yet (it does so in the next poll). The bridge starts no relay for such a thread. The claim is true only while the mirror runs, the bridge mirror is on, the channel is ready and is the channel of the thread, the agent is in `session_agents`, and the session has no stored thread. An external ref counts as no thread: the next poll turns it into a reused ref. A shell, another agent, a stopped mirror or an unlicensed install is not claimed. The window of a claim starts when the mirror first claims the session. It does not start when the thread was made. The bridge ends the claim after the window, so a thread never stays silent. The window is 60 seconds, or 3 poll periods (`AdoptWindow`) if that is longer. It is never longer than 30 minutes. |
| `AdoptWindow()` | Optional. Three poll periods (`AdoptPolls` times `poll_seconds`). The bridge uses the longer of this value and its own 60 seconds, cut to 30 minutes. `poll_seconds` has a maximum of 600, so three polls always fit in that cut. A slow poll then does not end the claim before the mirror adopts the thread, and the turn does not post twice. |
| `UserTitle(threadID, name)` | `ok=false` for the name that the mirror set. Else the bare title: the `<project> · ` prefix and the ` · <host>/<account>` suffix are removed. |
| `LiveThreads()` | Live terminal sessions that have a mirror thread, with the `ChannelID`, `Agent` and `Title` of each. A dry-run mirror lists none. |

`RegisterThread` stores nothing in these cases:

- The mirror is off.
- `agent` is not in `session_agents`. The cloud-pane exception below is the
  only exception.
- The mirror channel is not known yet.
- The thread is not in the mirror channel.

If `RegisterThread` stores nothing, the mirror makes its own thread. It can
also use the bridge thread through the binding lookup. The lookup adds the
`bridge_thread` line to a thread of another channel.

If `RegisterThread` stores the thread, the mirror pins the first message in it.
The mirror posts the status and the turn log in it. It gives the thread the
mirror name one time. A session that has a thread keeps it. One exception
exists: the thread is young and has only the header (see "Sessions that
Discord binds to a thread"). The call does not wait for Discord. The map is in
`state.json`, so a restart makes no second thread.

`OwnsLog` is true only when all of these are true:

- The mirror is on.
- The channel state is `ready` (not `blocked`, not `dry-run`).
- The session has a thread in the mirror channel. The mirror made that thread,
  or took it from the bridge.
- The agent of the session is in `session_agents`. The cloud-pane exception
  below is the only exception.

A session that is bound to a bridge thread in another channel is not owned.
The bridge keeps its relay for that thread.

While `OwnsLog` is false for a mirror thread, the bridge posts nothing into
that thread (answer, notice, menu or card), and it records a denial.

The cloud-pane exception: a terminal pane that a live (not ended) cloud agent
attached (`attachedTerminal`) is stored for any agent. Every cloud agent logs
into the thread of its pane. `OwnsLog` is true for that pane when the cloud
agent has a thread in the mirror channel. An ended cloud agent posts no more,
so the bridge relays the pane again.

Two keys can have the same session id. An alias key is a key that points to
the thread of another key (the owner). The mirror never makes an alias of a key
that has a thread.

If both keys have a thread, the key that receives the session id last keeps
its thread and owns the session. The thread of the other key gets one end line
with a link to the owner. The mirror archives that thread. The queued work of an alias key that has no
thread moves to the owner.

In `ssg serve`, `agentThreadsManager.directory()` returns an adapter that does
not change. It calls the current mirror. When the mirror is off or restarts, it
answers `ok=false`, `false` or an empty list.

## Safety

- **Fail closed.** The mirror checks the permission overwrites of the channel.
  If `@everyone` can read the channel, the mirror posts nothing and logs one
  warning. The mirror checks again every minute (two GET calls), so a channel
  that becomes public stops receiving posts within one minute.
- **Discord errors.** Only HTTP 404 with code 10003 (Unknown Channel) means
  that a thread is gone. Code 10008 (Unknown Message) means that a person
  deleted the status or first message: the mirror posts it again in the same
  thread. Code 50083 means that Discord archived the thread by itself. The
  mirror opens the thread and retries immediately, with no error count. The
  same rule applies to a thread that Discord archived before its first message,
  pin and status are done: the mirror opens it before those steps. One
  successful call clears the error backoff of a thread.
- **Escape sequences.** The mirror removes terminal escape sequences (for
  example `ESC[31m`) from milestone, board and cloud text. It does this before
  the secret redaction. `StripEscapes` does this work. `chatbridge.StripANSI`
  calls it too, so one copy of the pattern exists.
- **State size.** Each hour, the mirror removes old threads from the store. An
  old thread is ended and archived. Its end line was sent more than 30 days ago
  (`ended_at` in `state.json`). The mirror also removes the session links and
  the transcript cursors of the thread. The Discord thread stays.

  The age counts from the end, not from the start. A session that ran for
  months and ended just now stays. A thread from an older version has no
  `ended_at`. The first pass sets it, and the 30 days start then.

  A thread stays while the mirror has a record of it in memory (a source still
  sees the session). If the store forgets it, the next update makes a second
  thread. An alias stays while its target thread stays.
- **Redaction.** All text goes through `Redact` before it leaves the machine.
  It removes tokens, keys, credentials in URLs, environment values, email
  addresses and the home directory. Bot tokens never appear in a post.
  `Redact` first removes control characters (a token split by one is still
  found), and it always runs on the full text BEFORE a cut. The audit source
  hands over the full redacted text with `Update.TextMax`, and the mirror
  removes exact secrets and then cuts. The cloud source cuts the result itself,
  so it redacts the result with `Mirror.RedactText` (patterns and exact
  secrets) before the cut.
- **Account labels** (email addresses) are never read.

## Enable it

1. Make the Discord channel `sigma-ssg` private.
2. Give the bot these permissions in the channel:
   - View Channel
   - Send Messages
   - Create Public Threads
   - Send Messages in Threads
   - Manage Threads (to archive)
   - Manage Messages (for pins)
   - Read Message History
   - View Audit Log (for thread renames)

   A thread rename has no actor in the Discord event. The bridge reads the
   actor from the audit log of the guild. Without View Audit Log the bridge
   cannot read the actor, so it ignores the rename and sends one warning event.
3. Add this to `<config dir>/chatbridge/config.json`.

```json
"agent_threads": {
  "enabled": true,
  "dry_run": true,
  "session_agents": ["claude"]
}
```

4. Turn it on in dry-run mode: `ssg agent-threads enable --dry-run`. The log
   shows each call that the mirror would make. Nothing goes to Discord, and no
   state file is written.
5. Turn it on for real: `ssg agent-threads enable`.

Note: the Discord bot token and one channel id of the guild come from the same
config file.

The CLI, the REST API and the MCP tools set the same three switches and the
`session_agents` list in the config file. They restart the mirror. No
`ssg serve` restart is needed.

A `session_agents` list has 1 to 12 known agent ids. The ids come from the
registry of SS Terminal (`terminal.KnownAgentIDs`): `claude`, `codex`, `aider`,
`opencode`, `cursor-agent`, `pi`, `grok`. These cases are an error (HTTP 400): an
empty list, an empty name, an unknown name. The mirror stores names in lower
case, with no double names.

| Surface | Read | Write |
| --- | --- | --- |
| CLI | `ssg agent-threads status` | `ssg agent-threads enable [--dry-run] [--shared-sources] [--session-agents claude,codex]`, `ssg agent-threads disable` |
| REST | `GET /api/agent-threads` | `POST /api/agent-threads/settings` with `{"enabled": bool, "dry_run": bool, "shared_sources": bool, "session_agents": [string]}` |
| MCP | `ssg_agent_threads_status` | `ssg_agent_threads_set` |

`SSG_AGENT_THREADS=1`, `=dry-run` or `=0` overrides `enabled` and `dry_run`.
The state shows `env_override` when it is set. The state also shows in
`GET /api/chatbridge/state` under `agent_threads`. The dashboard has no toggle
yet.

The mirror needs no license. It runs at each tick and each poll while `enabled`
is on.

| Setting | Default | Meaning |
| --- | --- | --- |
| `enabled` | `false` | Turn the mirror on. A bot token is required. |
| `dry_run` | `false` | Log the calls. Do not call Discord. |
| `channel_name` | `sigma-ssg` | The channel, found by name in the guild. |
| `channel_id`, `guild_id` | empty | Override the lookup by name. |
| `host` | host name | The host name in thread names. |
| `session_agents` | `["claude"]` | The agents whose terminal sessions get a thread. Names are not case sensitive. An empty list means the default. |
| `shared_sources` | `false` | Mirror the board, hosts and mailbox swarms. |
| `poll_seconds` | 10 | Interval between source polls (maximum 600: a larger value is cut to 600, so that 3 polls fit in the 30-minute adopt window of the bridge). |
| `post_interval_seconds` | 30 | Minimum time between two messages of one thread (floor: 5). |
| `create_interval_seconds` | 10 | Minimum time between two thread creations. |
| `lookback_hours` | 6 | How far back the audit, board, mailbox and cloud sources read at first start. |
| `prompt_chars` | 1500 | Prompt length in the first message (maximum 1500). |

## Several hosts

Each host keeps its own key map. A host that runs the chat bridge mirror owns
the thread of each of its terminal sessions (see above). The other sources do
not change. Set `"shared_sources": true` on **one** host
only. If two hosts set it, each host creates its own thread for the same board
run or swarm. Session and account threads are per host and need no flag.
Account keys include the host name.

The cloud agent registry is a file of one host. If two hosts read the same
registry, each host makes a thread for each cloud agent.

## Tests

The tests use a fake Discord client. They cover these areas:

- Thread naming and truncation
- Project derivation
- De-duplication across a restart
- Redaction
- Rate-limit batching
- The fail-closed check
- The forum and text channel paths
- The agent filter
- The turn log (finish rules, cut and limits, restart cursor)
- The end line
- The archive and unarchive flow
- The cloud agent registry (bad and partial files)
- The chat bridge seam
