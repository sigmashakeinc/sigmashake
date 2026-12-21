import DesktopBridge, { DesktopView } from "desktopview";
import {
  AGENT_HOOK_APPLICABILITY,
  AGENT_MCP_APPLICABILITY,
  HOOK_CATALOG,
  MCP_CATALOG,
} from "../../../sigmashake-gov/src/client/core/agent-catalog/toggle-catalog";
import { RULE_CATEGORIES } from "../../../sigmashake-gov/src/client/core/categories";
import type {
  AgentMetaDto,
  HubRulesetDto,
  WizardFileDiff,
  WizardInitPlan,
  WizardMcpServerToggle,
  WizardPlanAdapterOp,
  WizardPlanFileOp,
  WizardRPC,
} from "../../bun/rpc-types";
import {
  devkitOutcomeFromLog,
  devkitPlanLines,
  devkitSkipHonored,
  manualInitCommand,
} from "./devkit-step";
import { hooksFromWire, hooksToWire, mcpFromWire, mcpToWire } from "./toggle-wire";

const rpc = DesktopView.defineRPC<WizardRPC>({
  maxRequestTime: 180_000,
  handlers: { requests: {}, messages: {} },
});
const view = new DesktopBridge.DesktopView({ rpc });

function el(id: string): HTMLElement {
  return document.getElementById(id) as HTMLElement;
}

function after(ms: number, fn: () => void): () => void {
  const c = new AbortController();
  AbortSignal.timeout(Math.max(0, ms)).addEventListener("abort", () => fn(), {
    once: true,
    signal: c.signal,
  });
  return () => c.abort();
}

function withTimeout<T>(p: Promise<T>, ms: number): Promise<T> {
  return new Promise((resolve, reject) => {
    const t = after(ms, () => reject(new Error("timeout")));
    p.then(
      (v) => {
        t();
        resolve(v);
      },
      (e) => {
        t();
        reject(e);
      },
    );
  });
}

type Step = "agents" | "configure" | "rules" | "workspace" | "install" | "done";
const STEP_ORDER: Step[] = ["install", "done"];
const CUSTOMIZE_STEP_ORDER: Step[] = [
  "agents",
  "configure",
  "rules",
  "workspace",
  "install",
  "done",
];
const STEP_LABEL: Record<Step, string> = {
  agents: "Agent",
  configure: "Features",
  rules: "Rules",
  workspace: "Workspace",
  install: "Get started",
  done: "Done",
};
let customizing = false;

function activeStepOrder(): Step[] {
  return customizing ? CUSTOMIZE_STEP_ORDER : STEP_ORDER;
}

const AUTO_CONTINUE_MS = 1500;

let selectedAgent: AgentMetaDto | null = null;
let agentChosenByUser = false;
let chosenDir = "";
let homeDir = "";
let selfProtection = true;
let devkitSkip = false;
let devkitSkipHonoredByHost = true;

let startAtLogin = false;

let createShortcut = true;

const selectedRulesets = new Set<string>();
let hubRulesetsLoaded = false;
let hubSearchTimer: (() => void) | null = null;
let hubRulesetsCache: HubRulesetDto[] = [];
let selectedCategoryFilter = "";

const history: Step[] = [];

let pendingHooks: Record<string, boolean> = {};
let pendingMcp: Record<string, WizardMcpServerToggle> = {};
let baselineHooks: Record<string, boolean> = {};
let baselineMcp: Record<string, WizardMcpServerToggle> = {};

function currentStep(): Step {
  return (document.body.getAttribute("data-step") as Step) || "install";
}

function goStep(step: Step, opts: { push?: boolean } = {}) {
  if (opts.push) {
    const cur = currentStep();
    if (cur !== step) history.push(cur);
  }
  document.body.setAttribute("data-step", step);
  updateChrome(step);
  if (step === "agents") void loadAgents();
  if (step === "rules") void enterRules();
  if (step === "workspace") void enterWorkspace();
  if (step === "install") enterInstall();
  if (step === "done") enterDone();
}

function goBack() {
  const prev = history.pop();
  if (!prev) return;
  if (history.length === 0) customizing = false;
  document.body.setAttribute("data-step", prev);
  updateChrome(prev);
  if (prev === "agents") void loadAgents();
  if (prev === "install") enterInstall();
}

let chromeInitialized = false;

function updateChrome(step: Step) {
  const order = activeStepOrder();
  const idx = Math.max(0, order.indexOf(step));
  const pct = Math.round((idx / (order.length - 1)) * 100);
  const fill = document.getElementById("wiz-progress-fill");
  if (fill) fill.style.width = `${pct}%`;
  const stepName = STEP_LABEL[step];
  const progressEl = document.querySelector<HTMLElement>('[role="progressbar"]');
  if (progressEl) {
    progressEl.setAttribute("aria-valuenow", String(idx + 1));
    progressEl.setAttribute("aria-valuemin", "1");
    progressEl.setAttribute("aria-valuemax", String(order.length));
    progressEl.setAttribute("aria-label", `Step ${idx + 1} of ${order.length}: ${stepName}`);
  }
  if (chromeInitialized) {
    const announceEl = document.getElementById("wiz-step-announce");
    if (announceEl) {
      announceEl.textContent = `Step ${idx + 1} of ${order.length}: ${stepName}`;
    }
    const activeHeading = document.querySelector<HTMLElement>(`#step-${step} h1`);
    if (activeHeading) {
      if (!activeHeading.hasAttribute("tabindex")) {
        activeHeading.setAttribute("tabindex", "-1");
      }
      activeHeading.focus({ preventScroll: true });
    }
  }
  chromeInitialized = true;
  const back = el("wiz-back") as HTMLButtonElement;
  back.hidden = history.length === 0 || step === "done";
}

el("wiz-back").addEventListener("click", goBack);

const SVG_NS = "http://www.w3.org/2000/svg";

function makeGlyph(glyphMarkup: string): SVGSVGElement {
  const svg = document.createElementNS(SVG_NS, "svg");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("fill", "none");
  svg.setAttribute("stroke", "currentColor");
  svg.setAttribute("stroke-width", "1.7");
  svg.setAttribute("stroke-linecap", "round");
  svg.setAttribute("stroke-linejoin", "round");
  const wrapper = `<svg xmlns="${SVG_NS}">${glyphMarkup}</svg>`;
  const parsed = new DOMParser().parseFromString(wrapper, "image/svg+xml");
  const root = parsed.documentElement;
  for (const child of Array.from(root.childNodes)) {
    svg.appendChild(svg.ownerDocument.importNode(child, true));
  }
  return svg;
}

const DEFAULT_PROFILE = "barebones";
let profileRecorded = false;

async function recordDefaultProfile(): Promise<void> {
  if (profileRecorded) return;
  const result = await view.rpc!.request.setProfile({ profile: DEFAULT_PROFILE });
  if (!result.ok) throw new Error(result.error || "setProfile failed");
  profileRecorded = true;
}

const agentsGrid = el("agents-grid");
const errAgents = el("err-agents");
const btnSkipAgents = el("btn-skip-agents") as HTMLButtonElement;
let agentsLoaded = false;
let lastAgentList: AgentMetaDto[] = [];

async function fetchAgents(): Promise<AgentMetaDto[]> {
  if (agentsLoaded) return lastAgentList;
  const result = await withTimeout(view.rpc!.request.listAgents({}), 8000);
  if (!result.ok) throw new Error(result.error || "listAgents failed");
  paintAgents(result.agents);
  agentsLoaded = true;
  return result.agents;
}

async function loadAgents() {
  for (const b of agentsGrid.querySelectorAll<HTMLButtonElement>(".agent-card")) {
    b.disabled = false;
  }
  errAgents.textContent = "";
  if (agentsLoaded) return;
  try {
    await fetchAgents();
  } catch (e) {
    errAgents.textContent = `${String(e)} Press "I'll set this up later" to let SigmaShake detect your agent, or go Back and try again.`;
  }
}

