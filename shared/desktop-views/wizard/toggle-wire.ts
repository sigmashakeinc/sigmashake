import type {
  WireHookToggle,
  WireMcpChange,
  WireMcpToggle,
  WizardMcpServerToggle,
} from "../../bun/rpc-types";

// The contract carries the agent toggles as lists sorted by id. A schema has no
// map with free keys. The wizard keeps maps keyed by id. These functions convert
// at the bridge, and only there.

const byId = (a: { id: string }, b: { id: string }): number =>
  a.id < b.id ? -1 : a.id > b.id ? 1 : 0;

/** The hook map of a getAgentToggles reply. */
export function hooksFromWire(list: readonly WireHookToggle[] | undefined): Record<string, boolean> {
  const out: Record<string, boolean> = {};
  for (const item of list ?? []) out[item.id] = item.enabled;
  return out;
}

/** The MCP map of a getAgentToggles reply. */
export function mcpFromWire(
  list: readonly WireMcpToggle[] | undefined,
): Record<string, WizardMcpServerToggle> {
  const out: Record<string, WizardMcpServerToggle> = {};
  for (const item of list ?? []) out[item.id] = { enabled: item.enabled, toolGroups: [...item.toolGroups] };
  return out;
}

/** The hook list of a setAgentToggles call, sorted by id. */
export function hooksToWire(map: Readonly<Record<string, boolean>>): WireHookToggle[] {
  return Object.entries(map)
    .map(([id, enabled]) => ({ id, enabled }))
    .sort(byId);
}

/** The MCP list of a setAgentToggles call, sorted by id. */
export function mcpToWire(map: Readonly<Record<string, WizardMcpServerToggle>>): WireMcpChange[] {
  return Object.entries(map)
    .map(([id, toggle]) => ({ id, enabled: toggle.enabled, toolGroups: [...toggle.toolGroups] }))
    .sort(byId);
}
