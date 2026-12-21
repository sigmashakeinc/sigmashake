import { useRef } from "react";
import { ClickSpark } from "./bits";
import type {
	AgentTogglesCatalog,
	HookSpec,
	McpSpec,
	McpToolGroup,
} from "../data/agentMeta";
import { type ToggleScope, useAgentToggles } from "../hooks/useAgentToggles";
import { roleLimit } from "../lib/whoami";
import { Button } from "./ui/button";
import { ListGroup, ListRow } from "./ui/card";
import { Eyebrow } from "./ui/section-header";
import { Toggle } from "./ui/toggle";

interface AgentTogglesProps {
	agentId: string;
	projectDir: string;
	onApplied?: (ok: boolean) => void;
}

const MIN_GROUP_MESSAGE = "At least one tool group must remain enabled.";

function announceMinGroup(el: HTMLSpanElement | null) {
	if (!el) return;
	el.textContent = "";
	requestAnimationFrame(() => {
		if (el) {
			el.textContent = MIN_GROUP_MESSAGE;
		}
	});
}

function shakeChip(id: string) {
	const chip = document.getElementById(`chip-${id}`);
	if (!chip) return;
	chip.classList.remove("chip--shake-deny");
	void (chip as HTMLElement).offsetWidth;
	chip.classList.add("chip--shake-deny");
	chip.addEventListener(
		"animationend",
		() => chip.classList.remove("chip--shake-deny"),
		{ once: true },
	);
}

function chipTitle(label: string, active: boolean) {
	return `${label} tool group is ${active ? "enabled" : "disabled"} — click to ${active ? "disable" : "enable"}.`;
}

function ToolGroupChip({
	group,
	active,
	disabled,
	onToggle,
}: {
	group: McpToolGroup;
	active: boolean;
	disabled: boolean;
	onToggle: (id: string) => void;
}) {
	return (
		<Button
			id={`chip-${group.id}`}
			type="button"
			variant={active ? "primary" : "outline"}
			size="sm"
			disabled={disabled}
			aria-pressed={active}
			onClick={() => onToggle(group.id)}
			title={chipTitle(group.label, active)}
		>
			{group.label}
		</Button>
	);
}

function ToolGroupChips({
	groups,
	selected,
	onChange,
	disabled,
}: {
	groups: McpToolGroup[];
	selected: string[];
	onChange: (groups: string[]) => void;
	disabled: boolean;
}) {
	const announceRef = useRef<HTMLSpanElement>(null);

	function toggle(id: string) {
		if (!selected.includes(id)) {
			onChange([...selected, id]);
			return;
		}
		const next = selected.filter((g) => g !== id);
		if (next.length > 0) {
			onChange(next);
			return;
		}
		announceMinGroup(announceRef.current);
		shakeChip(id);
	}

	return (
		<div className="flex flex-wrap gap-1.5 mt-1.5">
			{groups.map((g) => (
				<ToolGroupChip
					key={g.id}
					group={g}
					active={selected.includes(g.id)}
					disabled={disabled}
					onToggle={toggle}
				/>
			))}
			<span
				ref={announceRef}
				className="sr-only"
				aria-live="polite"
				aria-atomic="true"
			/>
		</div>
	);
}

function SkeletonRows() {
	return (
		<div className="flex flex-col gap-0.5 mb-4">
			{[0, 1, 2, 3].map((i) => (
				<div key={i} className="shimmer agent-toggles-skeleton-row" />
			))}
		</div>
	);
}

type McpState = { enabled: boolean; toolGroups: string[] };

const DEFAULT_MCP_STATE: McpState = { enabled: true, toolGroups: ["core"] };

const SCOPE_TITLES = {
	project:
		"Save toggles to .sigmashake/agent-toggles.json in this project only.",
	global:
		"Save toggles to ~/.sigmashake/agent-toggles.json, applying to all projects.",
} as const;

const SCOPE_LABELS = { project: "This project", global: "Global" } as const;

function ScopeSelector({
	scope,
	setScope,
}: {
	scope: ToggleScope;
	setScope: (s: ToggleScope) => void;
}) {
	return (
		<div>
			<Eyebrow className="mb-2">
				Scope
			</Eyebrow>
			<div className="ss-segmented" role="tablist" aria-label="Toggle scope">
				{(["project", "global"] as const).map((s) => (
					<button
						key={s}
						type="button"
						role="tab"
						aria-selected={scope === s}
						className="ss-segmented-item"
						title={SCOPE_TITLES[s]}
						onClick={() => setScope(s)}
					>
						{SCOPE_LABELS[s]}
					</button>
				))}
			</div>
			<p className="text-[11px] text-[var(--ds-text-muted)] mt-1.5">
				{scope === "project"
					? "Saves to .sigmashake/agent-toggles.json in this project."
					: "Saves to ~/.sigmashake/agent-toggles.json (applies to all projects)."}
			</p>
		</div>
	);
}