function paintAgents(list: AgentMetaDto[]) {
  lastAgentList = list;
  while (agentsGrid.firstChild) agentsGrid.removeChild(agentsGrid.firstChild);
  for (const a of list) agentsGrid.appendChild(makeAgentCard(a));
}

function makeAgentCard(a: AgentMetaDto): HTMLButtonElement {
  const card = document.createElement("button");
  card.type = "button";
  card.className = a.recommended ? "agent-card is-recommended" : "agent-card";
  card.setAttribute("data-agent", a.id);
  card.style.setProperty("--agent-accent", a.accent);

  const tagText = a.detected ? "Detected" : a.recommended ? "Recommended" : null;
  if (tagText) {
    const tag = document.createElement("span");
    tag.className = a.detected ? "agent-tag agent-tag--detected" : "agent-tag";
    tag.textContent = tagText;
    card.appendChild(tag);
  }

  const head = document.createElement("div");
  head.className = "agent-head";
  const icon = document.createElement("span");
  icon.className = "agent-icon";
  icon.setAttribute("aria-hidden", "true");
  icon.appendChild(makeGlyph(a.glyph));
  head.appendChild(icon);
  const meta = document.createElement("span");
  meta.className = "agent-meta";
  const name = document.createElement("span");
  name.className = "agent-name";
  name.textContent = a.displayName;
  const vendor = document.createElement("span");
  vendor.className = "agent-vendor";
  vendor.textContent = a.vendor;
  meta.appendChild(name);
  meta.appendChild(vendor);
  head.appendChild(meta);
  card.appendChild(head);

  const body = document.createElement("p");
  body.textContent = a.tagline;
  card.appendChild(body);

  card.addEventListener("click", () => void selectAgent(a.id, card));
  return card;
}

async function selectAgent(agent: string, card: HTMLButtonElement) {
  const all = agentsGrid.querySelectorAll<HTMLButtonElement>(".agent-card");
  for (const b of all) b.disabled = true;
  errAgents.textContent = "";
  try {
    const result = await view.rpc!.request.setAgent({ agent });
    if (!result.ok) throw new Error(result.error || "setAgent failed");
    selectedAgent = lastAgentList.find((a) => a.id === agent) ?? null;
    agentChosenByUser = true;
    renderConfigure();
    goStep("configure", { push: true });
  } catch (e) {
    errAgents.textContent = String(e);
    for (const b of all) b.disabled = false;
    card.focus();
  }
}

btnSkipAgents.addEventListener("click", async () => {
  btnSkipAgents.disabled = true;
  try {
    await view.rpc!.request.skipAgent({});
    selectedAgent = null;
    agentChosenByUser = true;
    goStep("rules", { push: true });
  } catch (e) {
    errAgents.textContent = String(e);
  } finally {
    btnSkipAgents.disabled = false;
  }
});

const configureHooksSection = el("configure-hooks-section");
const configureMcpSection = el("configure-mcp-section");
const configureHooksList = el("configure-hooks-list");
const configureMcpList = el("configure-mcp-list");
const configureInfo = el("configure-info");
const configureInfoTitle = el("configure-info-title");
const configureInfoText = el("configure-info-text");
const configurePendingEl = el("configure-pending");
const configureAnnounce = el("configure-announce");
const btnConfigureApply = el("btn-configure-apply") as HTMLButtonElement;
const btnConfigureApplyText = el("btn-configure-apply-text");
const btnConfigureSpinner = el("btn-configure-spinner");
const btnConfigureSkip = el("btn-configure-skip") as HTMLButtonElement;

type McpSpec = (typeof MCP_CATALOG)[number];
type McpToolGroup = McpSpec["toolGroups"][number];

function renderConfigure() {
  if (!selectedAgent) return;
  const agentId = selectedAgent.id;
  const hookIds = AGENT_HOOK_APPLICABILITY[agentId] ?? [];
  const mcpIds = AGENT_MCP_APPLICABILITY[agentId] ?? [];

  pendingHooks = {};
  for (const id of hookIds) pendingHooks[id] = true;
  pendingMcp = {};
  for (const id of mcpIds) pendingMcp[id] = { enabled: true, toolGroups: ["core"] };
  baselineHooks = { ...pendingHooks };
  baselineMcp = cloneMcp(pendingMcp);

  paintConfigure(hookIds, mcpIds);
  updatePendingBadge();

  void hydrateSavedToggles(agentId);
}

function paintConfigure(hookIds: string[], mcpIds: string[]) {
  if (hookIds.length > 0) {
    configureHooksList.innerHTML = "";
    for (const hookId of hookIds) {
      const spec = HOOK_CATALOG.find((h) => h.id === hookId);
      if (!spec) continue;
      configureHooksList.appendChild(
        makeToggleRow(
          spec.id,
          spec.label,
          spec.description,
          pendingHooks[hookId] ?? true,
          (val) => {
            pendingHooks[hookId] = val;
            updatePendingBadge();
          },
          { whyNeeded: spec.whyNeeded, impact: spec.impact, metric: spec.metric },
        ),
      );
    }
    configureHooksSection.hidden = false;
  } else {
    configureHooksSection.hidden = true;
  }

  if (mcpIds.length > 0) {
    configureMcpList.innerHTML = "";
    for (const serverId of mcpIds) {
      const spec = MCP_CATALOG.find((s) => s.id === serverId);
      if (!spec) continue;
      const state = pendingMcp[serverId] ?? { enabled: true, toolGroups: ["core"] };
      configureMcpList.appendChild(makeMcpRow(spec, state));
    }
    configureMcpSection.hidden = false;
  } else {
    configureMcpSection.hidden = true;
  }

  const hasToggles = hookIds.length > 0 || mcpIds.length > 0;
  if (!hasToggles && selectedAgent) {
    configureInfoTitle.textContent = `SigmaShake is ready for ${selectedAgent.displayName}`;
    configureInfoText.textContent = `${selectedAgent.tagline} There are no optional features to toggle for this agent. Rules you install (or the starter rules from Quick Setup) apply to it once installed.`;
    configureInfo.hidden = false;
  } else {
    configureInfo.hidden = true;
  }
}

async function hydrateSavedToggles(agentId: string) {
  try {
    const result = await withTimeout(view.rpc!.request.getAgentToggles({ agentId }), 4000);
    if (!result.ok || !result.resolved) return;
    if (currentStep() !== "configure" || selectedAgent?.id !== agentId) return;
    pendingHooks = hooksFromWire(result.resolved.hooks);
    pendingMcp = mcpFromWire(result.resolved.mcp);
    baselineHooks = { ...pendingHooks };
    baselineMcp = cloneMcp(pendingMcp);
    paintConfigure(AGENT_HOOK_APPLICABILITY[agentId] ?? [], AGENT_MCP_APPLICABILITY[agentId] ?? []);
    updatePendingBadge();
  } catch {
  }
}

function cloneMcp(
  src: Record<string, WizardMcpServerToggle>,
): Record<string, WizardMcpServerToggle> {
  return Object.fromEntries(
    Object.entries(src).map(([k, v]) => [k, { enabled: v.enabled, toolGroups: [...v.toolGroups] }]),
  );
}

function updatePendingBadge() {
  let count = 0;
  for (const [id, val] of Object.entries(pendingHooks)) {
    if ((baselineHooks[id] ?? true) !== val) count++;
  }
  for (const [id, s] of Object.entries(pendingMcp)) {
    const base = baselineMcp[id];
    if (!base) continue;
    if (base.enabled !== s.enabled) count++;
    else if ([...base.toolGroups].sort().join() !== [...s.toolGroups].sort().join()) count++;
  }
  if (count > 0) {
    configurePendingEl.textContent = `${count} change${count === 1 ? "" : "s"} pending — Save & continue to apply.`;
    configurePendingEl.hidden = false;
  } else {
    configurePendingEl.hidden = true;
  }
}

