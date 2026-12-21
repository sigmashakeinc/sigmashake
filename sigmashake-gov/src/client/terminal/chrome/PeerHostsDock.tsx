import { useMemo, useState, type CSSProperties } from "react";
import {
  groupPeerHosts,
  type NormalizedHostSession,
  type NormalizedHosts,
  type NormalizedPairedPeer,
  type NormalizedWork,
  type PeerHostView,
} from "../hosts";
import { usePeerHosts, type PeerHostsState } from "./usePeerHosts";

function relTime(epochSeconds: number): string {
  if (!Number.isFinite(epochSeconds) || epochSeconds <= 0) return "never";
  const ms = epochSeconds > 1e12 ? epochSeconds : epochSeconds * 1000;
  const minutes = Math.floor((Date.now() - ms) / 60_000);
  if (minutes < 1) return "just now";
  if (minutes < 60) return `${minutes}m ago`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}h ago`;
  return `${Math.floor(hours / 24)}d ago`;
}

function cwdLeaf(cwd: string): string {
  const parts = cwd.split(/[\\/]/).filter((part) => part !== "");
  return parts[parts.length - 1] ?? cwd;
}

function summarize(views: readonly PeerHostView[]): string {
  const known = views.filter((v) => !v.boardOnly);
  const peers = known.length;
  const online = known.filter((v) => v.ok).length;
  const live = views.reduce((n, v) => n + v.liveCount, 0);
  const work = views.reduce((n, v) => n + v.claims.length, 0);
  return `${online}/${peers} · ${live} live · ${work} work`;
}

function SessionParts({ session }: { session: NormalizedHostSession }) {
  return (
    <>
      <span style={{ color: session.dormant ? "var(--color-fg-3)" : "var(--color-hig-green)", flexShrink: 0 }}>
        {session.dormant ? "dormant" : "live"}
      </span>
      <span style={{ flexShrink: 0 }}>{session.title || session.id}</span>
      {session.agent !== "" && <span style={mutedStyle}>· {session.agent}</span>}
      <span title={session.cwd} style={{ ...ellipsisStyle, color: "var(--color-fg-3)" }}>
        · {cwdLeaf(session.cwd)}
      </span>
    </>
  );
}

function SessionLine({ session }: { session: NormalizedHostSession }) {
  return (
    <div data-testid="peer-host-session" style={lineStyle}>
      <SessionParts session={session} />
    </div>
  );
}

function ClaimLine({ claim }: { claim: NormalizedWork }) {
  return (
    <div data-testid="peer-host-claim" style={lineStyle}>
      <span style={{ ...ellipsisStyle, flex: 1 }}>{claim.subject}</span>
      {claim.agent !== "" && <span style={mutedStyle}>{claim.agent}</span>}
      <span style={mutedStyle}>{relTime(claim.ts)}</span>
    </div>
  );
}

function PeerHostDetails({ view }: { view: PeerHostView }) {
  return (
    <div style={detailsStyle}>
      {view.error !== "" && <div style={errorStyle}>{view.error}</div>}
      {view.warning !== "" && <div style={mutedStyle}>{view.warning}</div>}
      {view.sessions.map((session) => (
        <SessionLine key={session.id} session={session} />
      ))}
      {view.sessionsTruncated && <div style={mutedStyle}>{`+${view.sessionsOmitted} more sessions`}</div>}
      {view.claims.map((claim, index) => (
        <ClaimLine key={`${claim.workId}:${claim.ts}:${claim.agent}:${index}`} claim={claim} />
      ))}
      {view.claimsTruncated && <div style={mutedStyle}>{`+${view.claimsOmitted} more claims`}</div>}
    </div>
  );
}

function PeerHostRow({ view }: { view: PeerHostView }) {
  const [expanded, setExpanded] = useState(false);
  return (
    <div data-testid="peer-host-row" style={rowStyle}>
      <button
        type="button"
        data-testid="peer-host-toggle"
        aria-expanded={expanded}
        onClick={() => setExpanded((prev) => !prev)}
        style={rowButtonStyle}
      >
        <span
          role="img"
          aria-label={view.boardOnly ? "board only" : view.ok ? "ok" : "not ok"}
          style={dotStyle(view.ok, view.boardOnly)}
        />
        <strong style={{ fontSize: 12, color: "var(--color-fg-0)" }}>{view.name}</strong>
        {view.platformLabel !== "" && (
          <span className="ghostmux-header-chip" aria-label={`Host OS: ${view.platformLabel}`}>
            {view.platformLabel}
          </span>
        )}
        <span style={mutedStyle}>{`${view.liveCount} live · ${view.dormantCount} dormant`}</span>
        {view.claims.length > 0 && <span style={mutedStyle}>{`${view.claims.length} work`}</span>}
        <span style={{ ...mutedStyle, marginLeft: "auto" }}>{relTime(view.lastSeen)}</span>
      </button>
      {expanded && <PeerHostDetails view={view} />}
    </div>
  );
}

const PEER_STATE_LABEL: Record<Exclude<NormalizedPairedPeer["status"], "ok">, string> = {
  offline: "offline",
  unauthorized: "pairing refused: pair again",
  error: "error",
};

const PEER_HINT =
  'To open a session of another host: run "ssg remote pair" on that host, then "ssg remote peer add <link>" on this host.';

const PEER_STATE_HINT: Record<Exclude<NormalizedPairedPeer["status"], "ok">, string> = {
  offline: "That host is off or not on the tailnet.",
  unauthorized: 'Pair again: run "ssg remote pair" on that host, then "ssg remote peer add <link>" on this host.',
  error: "Try again. The error is shown above.",
};

function peerStateLabel(peer: NormalizedPairedPeer): string {
  if (peer.status !== "ok") return PEER_STATE_LABEL[peer.status];
  const live = peer.sessions.filter((session) => !session.dormant).length;
  return `${live} live · ${peer.sessions.length - live} dormant`;
}

function PeerSessionButton({
  peer,
  session,
  onOpen,
}: {
  peer: NormalizedPairedPeer;
  session: NormalizedHostSession;
  onOpen?: (peer: string, sessionId: string, title: string) => void;
}) {
  const title = session.title || session.id;
  return (
    <button
      type="button"
      data-testid="peer-session-open"
      aria-label={`Open ${title} on ${peer.name}`}
      disabled={onOpen === undefined}
      onClick={() => onOpen?.(peer.name, session.id, title)}
      style={{ ...rowButtonStyle, ...lineStyle }}
    >
      <SessionParts session={session} />
    </button>
  );
}

function PeerBlock({
  peer,
  onOpen,
}: {
  peer: NormalizedPairedPeer;
  onOpen?: (peer: string, sessionId: string, title: string) => void;
}) {
  return (
    <div data-testid="peer-block" style={rowStyle}>
      <div style={lineStyle}>
        <strong style={{ fontSize: 12, color: "var(--color-fg-0)" }}>{peer.name}</strong>
        <span style={mutedStyle}>{peerStateLabel(peer)}</span>
      </div>
      <div style={detailsStyle}>
        {peer.error !== "" && <div style={errorStyle}>{peer.error}</div>}
        {peer.status !== "ok" && (
          <div data-testid="peer-state-hint" style={mutedStyle}>
            {PEER_STATE_HINT[peer.status]}
          </div>
        )}
        {peer.status === "ok" && peer.sessions.length === 0 && <div style={mutedStyle}>no sessions</div>}
        {peer.status === "ok" &&
          peer.sessions.map((session) => (
            <PeerSessionButton key={session.id} peer={peer} session={session} onOpen={onOpen} />
          ))}
      </div>
    </div>
  );
}

export interface PeerHostsDockViewProps {
  views: readonly PeerHostView[];
  peers?: readonly NormalizedPairedPeer[];
  onOpenPeerSession?: (peer: string, sessionId: string, title: string) => void;
  meshReachable: boolean;
  meshError: string;
  boardConfigured?: boolean;
  boardReachable: boolean;
  boardError?: string;
  hostsError?: string;
  open: boolean;
  onToggle: () => void;
}

type DockStatus = Omit<PeerHostsDockViewProps, "views" | "peers" | "onOpenPeerSession" | "open" | "onToggle">;

function StatusLines({ status }: { status: DockStatus }) {
  const { boardConfigured = false, boardError = "", hostsError = "" } = status;
  return (
    <>
      {!status.meshReachable && (
        <div role="status" style={errorStyle}>
          {`mesh unreachable: ${status.meshError || "unknown error"}`}
        </div>
      )}
      {boardConfigured && !status.boardReachable && (
        <div style={mutedStyle}>{`board unreachable: ${boardError || "unknown error"}`}</div>
      )}
      {hostsError !== "" && <div style={mutedStyle}>{`hosts unavailable: ${hostsError}`}</div>}
    </>
  );
}

function DockBody({
  views,
  peers,
  onOpenPeerSession,
  status,
}: {
  views: readonly PeerHostView[];
  peers: readonly NormalizedPairedPeer[];
  onOpenPeerSession?: (peer: string, sessionId: string, title: string) => void;
  status: DockStatus;
}) {
  const empty = views.length === 0 && peers.length === 0 && (status.hostsError ?? "") === "";
  return (
    <div style={bodyStyle}>
      <StatusLines status={status} />
      {peers.length === 0 && <div style={mutedStyle}>{PEER_HINT}</div>}
      {peers.map((peer) => (
        <PeerBlock key={peer.name} peer={peer} onOpen={onOpenPeerSession} />
      ))}
      {empty && <div style={mutedStyle}>No other hosts</div>}
      {views.map((view) => (
        <PeerHostRow key={view.key} view={view} />
      ))}
    </div>
  );
}

function DockHeader({ views, open, onToggle }: Pick<PeerHostsDockViewProps, "views" | "open" | "onToggle">) {
  return (
    <button type="button" data-testid="peer-dock-toggle" aria-expanded={open} onClick={onToggle} style={headerStyle}>
      <span style={{ fontSize: 12, fontWeight: 600, color: "var(--color-fg-0)" }}>Other hosts</span>
      <span style={mutedStyle}>{summarize(views)}</span>
    </button>
  );
}

export function PeerHostsDockView({
  views,
  peers = [],
  onOpenPeerSession,
  open,
  onToggle,
  ...status
}: PeerHostsDockViewProps) {
  return (
    <section aria-label="Other hosts" data-testid="peer-hosts-dock" style={dockStyle}>
      <DockHeader views={views} open={open} onToggle={onToggle} />
      {open && <DockBody views={views} peers={peers} onOpenPeerSession={onOpenPeerSession} status={status} />}
    </section>
  );
}

const DEFAULT_STATUS: DockStatus = {
  meshReachable: true,
  meshError: "",
  boardConfigured: false,
  boardReachable: true,
  boardError: "",
};

function statusOf(data: NormalizedHosts | null, hostsError: string): DockStatus {
  if (data === null) return { ...DEFAULT_STATUS, hostsError };
  return {
    meshReachable: data.meshReachable,
    meshError: data.meshError,
    boardConfigured: data.boardConfigured,
    boardReachable: data.boardReachable,
    boardError: data.boardError,
    hostsError,
  };
}

export function peerDockHidden(state: Pick<PeerHostsState, "data" | "failure" | "gated">): boolean {
  return state.gated || (state.data === null && state.failure === "");
}

export function PeerHostsDockFromState({
  state,
  onOpenPeerSession,
}: {
  state: PeerHostsState;
  onOpenPeerSession?: (peer: string, sessionId: string, title: string) => void;
}) {
  const { data, failure, open, toggle } = state;
  const views = useMemo(() => (data ? groupPeerHosts(data) : []), [data]);
  if (peerDockHidden(state)) return null;
  return (
    <PeerHostsDockView
      views={views}
      peers={data?.peers ?? []}
      onOpenPeerSession={onOpenPeerSession}
      open={open}
      onToggle={toggle}
      {...statusOf(data, failure)}
    />
  );
}

export function PeerHostsDock({
  onOpenPeerSession,
}: {
  onOpenPeerSession?: (peer: string, sessionId: string, title: string) => void;
} = {}) {
  const state = usePeerHosts();
  return <PeerHostsDockFromState state={state} onOpenPeerSession={onOpenPeerSession} />;
}

const dockStyle: CSSProperties = {
  position: "sticky",
  bottom: 0,
  marginTop: "auto",
  zIndex: 1,
  background: "var(--ss-bg-sidebar)",
  flexShrink: 0,
  display: "flex",
  flexDirection: "column",
  gap: 4,
  padding: "6px 8px",
  borderTop: "1px solid var(--color-line-0)",
};

const headerStyle: CSSProperties = {
  display: "flex",
  alignItems: "center",
  gap: 8,
  padding: 0,
  background: "none",
  border: "none",
  color: "var(--color-fg-0)",
  cursor: "pointer",
  textAlign: "left",
  font: "inherit",
  minWidth: 0,
  flexWrap: "wrap",
};

const bodyStyle: CSSProperties = {
  display: "flex",
  flexDirection: "column",
  gap: 4,
  maxHeight: "45vh",
  overflow: "auto",
};

const rowStyle: CSSProperties = {
  display: "flex",
  flexDirection: "column",
  gap: 2,
  paddingTop: 4,
  borderTop: "1px solid var(--color-line-0)",
};

const rowButtonStyle: CSSProperties = {
  display: "flex",
  alignItems: "center",
  gap: 6,
  flexWrap: "wrap",
  padding: "2px 0",
  background: "none",
  border: "none",
  color: "var(--color-fg-1)",
  cursor: "pointer",
  textAlign: "left",
  font: "inherit",
  fontSize: 11,
  minWidth: 0,
};

const detailsStyle: CSSProperties = {
  display: "flex",
  flexDirection: "column",
  gap: 3,
  paddingLeft: 14,
  paddingTop: 2,
};

const lineStyle: CSSProperties = {
  display: "flex",
  alignItems: "center",
  gap: 6,
  fontSize: 11,
  color: "var(--color-fg-2)",
  minWidth: 0,
};

const ellipsisStyle: CSSProperties = {
  overflow: "hidden",
  textOverflow: "ellipsis",
  whiteSpace: "nowrap",
  minWidth: 0,
};

const mutedStyle: CSSProperties = {
  fontSize: 10,
  color: "var(--color-fg-3)",
};

const errorStyle: CSSProperties = {
  fontSize: 11,
  color: "var(--color-fg-0)",
  borderLeft: "2px solid var(--color-hig-red)",
  paddingLeft: 6,
};

function dotStyle(ok: boolean, boardOnly: boolean): CSSProperties {
  return {
    width: 8,
    height: 8,
    borderRadius: "50%",
    flexShrink: 0,
    background: boardOnly ? "var(--color-fg-3)" : ok ? "var(--color-hig-green)" : "var(--color-hig-red)",
  };
}