function HooksSection({
	hooks,
	states,
	saving,
	setHook,
}: {
	hooks: HookSpec[];
	states: Record<string, boolean>;
	saving: boolean;
	setHook: (id: string, value: boolean) => void;
}) {
	return (
		<div>
			<Eyebrow className="mb-2">
					Agent lifecycle hooks
			</Eyebrow>
			<ListGroup>
				{hooks.map((hook) => {
					const enabled = states[hook.id] ?? true;
					return (
						<ListRow
							key={hook.id}
							interactive
							onClick={() => setHook(hook.id, !enabled)}
						>
							<div className="flex-1 min-w-0">
								<span className="block text-[12.5px] font-medium text-[var(--ds-text-primary)] mb-0.5">
									{hook.label}
								</span>
								<p className="text-[11px] text-[var(--ds-text-muted)] m-0">
									{hook.description}
								</p>
							</div>
							<Toggle
								checked={enabled}
								onChange={(v) => setHook(hook.id, v)}
								disabled={saving}
								label={hook.label}
								size="sm"
							/>
						</ListRow>
					);
				})}
			</ListGroup>
		</div>
	);
}

function McpServerRow({
	server,
	serverState,
	saving,
	setMcpEnabled,
	setMcpToolGroups,
}: {
	server: McpSpec;
	serverState: McpState;
	saving: boolean;
	setMcpEnabled: (id: string, enabled: boolean) => void;
	setMcpToolGroups: (id: string, groups: string[]) => void;
}) {
	const mcpOff = !serverState.enabled;
	return (
		<ListRow className="block py-2.5">
			<div className="flex items-start gap-3">
				<div className="flex-1 min-w-0">
					<span className="block text-[12.5px] font-medium text-[var(--ds-text-primary)] mb-0.5">
						{server.label}
					</span>
				</div>
				<Toggle
					checked={serverState.enabled}
					onChange={(v) => setMcpEnabled(server.id, v)}
					disabled={saving}
					label={server.label}
					size="sm"
					tone={mcpOff ? "danger" : "brand"}
				/>
			</div>
			{mcpOff && (
				<p className="m-0 mt-1 text-[11px] leading-snug text-[var(--ds-text-primary)] border-l-2 border-l-[var(--ds-color-danger)] pl-2">
					Disconnecting will remove {server.id} from this agent.
					Hooks remain unchanged.
				</p>
			)}
			{serverState.enabled && (
				<div className="mt-2">
					<p className="text-[11px] text-[var(--ds-text-muted)] mb-0.5">
						Tool groups
					</p>
					<ToolGroupChips
						groups={server.toolGroups}
						selected={serverState.toolGroups}
						onChange={(groups) => setMcpToolGroups(server.id, groups)}
						disabled={saving}
					/>
				</div>
			)}
		</ListRow>
	);
}

function McpSection({
	servers,
	states,
	saving,
	setMcpEnabled,
	setMcpToolGroups,
}: {
	servers: McpSpec[];
	states: Record<string, McpState>;
	saving: boolean;
	setMcpEnabled: (id: string, enabled: boolean) => void;
	setMcpToolGroups: (id: string, groups: string[]) => void;
}) {
	return (
		<div>
			<Eyebrow className="mb-2">
				MCP servers
			</Eyebrow>
			<ListGroup>
				{servers.map((server) => (
					<McpServerRow
						key={server.id}
						server={server}
						serverState={states[server.id] ?? DEFAULT_MCP_STATE}
						saving={saving}
						setMcpEnabled={setMcpEnabled}
						setMcpToolGroups={setMcpToolGroups}
					/>
				))}
			</ListGroup>
		</div>
	);
}

function SaveErrorBlock({
	message,
	onRetry,
}: {
	message: string;
	onRetry: () => void;
}) {
	return (
		<div className="flex flex-col gap-2">
			<p className="text-[11px] text-[var(--ds-text-primary)] border-l-2 border-l-[var(--ds-decision-block)] pl-2 font-sans m-0">
				{message}
			</p>
			<Button
				type="button"
				variant="ghost"
				size="sm"
				title="Retry saving and installing the agent toggle configuration."
				onClick={onRetry}
			>
				Retry
			</Button>
		</div>
	);
}

function applyTitle(projectDir: string, hasChanges: boolean) {
	if (!projectDir.trim()) return "Pick a project directory above before applying.";
	if (!hasChanges) return "No changes to apply.";
	return "Save toggle choices and re-run ssg init to update config files.";
}

function ApplyRow({
	projectDir,
	hasChanges,
	saving,
	locked,
	onApply,
}: {
	projectDir: string;
	hasChanges: boolean;
	saving: boolean;
	locked: boolean;
	onApply: () => void;
}) {
	return (
		<div className="flex items-center gap-2">
			<span className="inline-block shrink-0">
				<ClickSpark sparkColor="var(--ss-brand)">
					<Button
						type="button"
						variant="primary"
						disabled={saving || locked || !hasChanges || !projectDir.trim()}
						onClick={onApply}
						title={roleLimit("config_admin", applyTitle(projectDir, hasChanges))}
						aria-busy={saving ? "true" : undefined}
					>
						{saving ? "Applying…" : "Apply"}
					</Button>
				</ClickSpark>
			</span>
			{!hasChanges && !saving && (
				<span className="text-[11px] text-[var(--ds-text-muted)]">
					no changes
				</span>
			)}
		</div>
	);
}