type ToggleRowDetails = {
  whyNeeded?: string;
  impact?: "required" | "recommended" | "optional";
  metric?: string;
};

function makeImpactPill(impact: "required" | "recommended" | "optional"): HTMLSpanElement {
  const pill = document.createElement("span");
  pill.className = `impact-pill impact-pill--${impact}`;
  pill.textContent =
    impact === "required" ? "Required" : impact === "recommended" ? "Recommended" : "Optional";
  return pill;
}

function makeToggleRow(
  id: string,
  label: string,
  desc: string,
  checked: boolean,
  onChange: (v: boolean) => void,
  details: ToggleRowDetails = {},
): HTMLDivElement {
  const row = document.createElement("div");
  row.className = "configure-row";
  const body = document.createElement("div");
  body.className = "configure-row-body";

  const labelRow = document.createElement("div");
  labelRow.className = "configure-row-label-row";
  const labelEl = document.createElement("span");
  labelEl.className = "configure-row-label";
  labelEl.textContent = label;
  labelRow.appendChild(labelEl);
  if (details.impact) labelRow.appendChild(makeImpactPill(details.impact));
  body.appendChild(labelRow);

  const descEl = document.createElement("p");
  descEl.className = "configure-row-desc";
  descEl.textContent = desc;
  body.appendChild(descEl);

  if (details.whyNeeded) {
    const why = document.createElement("p");
    why.className = "configure-row-why";
    const tag = document.createElement("span");
    tag.className = "configure-row-why-tag";
    tag.textContent = "Why SSG needs it";
    why.appendChild(tag);
    why.appendChild(document.createTextNode(details.whyNeeded));
    body.appendChild(why);
  }

  if (details.metric) {
    const metric = document.createElement("span");
    metric.className = "configure-row-metric";
    metric.textContent = details.metric;
    body.appendChild(metric);
  }

  const btn = document.createElement("button");
  btn.type = "button";
  btn.id = `toggle-${id}`;
  btn.className = "ss-toggle";
  btn.setAttribute("role", "switch");
  btn.setAttribute("aria-checked", String(checked));
  btn.setAttribute("aria-label", label);
  const thumb = document.createElement("span");
  thumb.className = "ss-toggle-thumb";
  thumb.setAttribute("aria-hidden", "true");
  btn.appendChild(thumb);
  btn.addEventListener("click", () => {
    const next = btn.getAttribute("aria-checked") !== "true";
    btn.setAttribute("aria-checked", String(next));
    onChange(next);
  });

  row.addEventListener("click", (e) => {
    if ((e.target as Element).closest(".ss-toggle")) return;
    btn.click();
  });
  row.style.cursor = "pointer";
  row.appendChild(body);
  row.appendChild(btn);
  return row;
}

function makeMcpRow(spec: McpSpec, state: WizardMcpServerToggle): HTMLDivElement {
  const row = document.createElement("div");
  row.className = "configure-row configure-mcp-row";
  const head = document.createElement("div");
  head.className = "configure-mcp-row-head";
  const body = document.createElement("div");
  body.className = "configure-row-body";

  const labelRow = document.createElement("div");
  labelRow.className = "configure-row-label-row";
  const labelEl = document.createElement("span");
  labelEl.className = "configure-row-label";
  labelEl.textContent = spec.label;
  labelRow.appendChild(labelEl);
  if (spec.impact) labelRow.appendChild(makeImpactPill(spec.impact));
  body.appendChild(labelRow);

  const descEl = document.createElement("p");
  descEl.className = "configure-row-desc";
  descEl.textContent =
    `Exposes ${spec.toolGroups.length} tool group${spec.toolGroups.length === 1 ? "" : "s"} ` +
    "to this agent over Model Context Protocol. The master switch on the right " +
    "disconnects the whole MCP server; the per-group toggles below let you keep " +
    "the connection but withhold individual tool families (e.g. enable Core only).";
  body.appendChild(descEl);

  if (spec.whyNeeded) {
    const why = document.createElement("p");
    why.className = "configure-row-why";
    const tag = document.createElement("span");
    tag.className = "configure-row-why-tag";
    tag.textContent = "Why SSG needs it";
    why.appendChild(tag);
    why.appendChild(document.createTextNode(spec.whyNeeded));
    body.appendChild(why);
  }

  if (spec.metric) {
    const metric = document.createElement("span");
    metric.className = "configure-row-metric";
    metric.textContent = spec.metric;
    body.appendChild(metric);
  }

  head.appendChild(body);

  const warningEl = document.createElement("p");
  warningEl.className = "configure-row-warning";
  warningEl.textContent = `Disconnecting removes ${spec.id} from this agent.`;
  warningEl.hidden = state.enabled;

  const groupsContainerId = `mcp-tools-${spec.id}`;
  const groupsContainer = document.createElement("div");
  groupsContainer.className = "tool-group-rows";
  groupsContainer.id = groupsContainerId;
  groupsContainer.hidden = !state.enabled;

  const btn = document.createElement("button");
  btn.type = "button";
  btn.id = `toggle-mcp-${spec.id}`;
  btn.className = `ss-toggle${!state.enabled ? " ss-toggle--danger" : ""}`;
  btn.setAttribute("role", "switch");
  btn.setAttribute("aria-checked", String(state.enabled));
  btn.setAttribute("aria-expanded", String(state.enabled));
  btn.setAttribute("aria-controls", groupsContainerId);
  btn.setAttribute("aria-label", spec.label);
  const thumb = document.createElement("span");
  thumb.className = "ss-toggle-thumb";
  thumb.setAttribute("aria-hidden", "true");
  btn.appendChild(thumb);
  btn.addEventListener("click", () => {
    const next = btn.getAttribute("aria-checked") !== "true";
    btn.setAttribute("aria-checked", String(next));
    btn.setAttribute("aria-expanded", String(next));
    if (!pendingMcp[spec.id]) pendingMcp[spec.id] = { enabled: true, toolGroups: ["core"] };
    pendingMcp[spec.id]!.enabled = next;
    groupsContainer.hidden = !next;
    warningEl.hidden = next;
    btn.classList.toggle("ss-toggle--danger", !next);
    updatePendingBadge();
  });
  head.appendChild(btn);
  row.appendChild(head);
  row.appendChild(warningEl);

  for (const group of spec.toolGroups) {
    groupsContainer.appendChild(makeToolGroupSubrow(spec, group, state));
  }
  row.appendChild(groupsContainer);
  return row;
}

