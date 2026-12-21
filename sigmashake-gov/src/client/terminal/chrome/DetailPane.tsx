import {useLayoutEffect, useRef, type KeyboardEvent, type ReactElement} from "react";
import {buildUsageEntries, type UsageBarEntry} from "../claudeAccountsModel";
import {platformLabel, type LocalHostInfo} from "../hosts";
import type {SessionState} from "../sessionState";
import {navigateFromTerminal, visibleMetricChips, type MetricChip} from "../TerminalHeader";
import type {FactoryMetrics} from "../useFactoryMetrics";
import {useClaudeUsage, useNow} from "../useClaudeAccounts";
import {Glyph} from "./Glyph";
import {presenceClassFor, stateLabel} from "./sessionSidebarModel";

export interface DetailSession {
  name: string;
  cwd: string;
  agent: string;
  state: SessionState;
  governed: boolean;
  panes: number;
}

export interface DetailPaneProps {
  open: boolean;
  onClose: () => void;
  session: DetailSession | null;
  localHost: LocalHostInfo | null;
  metrics: FactoryMetrics;
  onOpenSessions: () => void;
  onOpenWorkspaces: () => void;
  onOpenHosts: () => void;
  onOpenLimits: () => void;
}

const USAGE_CLOCK_MS = 30_000;

function chipPresence(key: string): string {
  if (key === "blocked") return "ss-presence--dnd";
  if (key === "asks") return "ss-presence--idle";
  if (key === "allowed") return "ss-presence--online";
  return "ss-presence--offline";
}

function Member({
  presence,
  name,
  meta,
  title,
  onClick,
}: {
  presence: string;
  name: string;
  meta?: string | undefined;
  title?: string | undefined;
  onClick?: (() => void) | undefined;
}): ReactElement {
  const body = (
    <>
      <span className={`ss-presence ${presence}`} aria-hidden="true" />
      <span className="ss-member-name">{name}</span>
      {meta !== undefined && <span className="ss-member-meta">{meta}</span>}
    </>
  );
  if (onClick === undefined) {
    return (
      <div className="ss-member" {...(title !== undefined ? {title} : {})}>
        {body}
      </div>
    );
  }
  return (
    <button
      type="button"
      className="ss-member"
      {...(title !== undefined ? {title} : {})}
      onClick={onClick}
    >
      {body}
    </button>
  );
}

function chipRow(chip: MetricChip): ReactElement {
  const action = chip.action;
  const hint = action !== undefined ? action.hint : chip.title;
  const nav = action !== undefined && action.kind === "nav" ? action : null;
  return (
    <Member
      key={chip.key}
      presence={chipPresence(chip.key)}
      name={chip.label}
      meta={String(chip.value)}
      title={hint}
      onClick={nav !== null ? () => navigateFromTerminal(nav.dest, nav.path) : undefined}
    />
  );
}

function usageMeta(entry: UsageBarEntry): string {
  if (entry.status === "limited") return "Limited";
  if (entry.status === "signed_out") return "Signed out";
  if (entry.status === "disabled") return "Disabled";
  if (!entry.usageKnown || entry.sessionPct === null) return "—";
  return `5h ${Math.round(entry.sessionPct)}%`;
}

function usagePresence(entry: UsageBarEntry): string {
  if (entry.status === "limited") return "ss-presence--dnd";
  if (entry.status === "active") return "ss-presence--online";
  return "ss-presence--offline";
}

function ClaudeUsageRows({onOpenLimits}: {onOpenLimits: () => void}) {
  const usage = useClaudeUsage(true);
  const now = useNow(USAGE_CLOCK_MS);
  const entries = usage.data === null ? [] : buildUsageEntries(usage.data, now);
  return (
    <>
      <h3 className="ss-member-group">Claude usage</h3>
      {entries.map((entry) => (
        <Member
          key={entry.key}
          presence={usagePresence(entry)}
          name={entry.name}
          meta={usageMeta(entry)}
          title={entry.fullName}
        />
      ))}
      {entries.length === 0 && (
        <Member
          presence="ss-presence--offline"
          name={usage.error ?? "No Claude accounts"}
        />
      )}
      <Member presence="ss-presence--offline" name="Limits…" onClick={onOpenLimits} />
    </>
  );
}

