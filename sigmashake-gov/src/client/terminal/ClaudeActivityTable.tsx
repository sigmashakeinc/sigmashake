import type { ReactElement } from "react";
import type { ClaudeAccountActivity, ClaudeActivitySnapshot } from "./claudeAccountsClient";
import { formatCompactCount, formatTokPerSec, type UsageBarEntry } from "./claudeAccountsModel";
import { caHint } from "./claudeAccountsStyles";

const ZERO_ROW = {
  liveSessions: 0,
  liveAgents: 0,
  tokPerSec: 0,
  total5h: 0,
  totalToday: 0,
  cacheRead: 0,
} as const;

export function activityForEntry(
  snapshot: ClaudeActivitySnapshot,
  entry: Pick<UsageBarEntry, "id" | "slotIds">,
): Omit<ClaudeAccountActivity, "slot"> {
  const slots = entry.slotIds.length > 0 ? entry.slotIds : [entry.id];
  const sum = { ...ZERO_ROW } as { -readonly [K in keyof typeof ZERO_ROW]: number };
  for (const slot of new Set(slots)) {
    const row = snapshot.accounts.find((a) => a.slot === slot);
    if (row === undefined) continue;
    sum.liveSessions += row.liveSessions;
    sum.liveAgents += row.liveAgents;
    sum.tokPerSec += row.tokPerSec;
    sum.total5h += row.total5h;
    sum.totalToday += row.totalToday;
    sum.cacheRead += row.cacheRead;
  }
  return sum;
}

const NO_DATA = "—";
const ALL_NAME = "All Claude";

type Figures = Omit<ClaudeAccountActivity, "slot">;
type TokenState = "ok" | "no data yet" | "loading" | "not available";

function tokenState(snapshot: ClaudeActivitySnapshot | null): TokenState {
  if (snapshot === null) return "no data yet";
  if (snapshot.source === "unavailable") return "not available";
  if (snapshot.pending === true && (snapshot.all === undefined || snapshot.all === null)) return "loading";
  return "ok";
}

function Num({ name, what, text, why }: { name: string; what: string; text: string; why: string }): ReactElement {
  return (
    <td
      className="claude-activity__cell ss-num"
      aria-label={`${name} ${what}: ${text === NO_DATA ? why : text}`}
    >
      {text}
    </td>
  );
}

function Cells({
  name,
  row,
  tokens,
}: {
  name: string;
  row: Figures | null;
  tokens: TokenState;
}): ReactElement {
  const live = (f: (r: Figures) => string): string => (row === null || tokens === "loading" ? NO_DATA : f(row));
  const tok = (f: (r: Figures) => string): string => (row === null || tokens !== "ok" ? NO_DATA : f(row));
  const liveWhy = tokens === "loading" ? "loading" : "no data yet";
  return (
    <>
      <Num name={name} what="live sessions" text={live((r) => String(r.liveSessions))} why={liveWhy} />
      <Num name={name} what="live agents" text={live((r) => String(r.liveAgents))} why={liveWhy} />
      <Num name={name} what="tokens per second" text={tok((r) => formatTokPerSec(r.tokPerSec))} why={tokens} />
      <Num name={name} what="tokens in the 5-hour window" text={tok((r) => formatCompactCount(r.total5h))} why={tokens} />
      <Num name={name} what="tokens today" text={tok((r) => formatCompactCount(r.totalToday))} why={tokens} />
      <Num name={name} what="cache-read tokens" text={tok((r) => formatCompactCount(r.cacheRead))} why={tokens} />
    </>
  );
}

function allFigures(snapshot: ClaudeActivitySnapshot, all: Figures | null): Figures {
  if (all !== null) return all;
  const sum = { ...ZERO_ROW } as { -readonly [K in keyof typeof ZERO_ROW]: number };
  for (const a of snapshot.accounts) {
    sum.liveSessions += a.liveSessions;
    sum.liveAgents += a.liveAgents;
  }
  return sum;
}

export function ClaudeActivityTable({
  entries,
  snapshot,
  failed,
}: {
  entries: readonly UsageBarEntry[];
  snapshot: ClaudeActivitySnapshot | null;
  failed: boolean;
}): ReactElement {
  const tokens = tokenState(snapshot);
  const showAll = snapshot === null || snapshot.all !== undefined;
  const allRow =
    snapshot === null ? null : allFigures(snapshot, snapshot.all ?? null);
  const allTokens: TokenState = snapshot !== null && snapshot.all === null && tokens === "ok" ? "no data yet" : tokens;
  return (
    <table aria-label="Live Claude activity per account" className="claude-activity">
      <caption className={`${caHint} term-ca-hint--caption`}>
        Live activity. Sessions and agents (with subagents) now. The token numbers come from
        SigmaShake Tokens. Tok/s is the rate over the last 60 seconds and counts all token
        classes, like the Tokens dashboard. Tokens 5h and Tokens today follow the Tokens
        dashboard totals. Cache read shows cache-read tokens apart.
        {tokens === "not available" ? " SigmaShake Tokens data is not available." : ""}
        {failed ? " The last update failed." : ""}
      </caption>
      <colgroup>
        <col className="claude-activity__col claude-activity__col--account" />
        <col className="claude-activity__col claude-activity__col--sessions" />
        <col className="claude-activity__col claude-activity__col--agents" />
        <col className="claude-activity__col claude-activity__col--rate" />
        <col className="claude-activity__col claude-activity__col--tokens" />
        <col className="claude-activity__col claude-activity__col--tokens" />
        <col className="claude-activity__col claude-activity__col--cache" />
      </colgroup>
      <thead>
        <tr className="claude-activity__head-row">
          <th scope="col" className="claude-activity__head claude-activity__head--account">Account</th>
          <th scope="col" className="claude-activity__head">Sessions</th>
          <th scope="col" className="claude-activity__head">Agents</th>
          <th scope="col" className="claude-activity__head">Tok/s</th>
          <th scope="col" className="claude-activity__head">Tokens 5h</th>
          <th scope="col" className="claude-activity__head">Tokens today</th>
          <th scope="col" className="claude-activity__head">Cache read</th>
        </tr>
      </thead>
      <tbody>
        {entries.map((entry) => {
          const row = snapshot === null ? null : activityForEntry(snapshot, entry);
          return (
            <tr key={entry.key} data-slot={entry.id} className="claude-activity__row">
              <th scope="row" className="claude-activity__account ss-truncate" title={entry.fullName}>
                {entry.name}
              </th>
              <Cells name={entry.name} row={row} tokens={tokens} />
            </tr>
          );
        })}
        {showAll ? (
          <tr data-slot="all" className="claude-activity__row claude-activity__row--all">
            <th scope="row" className="claude-activity__account ss-truncate" title={ALL_NAME}>
              {ALL_NAME}
            </th>
            <Cells name={ALL_NAME} row={allRow} tokens={allTokens} />
          </tr>
        ) : null}
      </tbody>
    </table>
  );
}