function makeToolGroupSubrow(
  spec: McpSpec,
  group: McpToolGroup,
  state: WizardMcpServerToggle,
): HTMLDivElement {
  const row = document.createElement("div");
  row.className = "configure-row configure-mcp-subrow";

  const body = document.createElement("div");
  body.className = "configure-row-body";

  const labelEl = document.createElement("span");
  labelEl.className = "configure-row-label";
  labelEl.textContent = group.label;
  body.appendChild(labelEl);

  const descEl = document.createElement("p");
  descEl.className = "configure-row-desc";
  descEl.textContent = group.description;
  body.appendChild(descEl);

  const isActive = state.toolGroups.includes(group.id);
  const btn = document.createElement("button");
  btn.type = "button";
  btn.id = `toggle-mcp-${spec.id}-${group.id}`;
  btn.className = "ss-toggle";
  btn.setAttribute("role", "switch");
  btn.setAttribute("aria-checked", String(isActive));
  btn.setAttribute("aria-label", `${group.label} tools`);
  const thumb = document.createElement("span");
  thumb.className = "ss-toggle-thumb";
  thumb.setAttribute("aria-hidden", "true");
  btn.appendChild(thumb);

  btn.addEventListener("click", () => {
    if (!pendingMcp[spec.id]) pendingMcp[spec.id] = { enabled: true, toolGroups: ["core"] };
    const current = pendingMcp[spec.id]!.toolGroups;
    const wasOn = btn.getAttribute("aria-checked") === "true";
    if (wasOn) {
      const next = current.filter((g) => g !== group.id);
      if (next.length === 0) {
        row.classList.remove("configure-mcp-subrow--shake");
        void row.offsetWidth;
        row.classList.add("configure-mcp-subrow--shake");
        row.addEventListener(
          "animationend",
          () => row.classList.remove("configure-mcp-subrow--shake"),
          { once: true },
        );
        configureAnnounce.textContent = "At least one tool group must remain enabled.";
        return;
      }
      pendingMcp[spec.id]!.toolGroups = next;
      btn.setAttribute("aria-checked", "false");
    } else {
      current.push(group.id);
      btn.setAttribute("aria-checked", "true");
    }
    updatePendingBadge();
  });

  row.addEventListener("click", (e) => {
    if ((e.target as Element).closest(".ss-toggle")) return;
    btn.click();
  });
  row.style.cursor = "pointer";
  row.appendChild(body);
  row.appendChild(btn);
  return row;
}

btnConfigureApply.addEventListener("click", async () => {
  if (!selectedAgent) {
    goStep("rules", { push: true });
    return;
  }
  btnConfigureApply.disabled = true;
  btnConfigureApplyText.textContent = "Saving…";
  btnConfigureSpinner.hidden = false;
  configurePendingEl.hidden = true;
  configureAnnounce.textContent = "";
  let saveError: string | null = null;
  try {
    const result = await withTimeout(
      view.rpc!.request.setAgentToggles({
        agentId: selectedAgent.id,
        changes: { hooks: hooksToWire(pendingHooks), mcp: mcpToWire(pendingMcp) },
      }),
      4000,
    );
    if (result.ok) {
      baselineHooks = { ...pendingHooks };
      baselineMcp = cloneMcp(pendingMcp);
    } else {
      saveError = result.error ?? "";
    }
  } catch (e) {
    saveError = e instanceof Error ? e.message : String(e);
  } finally {
    btnConfigureApply.disabled = false;
    btnConfigureApplyText.textContent = "Save & continue";
    btnConfigureSpinner.hidden = true;
  }
  if (saveError !== null) {
    updatePendingBadge();
    configureAnnounce.textContent = `Couldn't save your choices${saveError ? ` (${saveError})` : ""}. Try again, or skip this step.`;
    return;
  }
  goStep("rules", { push: true });
});

btnConfigureSkip.addEventListener("click", () => {
  goStep("rules", { push: true });
});

const rulesList = el("rules-list");
const errRules = el("err-rules");
const rulesSearchInput = el("rules-search-input") as HTMLInputElement;
const rulesSelectedEl = el("rules-selected");
const btnRulesContinue = el("btn-rules-continue") as HTMLButtonElement;
const btnRulesContinueText = el("btn-rules-continue-text");
const btnRulesSkip = el("btn-rules-skip") as HTMLButtonElement;
const rulesCategoriesEl = el("rules-categories");

function renderCategoryChips() {
  while (rulesCategoriesEl.firstChild) rulesCategoriesEl.removeChild(rulesCategoriesEl.firstChild);

  const allChip = makeRuleCategoryChip("", "All", "✦", selectedCategoryFilter === "");
  rulesCategoriesEl.appendChild(allChip);

  for (const cat of RULE_CATEGORIES) {
    if (cat.id === "uncategorized") continue;
    const chip = makeRuleCategoryChip(
      cat.id,
      cat.title,
      cat.icon,
      selectedCategoryFilter === cat.id,
    );
    rulesCategoriesEl.appendChild(chip);
  }
}

function makeRuleCategoryChip(
  categoryId: string,
  label: string,
  icon: string,
  active: boolean,
): HTMLButtonElement {
  const btn = document.createElement("button");
  btn.type = "button";
  btn.className = active ? "rules-cat-chip is-active" : "rules-cat-chip";
  btn.setAttribute("data-cat", categoryId);
  btn.setAttribute("aria-pressed", String(active));
  btn.setAttribute("aria-label", categoryId ? `Filter by ${label}` : "Show all rulesets");

  const iconSpan = document.createElement("span");
  iconSpan.className = "rules-cat-chip-icon";
  iconSpan.setAttribute("aria-hidden", "true");
  iconSpan.textContent = icon;
  btn.appendChild(iconSpan);

  const labelSpan = document.createElement("span");
  labelSpan.className = "rules-cat-chip-label";
  labelSpan.textContent = label;
  btn.appendChild(labelSpan);

  btn.addEventListener("click", () => {
    if (selectedCategoryFilter === categoryId) return;
    selectedCategoryFilter = categoryId;
    rulesSearchInput.value = "";
    renderCategoryChips();
    applyRulesFilter();
    updateRulesChrome();
  });

  return btn;
}

function applyRulesFilter() {
  const query = rulesSearchInput.value.trim().toLowerCase();
  const catId = selectedCategoryFilter;

  if (!hubRulesetsLoaded) {
    void loadHubRulesets(query);
    return;
  }

  let list = hubRulesetsCache;

  if (catId && list.some((r) => Array.isArray(r.categories))) {
    list = list.filter(
      (r) =>
        Array.isArray(r.categories) &&
        r.categories.some((c) => c.id === catId && c.count > 0),
    );
  }

  if (query) {
    const catMeta = RULE_CATEGORIES.reduce<Record<string, (typeof RULE_CATEGORIES)[number]>>(
      (acc, c) => { acc[c.id] = c; return acc; },
      {},
    );
    list = list.filter((r) => {
      const haystack = [
        r.title,
        r.author,
        ...(r.technologies ?? []),
        ...(r.categories ?? []).flatMap((c) => {
          const meta = catMeta[c.id];
          return meta ? [meta.title, meta.description, meta.id] : [c.id];
        }),
      ]
        .join(" ")
        .toLowerCase();
      return haystack.includes(query);
    });
  }

  paintHubRulesets(list);
}

function enterRules() {
  if (!hubRulesetsLoaded) {
    renderCategoryChips();
    void loadHubRulesets("");
  } else {
    renderCategoryChips();
    applyRulesFilter();
  }
  updateRulesChrome();
}

async function loadHubRulesets(query: string) {
  showRulesLoading();
  errRules.textContent = "";
  try {
    const result = await withTimeout(view.rpc!.request.listHubRulesets({ query }), 12_000);
    if (!result.ok) {
      renderRulesMessage(
        result.error || "Couldn't reach the Hub. You can continue with no rules.",
        true,
      );
      return;
    }
    hubRulesetsLoaded = true;
    hubRulesetsCache = result.rulesets ?? [];
    applyRulesFilter();
  } catch {
    renderRulesMessage(
      "Couldn't reach the Hub right now. You can continue with no rules and add them later.",
      true,
    );
  }
}

function showRulesLoading() {
  while (rulesList.firstChild) rulesList.removeChild(rulesList.firstChild);
  const loading = document.createElement("div");
  loading.className = "preview-loading";
  loading.appendChild(makeDot());
  loading.appendChild(makeDot());
  loading.appendChild(makeDot());
  rulesList.appendChild(loading);
}

function renderRulesMessage(message: string, isError: boolean) {
  while (rulesList.firstChild) rulesList.removeChild(rulesList.firstChild);
  const p = document.createElement("p");
  p.className = isError ? "rules-error" : "rules-empty";
  p.textContent = message;
  rulesList.appendChild(p);
}

