import type { ReactElement } from "react";
import { RunHeader, type RunHeaderCountItem } from "../../components/run/RunHeader";
import { countStatuses, jobStatusOfSession } from "../../components/run/run-status";
import {
  SESSION_STATE_PRIORITY,
  worstSessionState,
  type SessionState,
} from "../sessionState";
import { stateLabel, type SidebarGroup } from "./sessionSidebarModel";

const STATES = (Object.keys(SESSION_STATE_PRIORITY) as SessionState[]).sort(
  (a, b) => SESSION_STATE_PRIORITY[b] - SESSION_STATE_PRIORITY[a],
);

export function SessionRunHeader({ groups }: { groups: readonly SidebarGroup[] }): ReactElement {
  const states = groups.flatMap((group) => group.rows.map((row) => row.state));
  const items: RunHeaderCountItem[] = STATES.map((state) => ({
    key: state,
    status: jobStatusOfSession(state),
    label: stateLabel(state).toLowerCase(),
    count: states.filter((s) => s === state).length,
  }));
  const worst = worstSessionState(states);
  return (
    <RunHeader
      title="Terminal windows"
      trigger="SS Terminal"
      status={jobStatusOfSession(worst)}
      statusLabel={stateLabel(worst)}
      countItems={items}
      counts={countStatuses(states.map(jobStatusOfSession))}
    />
  );
}