function SessionRows({session}: {session: DetailSession}) {
  return (
    <>
      <h3 className="ss-member-group">Session</h3>
      <Member
        presence={presenceClassFor(session.state) ?? "ss-presence--offline"}
        name={session.name}
        meta={stateLabel(session.state)}
      />
      <Member presence="ss-presence--offline" name={session.cwd} title={session.cwd} />
      <Member presence="ss-presence--offline" name={session.agent} meta={`${session.panes} pane${session.panes === 1 ? "" : "s"}`} />
      <Member
        presence={session.governed ? "ss-presence--online" : "ss-presence--dnd"}
        name={session.governed ? "Governed by SSG" : "Ungoverned"}
      />
    </>
  );
}

function HostRow({localHost, onOpenHosts}: {localHost: LocalHostInfo | null; onOpenHosts: () => void}) {
  return (
    <Member
      presence={localHost !== null ? "ss-presence--online" : "ss-presence--offline"}
      name={localHost !== null ? localHost.hostname : "Host not reported"}
      meta={localHost !== null ? `${platformLabel(localHost.os)} · ${localHost.arch}` : undefined}
      title="Show terminal hosts and remote sessions"
      onClick={onOpenHosts}
    />
  );
}

function factoryRow(chip: MetricChip, props: DetailPaneProps) {
  const overflow = chip.action !== undefined && chip.action.kind === "overflow" ? chip.action : null;
  if (overflow === null) return chipRow(chip);
  return (
    <Member
      key={chip.key}
      presence="ss-presence--offline"
      name={chip.label}
      meta={String(chip.value)}
      title={overflow.hint}
      onClick={overflow.itemId === "sessions" ? props.onOpenSessions : props.onOpenWorkspaces}
    />
  );
}

function DetailBody(props: DetailPaneProps) {
  const {session, localHost, metrics} = props;
  const chips = visibleMetricChips(metrics);
  const gates = chips.filter((c) => ["allowed", "blocked", "asks", "force", "total"].includes(c.key));
  const factory = chips.filter((c) => ["sessions", "agents", "workspaces"].includes(c.key));
  return (
    <div className="ss-members">
      {session !== null && <SessionRows session={session} />}
      <h3 className="ss-member-group">Host</h3>
      <HostRow localHost={localHost} onOpenHosts={props.onOpenHosts} />
      {gates.length > 0 && <h3 className="ss-member-group">Governance</h3>}
      {gates.map(chipRow)}
      {factory.length > 0 && <h3 className="ss-member-group">Factory</h3>}
      {factory.map((chip) => factoryRow(chip, props))}
      <ClaudeUsageRows onOpenLimits={props.onOpenLimits} />
    </div>
  );
}

export const DETAIL_TOGGLE_ATTR = "data-detail-toggle";

function focusIsFree(active: Element | null, aside: Element | null): boolean {
  if (active === null || active === document.body) return true;
  if (aside !== null && aside.contains(active)) return true;
  return (
    active instanceof HTMLElement &&
    active.closest(".ghostmux-page") !== null &&
    active.closest("[role='dialog']") === null
  );
}

function moveDetailFocus(open: boolean, marker: HTMLSpanElement | null): void {
  const aside = marker?.closest("aside") ?? null;
  if (open) {
    aside?.focus({preventScroll: true});
    return;
  }
  if (!focusIsFree(document.activeElement, aside)) return;
  document.querySelector<HTMLElement>(`[${DETAIL_TOGGLE_ATTR}]`)?.focus({preventScroll: true});
}

export function DetailFocusManager({open}: {open: boolean}): ReactElement {
  const marker = useRef<HTMLSpanElement>(null);
  const wasOpen = useRef(open);
  useLayoutEffect(() => {
    const before = wasOpen.current;
    wasOpen.current = open;
    if (open === before) return;
    moveDetailFocus(open, marker.current);
  }, [open]);
  return <span ref={marker} hidden />;
}

export function DetailPane(props: DetailPaneProps) {
  const {open, onClose} = props;
  const onKeyDown = (e: KeyboardEvent<HTMLElement>) => {
    if (e.key !== "Escape") return;
    e.stopPropagation();
    onClose();
  };
  return (
    <aside
      className="ss-detail"
      aria-label="Session details"
      tabIndex={-1}
      onKeyDown={onKeyDown}
    >
      <DetailFocusManager open={open} />
      <div className="ss-detail-header">
        <span>Details</span>
        <button
          type="button"
          className="ss-iconbtn"
          aria-label="Close details"
          onClick={onClose}
        >
          <Glyph name="close" />
        </button>
      </div>
      <div className="ss-detail-body">{open && <DetailBody {...props} />}</div>
    </aside>
  );
}