function paintHubRulesets(list: HubRulesetDto[]) {
  while (rulesList.firstChild) rulesList.removeChild(rulesList.firstChild);
  if (list.length === 0) {
    renderRulesMessage(
      "No extra rules matched. Continue without extra rules, or try another search.",
      false,
    );
    return;
  }
  for (const r of list) rulesList.appendChild(makeRulesetRow(r));
}

function makeRulesetRow(r: HubRulesetDto): HTMLDivElement {
  const row = document.createElement("div");
  row.className = "configure-row rules-row";
  row.setAttribute("data-ruleset", r.id);

  const body = document.createElement("div");
  body.className = "configure-row-body";
  const label = document.createElement("span");
  label.className = "configure-row-label";
  label.textContent = r.title;
  const desc = document.createElement("p");
  desc.className = "configure-row-desc";
  const techs = r.technologies.length > 0 ? ` · ${r.technologies.join(", ")}` : "";
  desc.textContent = `@${r.author} · ${r.ruleCount} rule${r.ruleCount === 1 ? "" : "s"}${techs}`;
  body.appendChild(label);
  body.appendChild(desc);

  const btn = document.createElement("button");
  btn.type = "button";
  btn.id = `ruleset-${r.id}`;
  btn.className = "ss-toggle";
  btn.setAttribute("role", "switch");
  btn.setAttribute("aria-checked", String(selectedRulesets.has(r.id)));
  btn.setAttribute("aria-label", `Add ${r.title}`);
  const thumb = document.createElement("span");
  thumb.className = "ss-toggle-thumb";
  thumb.setAttribute("aria-hidden", "true");
  btn.appendChild(thumb);

  const toggle = () => {
    const next = btn.getAttribute("aria-checked") !== "true";
    btn.setAttribute("aria-checked", String(next));
    if (next) selectedRulesets.add(r.id);
    else selectedRulesets.delete(r.id);
    updateRulesChrome();
  };
  btn.addEventListener("click", toggle);
  row.addEventListener("click", (e) => {
    if ((e.target as Element).closest(".ss-toggle")) return;
    toggle();
  });
  row.appendChild(body);
  row.appendChild(btn);
  return row;
}

function updateRulesChrome() {
  const n = selectedRulesets.size;
  btnRulesContinueText.textContent =
    n > 0
      ? `Continue with ${n} extra ruleset${n === 1 ? "" : "s"}`
      : "Continue without extra rules";
  btnRulesSkip.textContent =
    selectedCategoryFilter !== ""
      ? "Skip — no rules from this category"
      : "Skip — add rules later from the dashboard";
  if (n > 0) {
    rulesSelectedEl.textContent = `${n} ruleset${n === 1 ? "" : "s"} selected — installed right after setup.`;
    rulesSelectedEl.hidden = false;
  } else {
    rulesSelectedEl.hidden = true;
  }
}

rulesSearchInput.addEventListener("input", () => {
  if (hubSearchTimer) hubSearchTimer();
  hubSearchTimer = after(200, () => {
    if (hubRulesetsCache.length > 0) {
      applyRulesFilter();
    } else {
      hubRulesetsLoaded = false;
      void loadHubRulesets(rulesSearchInput.value.trim());
    }
  });
});

btnRulesContinue.addEventListener("click", () => {
  goStep("workspace", { push: true });
});
btnRulesSkip.addEventListener("click", () => {
  selectedRulesets.clear();
  selectedCategoryFilter = "";
  rulesSearchInput.value = "";
  updateRulesChrome();
  goStep("workspace", { push: true });
});

const workspacePathEl = el("workspace-path");
const btnPickFolder = el("btn-pick-folder") as HTMLButtonElement;
const errWorkspace = el("err-workspace");
const btnWorkspaceContinue = el("btn-workspace-continue") as HTMLButtonElement;
let workspaceResolved = false;

function setChosenDir(dir: string) {
  chosenDir = dir;
  workspacePathEl.textContent = dir;
  workspacePathEl.setAttribute("title", dir);
  btnPickFolder.textContent = "Change…";
  paintInstallFolder();
}

async function enterWorkspace() {
  if (workspaceResolved) return;
  try {
    const r = await withTimeout(view.rpc!.request.getDefaultProjectDir({}), 4000);
    homeDir = r.home;
    if (r.dir) {
      setChosenDir(r.dir);
    } else {
      chosenDir = "";
      workspacePathEl.textContent = "No folder chosen yet";
      workspacePathEl.removeAttribute("title");
      btnPickFolder.textContent = "Choose folder…";
      paintInstallFolder();
    }
    workspaceResolved = true;
  } catch {
    workspacePathEl.textContent = "Choose a folder to continue";
    workspacePathEl.removeAttribute("title");
    paintInstallFolder();
  }
}

async function pickFolder(button: HTMLButtonElement, errEl: HTMLElement) {
  button.disabled = true;
  errEl.textContent = "";
  try {
    const r = await view.rpc!.request.pickDirectory({ startDir: chosenDir || homeDir });
    if (r.ok && r.path) {
      setChosenDir(r.path);
      if (currentStep() === "install") renderInstallSummary();
    } else if (r.reason && r.reason !== "cancelled") {
      errEl.textContent = `Couldn't open the folder picker: ${r.reason}. Try again${chosenDir ? ", or keep the folder shown" : ""}.`;
    }
  } catch (e) {
    errEl.textContent = `${String(e)} Try again${chosenDir ? ", or keep the folder shown" : ""}.`;
  } finally {
    button.disabled = false;
  }
}

btnPickFolder.addEventListener("click", () => void pickFolder(btnPickFolder, errWorkspace));

btnWorkspaceContinue.addEventListener("click", () => {
  if (!chosenDir) {
    errWorkspace.textContent = "Pick a folder first.";
    return;
  }
  errWorkspace.textContent = "";
  goStep("install", { push: true });
});

const installTarget = el("install-target");
const installTargetFolder = el("install-target-folder");
const installTargetAgent = el("install-target-agent");
const installTargetRules = el("install-target-rules");
const btnChangeDir = el("btn-change-dir") as HTMLButtonElement;
const btnRecheckAgents = el("btn-recheck-agents") as HTMLButtonElement;
const btnCustomize = el("btn-customize") as HTMLButtonElement;
const agentsNote = el("agents-note");
const previewList = el("preview-list");
const previewRollbackText = el("preview-rollback-text");
const UNDO_INSTRUCTION =
  "Run ssg uninstall (add --keep-data to keep your rules and audit log).";
const errInstall = el("err-install");
const installProgress = el("install-progress");
const installSpinner = el("install-spinner");
const installStatus = el("install-status");
const installLogWrap = el("install-log-wrap") as HTMLDetailsElement;
const installLog = el("install-log");
const btnInstallNow = el("btn-install-now") as HTMLButtonElement;
const btnInstallText = el("btn-install-text");
const btnInstallSpinner = el("btn-install-spinner");
const tosCheckbox = el("tos-checkbox") as HTMLInputElement;
const devkitChoice = el("devkit-choice") as HTMLInputElement;
const devkitNote = el("devkit-note");
devkitChoice.addEventListener("change", () => {
  devkitSkip = !devkitChoice.checked;
  devkitSkipHonoredByHost = !devkitSkip;
  planFetchedFor = "";
  void fetchAndRenderPlan();
});
const selfProtectionList = el("self-protection-list");

function syncInstallGate() {
  btnInstallNow.disabled = !tosCheckbox.checked;
  btnInstallNow.setAttribute("aria-disabled", String(!tosCheckbox.checked));
}
tosCheckbox.addEventListener("change", syncInstallGate);

let planFetchedFor = "";
let selfProtectionRendered = false;