function mcpPending(st: McpState) {
	return !st.enabled || st.toolGroups.join() !== "core";
}

function countPending(
	hooks: HookSpec[],
	hookStates: Record<string, boolean>,
	servers: McpSpec[],
	mcpStates: Record<string, McpState>,
) {
	return (
		hooks.filter((h) => (hookStates[h.id] ?? true) !== true).length +
		servers.filter((s) => mcpPending(mcpStates[s.id] ?? DEFAULT_MCP_STATE))
			.length
	);
}

function FetchErrorView({
	message,
	onRetry,
}: {
	message: string;
	onRetry: () => void;
}) {
	return (
		<div className="flex flex-col gap-2 py-1">
			<p role="alert" className="text-xs text-[var(--ds-text-primary)] border-l-2 border-l-[var(--ds-decision-block)] pl-2 font-sans">
				{message}
			</p>
			<Button
				type="button"
				variant="ghost"
				size="sm"
				title="Retry loading agent toggle configuration."
				onClick={onRetry}
			>
				Retry
			</Button>
		</div>
	);
}

function PendingBadge({ count }: { count: number }) {
	return (
		<p className="agent-toggles-pending">
			{count} change{count === 1 ? "" : "s"} pending — click
			Apply to save.
		</p>
	);
}

function applicableSpecs(catalog: AgentTogglesCatalog, agentId: string) {
	const hookIds: string[] = catalog.hookApplicability[agentId] ?? [];
	const mcpIds: string[] = catalog.mcpApplicability[agentId] ?? [];
	const applicableHooks: HookSpec[] = catalog.hooks.filter((h) =>
		hookIds.includes(h.id),
	);
	const applicableMcp: McpSpec[] = catalog.mcp.filter((s) =>
		mcpIds.includes(s.id),
	);
	return { hookIds, mcpIds, applicableHooks, applicableMcp };
}

type TogglesState = ReturnType<typeof useAgentToggles>;

interface TogglesBodyProps {
	catalog: AgentTogglesCatalog;
	agentId: string;
	projectDir: string;
	state: TogglesState;
	onApplied: ((ok: boolean) => void) | undefined;
}

function TogglesBody({
	catalog,
	agentId,
	projectDir,
	state,
	onApplied,
}: TogglesBodyProps) {
	const { scope, setScope, hooks, mcp, hasChanges, saving, locked, saveError } = state;
	const { hookIds, mcpIds, applicableHooks, applicableMcp } = applicableSpecs(
		catalog,
		agentId,
	);
	const hasHooks = hookIds.length > 0;
	const hasMcp = mcpIds.length > 0;

	if (!hasHooks && !hasMcp) {
		return (
			<p className="text-xs text-[var(--ds-text-muted)] font-sans py-1">
				No configurable hooks or MCP servers for this agent yet.
			</p>
		);
	}

	const pendingCount = hasChanges
		? countPending(applicableHooks, hooks, applicableMcp, mcp)
		: 0;
	const apply = () =>
		void state.saveAndInstall(projectDir, (ok) => onApplied?.(ok));

	return (
		<div className="flex flex-col gap-4">
			<ScopeSelector scope={scope} setScope={setScope} />

			{hasHooks && (
				<HooksSection
					hooks={applicableHooks}
					states={hooks}
					saving={saving}
					setHook={state.setHook}
				/>
			)}

			{hasMcp && (
				<McpSection
					servers={applicableMcp}
					states={mcp}
					saving={saving}
					setMcpEnabled={state.setMcpEnabled}
					setMcpToolGroups={state.setMcpToolGroups}
				/>
			)}

			{hasChanges && pendingCount > 0 && <PendingBadge count={pendingCount} />}

			{saveError && <SaveErrorBlock message={saveError} onRetry={apply} />}

			<ApplyRow
				projectDir={projectDir}
				hasChanges={hasChanges}
				saving={saving}
				locked={locked}
				onApply={apply}
			/>
		</div>
	);
}

export function AgentToggles({
	agentId,
	projectDir,
	onApplied,
}: AgentTogglesProps) {
	const state = useAgentToggles(agentId, projectDir);
	const { catalog, loading, fetchError } = state;

	if (loading) return <SkeletonRows />;

	if (fetchError) {
		return (
			<FetchErrorView message={fetchError} onRetry={() => state.refetch()} />
		);
	}

	if (!catalog) return null;

	return (
		<TogglesBody
			catalog={catalog}
			agentId={agentId}
			projectDir={projectDir}
			state={state}
			onApplied={onApplied}
		/>
	);
}