function isWindowsHost(): boolean {
  const ua = (navigator?.userAgent ?? "").toLowerCase();
  return ua.includes("windows") || ua.includes("win32") || ua.includes("win64");
}

function renderSelfProtectionToggle() {
  if (selfProtectionRendered) return;
  selfProtectionRendered = true;
  selfProtectionList.appendChild(
    makeToggleRow(
      "self-protection",
      "Protect SigmaShake from AI agents",
      `Blocks AI agents from uninstalling the ssg CLI or the SigmaShake Desktop app, or wiping ${
        isWindowsHost() ? String.raw`%USERPROFILE%\.sigmashake` : "~/.sigmashake"
      }. You can still uninstall yourself any time. Recommended.`,
      selfProtection,
      (v) => {
        selfProtection = v;
        planFetchedFor = "";
        void fetchAndRenderPlan();
      },
      { impact: "recommended" },
    ),
  );
  selfProtectionList.appendChild(
    makeToggleRow(
      "start-at-login",
      "Start SigmaShake at login",
      "Launches SigmaShake Desktop (which supervises the ssg daemon) when you sign in, so the dashboard and daemon are already running before your agent starts.",
      startAtLogin,
      (v) => {
        startAtLogin = v;
      },
      { impact: "optional" },
    ),
  );
  if (isWindowsHost()) {
    selfProtectionList.appendChild(
      makeToggleRow(
        "create-shortcut",
        "Keep the Desktop shortcut",
        "The Windows installer drops a SigmaShake Desktop icon on your Desktop. Turn this off to remove it after install — the Start Menu entry stays either way.",
        createShortcut,
        (v) => {
          createShortcut = v;
        },
        { impact: "optional" },
      ),
    );
  }
}

function paintInstallFolder() {
  installTargetFolder.textContent = chosenDir || "No folder chosen yet";
  btnChangeDir.textContent = chosenDir ? "Change" : "Choose folder…";
}

let detectedAgentNames: string[] = [];
let agentsProblem = "";

function paintInstallAgent() {
  if (selectedAgent) {
    installTargetAgent.textContent = `${selectedAgent.displayName} · ${selectedAgent.vendor}`;
  } else if (detectedAgentNames.length > 0) {
    installTargetAgent.textContent = detectedAgentNames.join(", ");
  } else {
    installTargetAgent.textContent = "Auto-detect installed agents";
  }
  agentsNote.textContent = agentsProblem;
  agentsNote.hidden = agentsProblem === "";
  btnRecheckAgents.hidden = agentsProblem === "";
}

function paintInstallRules() {
  installTargetRules.textContent = installIncludesStarterRules()
    ? "Recommended starter baseline"
    : `${selectedRulesets.size} from the Hub: ${[...selectedRulesets].join(", ")} (instead of the starter baseline)`;
}

async function detectAgents(): Promise<void> {
  agentsProblem = "";
  try {
    const list = await fetchAgents();
    const detected = list.filter((a) => a.detected);
    detectedAgentNames = detected.map((a) => a.displayName);
    if (agentChosenByUser) return;
    if (detected.length === 0) {
      selectedAgent = null;
      agentsProblem =
        "No AI coding agent was found on this computer. Install one, for example Claude Code, then press Check again. You can also press Install now: SigmaShake wires an agent when you add one (run ssg init).";
    } else if (detected.length === 1) {
      const only = detected[0]!;
      try {
        const set = await view.rpc!.request.setAgent({ agent: only.id });
        if (!set.ok) throw new Error(set.error || "setAgent failed");
        selectedAgent = only;
      } catch (e) {
        selectedAgent = null;
        agentsProblem = `Couldn't save ${only.displayName} as your agent (${e instanceof Error ? e.message : String(e)}). SigmaShake detects it during Install. Press Check again to retry.`;
      }
    } else {
      selectedAgent = null;
    }
  } catch (e) {
    detectedAgentNames = [];
    agentsProblem = `Couldn't check for AI coding agents (${e instanceof Error ? e.message : String(e)}). SigmaShake detects them during Install. Press Check again to retry, or Customize to pick one.`;
  }
}

function renderInstallSummary() {
  paintInstallSummaryRows();
  if (!chosenDir) {
    planFetchedFor = "";
    showPreviewMessage(
      "Choose a folder to see what changes on your machine. Press Choose folder above.",
    );
    return;
  }
  const key = `${chosenDir}::${selectedAgent?.id ?? "auto"}::sp${selfProtection}::starter${installIncludesStarterRules()}::dk${devkitSkip}`;
  if (planFetchedFor !== key) {
    planFetchedFor = key;
    void fetchAndRenderPlan();
  }
}

function paintInstallSummaryRows() {
  paintInstallFolder();
  paintInstallAgent();
  paintInstallRules();
  installTarget.hidden = false;
  renderSelfProtectionToggle();
}

function enterInstall() {
  installProgress.hidden = true;
  errInstall.textContent = "";
  tosCheckbox.checked = false;
  btnInstallNow.disabled = true;
  btnInstallNow.setAttribute("aria-disabled", "true");
  renderInstallSummary();
}

let cachedEquivalentCommand: string | null = null;

function installIncludesStarterRules(): boolean {
  return selectedRulesets.size === 0;
}

btnChangeDir.addEventListener("click", () => void pickFolder(btnChangeDir, errInstall));
btnRecheckAgents.addEventListener("click", async () => {
  btnRecheckAgents.disabled = true;
  agentsLoaded = false;
  try {
    await detectAgents();
    renderInstallSummary();
  } finally {
    btnRecheckAgents.disabled = false;
  }
});
btnCustomize.addEventListener("click", () => {
  customizing = true;
  goStep("agents", { push: true });
});

async function fetchAndRenderPlan() {
  showPreviewLoading();
  errInstall.textContent = "";
  try {
    const resp = await withTimeout(
      view.rpc!.request.getInitPlan({
        projectDir: chosenDir || undefined,
        client: selectedAgent?.id,
        noSmart: true,
        noRules: !installIncludesStarterRules(),
        selfProtection,
        noDevkit: devkitSkip ? true : undefined,
      }),
      15_000,
    );
    devkitSkipHonoredByHost = devkitSkipHonored(devkitSkip, resp.equivalentCommand);
    if (!resp.ok || !resp.plan) {
      renderPreviewError(resp.error ?? "Failed to compute install plan.", resp.equivalentCommand);
      return;
    }
    cachedEquivalentCommand = resp.equivalentCommand ?? null;
    renderPlan(resp.plan);
  } catch (e) {
    renderPreviewError(e instanceof Error ? e.message : String(e), undefined);
  }
}

function showPreviewLoading() {
  while (previewList.firstChild) previewList.removeChild(previewList.firstChild);
  const loading = document.createElement("div");
  loading.className = "preview-loading";
  loading.appendChild(makeDot());
  loading.appendChild(makeDot());
  loading.appendChild(makeDot());
  previewList.appendChild(loading);
}
function showPreviewMessage(message: string) {
  while (previewList.firstChild) previewList.removeChild(previewList.firstChild);
  const p = document.createElement("p");
  p.className = "preview-detail";
  p.textContent = message;
  previewList.appendChild(p);
}
function makeDot(): HTMLSpanElement {
  const d = document.createElement("span");
  d.className = "dot";
  return d;
}

function renderPreviewError(message: string, equivalentCommand?: string) {
  while (previewList.firstChild) previewList.removeChild(previewList.firstChild);
  const wrap = document.createElement("div");
  wrap.className = "preview-item preview-item--error";
  const body = document.createElement("div");
  body.className = "preview-body";
  const summary = document.createElement("p");
  summary.className = "preview-summary";
  summary.textContent = "Couldn't compute what will change.";
  body.appendChild(summary);
  const detail = document.createElement("p");
  detail.className = "preview-detail";
  detail.textContent = message;
  body.appendChild(detail);
  if (equivalentCommand) {
    const revert = document.createElement("p");
    revert.className = "preview-revert";
    revert.textContent = `Tried to run: ${equivalentCommand}`;
    body.appendChild(revert);
  }
  wrap.appendChild(body);
  previewList.appendChild(wrap);
}

function renderPlan(plan: WizardInitPlan) {
  while (previewList.firstChild) previewList.removeChild(previewList.firstChild);
  const header = document.createElement("div");
  header.className = "preview-header";
  const cwd = document.createElement("p");
  cwd.className = "preview-cwd";
  cwd.textContent = `working directory: ${plan.cwd}`;
  header.appendChild(cwd);
  if (cachedEquivalentCommand) {
    const det = document.createElement("details");
    det.className = "preview-equivalent";
    const sum = document.createElement("summary");
    sum.textContent = "Show the exact CLI command we're running for this preview";
    det.appendChild(sum);
    const cmd = document.createElement("code");
    cmd.className = "preview-cmd";
    cmd.textContent = cachedEquivalentCommand;
    det.appendChild(cmd);
    header.appendChild(det);
  }
  previewList.appendChild(header);

  for (const file of plan.files) previewList.appendChild(makePlanFileRow(file));
  for (const adapter of plan.adapters) previewList.appendChild(makePlanAdapterRow(adapter));

  if (plan.autostart.enabled) {
    const row = document.createElement("div");
    row.className = "preview-item";
    const tag = document.createElement("span");
    tag.className = "preview-tag preview-tag--system";
    tag.textContent = "system";
    row.appendChild(tag);
    const body = document.createElement("div");
    body.className = "preview-body";
    const path = document.createElement("code");
    path.className = "preview-path";
    path.textContent = `Daemon auto-start (${plan.autostart.platform})`;
    body.appendChild(path);
    const summary = document.createElement("p");
    summary.className = "preview-summary";
    summary.textContent =
      "Register ssg daemon to launch on login so the dashboard is always available.";
    body.appendChild(summary);
    const revert = document.createElement("p");
    revert.className = "preview-revert";
    revert.textContent = `Revert: ${plan.autostart.revert}`;
    body.appendChild(revert);
    row.appendChild(body);
    previewList.appendChild(row);
  }

  previewRollbackText.textContent = UNDO_INSTRUCTION;
  paintDevkitNote(plan);
}

function paintDevkitNote(plan?: WizardInitPlan) {
  const lines = devkitPlanLines(plan?.devkit);
  if (!devkitSkipHonoredByHost) {
    lines.push(
      `This version of Desktop cannot skip the developer services. Run ${manualInitCommand(true)} in a terminal, or turn them back on.`,
    );
  }
  devkitNote.textContent = lines.join(" ");
}

function makePlanFileRow(file: WizardPlanFileOp): HTMLDivElement {
  const row = document.createElement("div");
  row.className = "preview-item";
  const tag = document.createElement("span");
  tag.className = `preview-tag preview-tag--${file.kind}`;
  tag.textContent = file.kind;
  row.appendChild(tag);
  const body = document.createElement("div");
  body.className = "preview-body";
  const path = document.createElement("code");
  path.className = "preview-path";
  path.textContent = file.path;
  body.appendChild(path);
  const summary = document.createElement("p");
  summary.className = "preview-summary";
  summary.textContent = file.summary;
  body.appendChild(summary);
  const detail = document.createElement("p");
  detail.className = "preview-detail";
  detail.textContent = file.detail;
  body.appendChild(detail);
  if (file.predictedDiff && !file.predictedDiff.unchanged) {
    body.appendChild(makeDiffBlock(file.predictedDiff));
  }
  const revert = document.createElement("p");
  revert.className = "preview-revert";
  revert.textContent = `Revert: ${file.revert}`;
  body.appendChild(revert);
  row.appendChild(body);
  return row;
}

function makePlanAdapterRow(adapter: WizardPlanAdapterOp): HTMLDivElement {
  const row = document.createElement("div");
  row.className = "preview-item";
  const tag = document.createElement("span");
  tag.className = "preview-tag preview-tag--adapter";
  tag.textContent = "adapter";
  row.appendChild(tag);
  const body = document.createElement("div");
  body.className = "preview-body";
  const path = document.createElement("code");
  path.className = "preview-path";
  path.textContent = adapter.name;
  body.appendChild(path);
  const summary = document.createElement("p");
  summary.className = "preview-summary";
  summary.textContent = adapter.summary;
  body.appendChild(summary);
  if (adapter.touchedPaths && adapter.touchedPaths.length > 0) {
    const list = document.createElement("ul");
    list.className = "preview-adapter-touches";
    for (const t of adapter.touchedPaths) {
      const li = document.createElement("li");
      const badge = document.createElement("span");
      badge.className = `preview-tag preview-tag--${t.kind}`;
      badge.textContent = t.kind === "create" ? "new" : "edit";
      li.appendChild(badge);
      const code = document.createElement("code");
      code.className = "preview-path-inline";
      code.textContent = t.path;
      li.appendChild(code);
      if (t.existed) {
        const note = document.createElement("span");
        note.className = "preview-detail-inline";
        note.textContent = "  (merged into existing file)";
        li.appendChild(note);
      }
      list.appendChild(li);
    }
    body.appendChild(list);
  }
  const revert = document.createElement("p");
  revert.className = "preview-revert";
  revert.textContent = `Revert: ${adapter.revert}`;
  body.appendChild(revert);
  row.appendChild(body);
  return row;
}

function makeDiffBlock(diff: WizardFileDiff): HTMLDetailsElement {
  const wrap = document.createElement("details");
  wrap.className = "preview-diff";
  if (diff.hunks.length > 0 && diff.hunks.length <= 8) wrap.setAttribute("open", "");
  const sum = document.createElement("summary");
  sum.className = "preview-diff-summary";
  if (diff.kind === "create") {
    sum.textContent = `Show the ${diff.added} line${diff.added === 1 ? "" : "s"} that will be written`;
  } else if (diff.kind === "delete") {
    sum.textContent = `Show the ${diff.removed} line${diff.removed === 1 ? "" : "s"} that will be removed`;
  } else {
    sum.textContent = `Show the change (+${diff.added} / -${diff.removed} lines)`;
  }
  wrap.appendChild(sum);
  const condensed = condenseHunks(diff.hunks, 2);
  const pre = document.createElement("pre");
  pre.className = "preview-diff-body";
  for (const h of condensed) {
    const line = document.createElement("span");
    line.className = `preview-diff-line preview-diff-line--${h.kind}`;
    const prefix = h.kind === "add" ? "+ " : h.kind === "remove" ? "- " : "  ";
    line.textContent = `${prefix}${h.text}\n`;
    pre.appendChild(line);
  }
  wrap.appendChild(pre);
  return wrap;
}

function condenseHunks(hunks: WizardFileDiff["hunks"], padding: number): WizardFileDiff["hunks"] {
  if (hunks.length === 0) return hunks;
  const out: WizardFileDiff["hunks"] = [];
  let run: WizardFileDiff["hunks"] = [];
  const flush = () => {
    if (run.length === 0) return;
    if (run.length <= padding * 2 + 1) {
      out.push(...run);
    } else {
      out.push(...run.slice(0, padding));
      const skipped = run.length - padding * 2;
      out.push({
        kind: "context",
        text: `… (${skipped} unchanged line${skipped === 1 ? "" : "s"} omitted)`,
        lineNumber: 0,
      });
      out.push(...run.slice(-padding));
    }
    run = [];
  };
  for (const h of hunks) {
    if (h.kind === "context") run.push(h);
    else {
      flush();
      out.push(h);
    }
  }
  flush();
  return out;
}

const TOS_REQUIRED_MESSAGE =
  "The Apache-2.0 terms must be accepted before installing. Tick the checkbox and try again.";

function plural(count: number): string {
  return count === 1 ? "" : "s";
}

function beginInstallUi(): void {
  btnInstallNow.disabled = true;
  btnInstallNow.setAttribute("aria-disabled", "true");
  btnInstallText.textContent = "Installing…";
  btnInstallSpinner.hidden = false;
  errInstall.textContent = "";
  installProgress.hidden = false;
  installSpinner.hidden = false;
  installStatus.textContent = "Writing files and wiring up your agent…";
  installLogWrap.hidden = true;
}

function requestInstall() {
  return view.rpc!.request.runInstall({
    projectDir: chosenDir,
    client: selectedAgent?.id,
    noSmart: true,
    noRules: !installIncludesStarterRules(),
    selfProtection,
    noDevkit: devkitSkip ? true : undefined,
    hubRulesets: [...selectedRulesets],
    createShortcut,
    startAtLogin,
    acceptTerms: tosCheckbox.checked,
  });
}

function hubSummary(installed: string[], failed: string[]): string {
  if (failed.length > 0) {
    return installed.length > 0
      ? `Installed with ${installed.length} ruleset${plural(installed.length)}. Couldn't add: ${failed.join(", ")}.`
      : `Installed. Couldn't add ${failed.length} ruleset${plural(failed.length)}: ${failed.join(", ")}. Add them later from the Hub.`;
  }
  if (installed.length > 0) {
    return `Installed successfully with ${installed.length} ruleset${plural(installed.length)}.`;
  }
  return "Installed successfully.";
}

type InstallResult = Awaited<ReturnType<typeof requestInstall>>;

function showInstallSuccess(result: InstallResult): void {
  installSpinner.hidden = true;
  const devkit = devkitOutcomeFromLog(result.log ?? "");
  installStatus.textContent =
    hubSummary(result.hubInstalled ?? [], result.hubFailed ?? []) +
    (devkit ? ` Developer services: ${devkit.text}.` : "");
}

async function persistInstallComplete(): Promise<void> {
  try {
    await view.rpc!.request.markComplete({});
  } catch {
  }
}

function showInstallFailure(e: unknown): void {
  const rawError = e instanceof Error ? e.message : String(e);
  const loweredError = rawError.toLowerCase();
  const isTermsGateError = loweredError.includes("apache-2.0 terms not accepted");
  installSpinner.hidden = true;
  installStatus.textContent = isTermsGateError
    ? TOS_REQUIRED_MESSAGE
    : "Install failed.";
  errInstall.textContent = isTermsGateError
    ? TOS_REQUIRED_MESSAGE
    : `${rawError} Press Install to try again. If it fails again, open the install log below, or run ssg probe onboard in a terminal for the next step.`;
  installLog.textContent =
    installLog.textContent.length > 0
      ? `${installLog.textContent}\n${rawError}`
      : rawError;
  installLogWrap.hidden = false;
}

function endInstallUi(): void {
  syncInstallGate();
  btnInstallText.textContent = "Install now";
  btnInstallSpinner.hidden = true;
}

const FOLDER_REQUIRED_MESSAGE =
  "Choose a folder first. Press Choose folder, pick the project or folder that SigmaShake should govern, then press Install.";

async function runInstallFlow(): Promise<void> {
  if (!tosCheckbox.checked) {
    errInstall.textContent = TOS_REQUIRED_MESSAGE;
    return;
  }
  await dirReady;
  if (!chosenDir) {
    await enterWorkspace();
    if (chosenDir) renderInstallSummary();
  }
  if (!chosenDir) {
    errInstall.textContent = FOLDER_REQUIRED_MESSAGE;
    btnChangeDir.focus();
    return;
  }
  if (!devkitSkipHonoredByHost) {
    errInstall.textContent = `This version of Desktop cannot skip the developer services. Run ${manualInitCommand(true)} in a terminal, or turn them back on.`;
    return;
  }
  beginInstallUi();
  try {
    await recordDefaultProfile().catch((e) => {
      throw new Error(
        `Couldn't save your setup choice (${e instanceof Error ? e.message : String(e)}).`,
      );
    });
    const result = await requestInstall();
    if (result.log) {
      installLog.textContent = result.log;
      installLogWrap.hidden = false;
    }
    if (!result.ok) {
      throw new Error(result.error || "Install failed.");
    }
    showInstallSuccess(result);
    await persistInstallComplete();
    goStep("done", { push: true });
  } catch (e) {
    showInstallFailure(e);
  } finally {
    endInstallUi();
  }
}

btnInstallNow.addEventListener("click", () => runInstallFlow());

const doneSub = el("done-sub");
const errDone = el("err-done");
let doneHandled = false;

function paintDoneSummary() {
  const wrap = document.getElementById("done-summary");
  if (!wrap) return;
  if (!selectedAgent) {
    wrap.setAttribute("hidden", "");
    return;
  }
  const nameEl = document.getElementById("done-summary-name");
  const vendorEl = document.getElementById("done-summary-vendor");
  const iconEl = document.getElementById("done-summary-icon");
  if (nameEl) nameEl.textContent = selectedAgent.displayName;
  if (vendorEl) vendorEl.textContent = selectedAgent.vendor;
  if (iconEl) {
    while (iconEl.firstChild) iconEl.removeChild(iconEl.firstChild);
    iconEl.appendChild(makeGlyph(selectedAgent.glyph));
  }
  wrap.style.setProperty("--agent-accent", selectedAgent.accent);
  wrap.removeAttribute("hidden");
}

const btnOpenDashboard = el("btn-open-dashboard") as HTMLButtonElement | null;
const btnOpenSimulator = el("btn-open-simulator") as HTMLButtonElement | null;

async function autoContinue(): Promise<void> {
  if (doneHandled || currentStep() !== "done") return;
  doneHandled = true;
  try {
    const result = await view.rpc!.request.finishWizard({});
    if (!result.ok) throw new Error("the host did not open the dashboard");
  } catch (e) {
    doneHandled = false;
    doneSub.textContent = "Setup is finished.";
    errDone.textContent = `Couldn't open the dashboard on its own (${e instanceof Error ? e.message : String(e)}). Press Open dashboard to continue.`;
    btnOpenDashboard?.focus();
  }
}

function enterDone() {
  paintDoneSummary();
  errDone.textContent = "";
  doneSub.textContent = "Setup is finished. Opening your dashboard…";
  doneHandled = false;
  after(AUTO_CONTINUE_MS, () => void autoContinue());
}

if (btnOpenDashboard) {
  btnOpenDashboard.addEventListener("click", async () => {
    doneHandled = true;
    try {
      await view.rpc!.request.finishWizard({});
    } catch {
      window.close();
    }
  });
}

if (btnOpenSimulator) {
  btnOpenSimulator.addEventListener("click", async () => {
    doneHandled = true;
    try {
      await view.rpc!.request.finishWizardToPath({ path: "/try" });
    } catch {
      try {
        await view.rpc!.request.finishWizard({});
      } catch {
        window.close();
      }
    }
  });
}

let dirReady: Promise<void> = Promise.resolve();

async function bootstrapGetStarted(): Promise<void> {
  dirReady = enterWorkspace();
  const agentsReady = detectAgents().then(() => {
    if (currentStep() === "install") paintInstallSummaryRows();
  });
  await Promise.all([dirReady, agentsReady]);
  if (currentStep() === "install") renderInstallSummary();
  await recordDefaultProfile().catch(() => {});
}

updateChrome("install");
syncInstallGate();
paintInstallSummaryRows();
void bootstrapGetStarted();
