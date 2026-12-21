import { useEffect, useState } from "react";
import { ClickSpark, CountUp, ElectricBorder } from "../components/bits";
import { Alert } from "../components/ui/alert";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Card, CardContent, CardHeader } from "../components/ui/card";
import { Input } from "../components/ui/field";
import { SectionHeader } from "../components/ui/section-header";
import { Table, TableBody, TableCell, TableRow } from "../components/ui/table";
import { useFetch } from "../hooks/useFetch";
import { csrfHeaders } from "../lib/csrf";
import { roleLimit, useRoleDisabled } from "../lib/whoami";

interface ResourceLimitsConfig {
	memoryLimitMB: number;
	cpuPercent: number;
	updatedAt: number;
}

interface ResourceLimitsApplied {
	memoryLimitMB: number;
	memoryLimitBytes: number;
	cpuPercent: number;
	effectiveGOMAXPROCS: number;
	numCPU: number;
	soft: boolean;
}

interface ResourceLimitsResponse {
	config: ResourceLimitsConfig;
	applied: ResourceLimitsApplied;
	numCPU: number;
}

interface ResourceLimitsSaveResponse {
	config: ResourceLimitsConfig;
	applied: ResourceLimitsApplied;
	warnings: string[];
	restartRequiredForDaemon: boolean;
}

function effectiveCores(numCPU: number, cpuPercent: number): number {
	if (cpuPercent === 0) return numCPU;
	return Math.max(1, Math.round((numCPU * cpuPercent) / 100));
}

function draftText(value: number): string {
	return value === 0 ? "" : String(value);
}

function parseIntDraft(draft: string, min: number): number | null {
	const n = Math.floor(Number(draft.trim()));
	return Number.isFinite(n) && n >= min ? n : null;
}

function IntInput({
	value,
	min,
	max,
	placeholder,
	disabled,
	onCommit,
}: {
	value: number;
	min: number;
	max?: number;
	placeholder?: string;
	disabled?: boolean;
	onCommit: (next: number) => void;
}) {
	const [draft, setDraft] = useState(draftText(value));

	useEffect(() => {
		setDraft(draftText(value));
	}, [value]);

	function commitDraft() {
		if (draft.trim() === "") {
			onCommit(0);
			return;
		}
		const n = parseIntDraft(draft, min);
		if (n === null) {
			setDraft(draftText(value));
			return;
		}
		onCommit(max !== undefined ? Math.min(n, max) : n);
	}

	return (
		<Input
			controlSize="sm"
			type="number"
			min={min}
			max={max}
			step="1"
			inputMode="numeric"
			disabled={disabled}
			value={draft}
			placeholder={placeholder ?? "0"}
			onChange={(e) => setDraft(e.target.value)}
			onBlur={commitDraft}
			className="w-24 font-mono text-(length:--text-xs)"
		/>
	);
}

async function postResourceLimits(memoryLimitMB: number, cpuPercent: number): Promise<ResourceLimitsSaveResponse> {
	const res = await fetch("/api/json/resource-limits", {
		method: "POST",
		headers: {
			"Content-Type": "application/json",
			Accept: "application/json",
			...csrfHeaders(),
		},
		body: JSON.stringify({ memoryLimitMB, cpuPercent }),
	});
	if (!res.ok) throw new Error(`HTTP ${res.status}`);
	return (await res.json()) as ResourceLimitsSaveResponse;
}

function useSeededDraft(serverValue: number | undefined) {
	const [draft, setDraft] = useState<number | null>(null);
	useEffect(() => {
		if (serverValue === undefined) return;
		if (draft === null) setDraft(serverValue);
	}, [serverValue, draft]);
	return [draft, setDraft] as const;
}

function warningsOf(body: ResourceLimitsSaveResponse): string[] {
	return body.warnings?.length ? body.warnings : [];
}

function limitsDirty(
	config: ResourceLimitsConfig | undefined,
	memMB: number,
	cpuPct: number,
): boolean {
	if (!config) return false;
	return memMB !== config.memoryLimitMB || cpuPct !== config.cpuPercent;
}

function useResourceLimitsEditor(
	data: ResourceLimitsResponse | null,
	refetch: () => void,
) {
	const config = data?.config;
	const [draftMemMB, setDraftMemMB] = useSeededDraft(config?.memoryLimitMB);
	const [draftCpuPct, setDraftCpuPct] = useSeededDraft(config?.cpuPercent);

	const [saving, setSaving] = useState(false);
	const [saveErr, setSaveErr] = useState<string | null>(null);
	const [warnings, setWarnings] = useState<string[]>([]);
	const [restartNote, setRestartNote] = useState(false);

	const memMB = draftMemMB ?? config?.memoryLimitMB ?? 0;
	const cpuPct = draftCpuPct ?? config?.cpuPercent ?? 0;

	const dirty = limitsDirty(config, memMB, cpuPct);

	async function save() {
		setSaving(true);
		setSaveErr(null);
		setWarnings([]);
		setRestartNote(false);
		try {
			const body = await postResourceLimits(memMB, cpuPct);
			setDraftMemMB(body.config.memoryLimitMB);
			setDraftCpuPct(body.config.cpuPercent);
			setWarnings(warningsOf(body));
			setRestartNote(!!body.restartRequiredForDaemon);
			refetch();
		} catch (e) {
			setSaveErr(e instanceof Error ? e.message : String(e));
		} finally {
			setSaving(false);
		}
	}

	function discard() {
		if (!config) return;
		setDraftMemMB(config.memoryLimitMB);
		setDraftCpuPct(config.cpuPercent);
		setWarnings([]);
		setRestartNote(false);
		setSaveErr(null);
	}

	return {
		memMB,
		cpuPct,
		dirty,
		saving,
		saveErr,
		warnings,
		restartNote,
		setDraftMemMB,
		setDraftCpuPct,
		save,
		discard,
	};
}

function AppliedLine({ children }: { children: React.ReactNode }) {
	return (
		<div className="text-[11px] font-mono text-[var(--color-fg-3)]">
			currently applied:{" "}
			<span className="text-[var(--color-fg-1)]">{children}</span>
		</div>
	);
}

function AppliedMemory({ applied }: { applied: ResourceLimitsApplied | null }) {
	if (!applied) return null;
	if (applied.memoryLimitMB === 0) return <AppliedLine>unlimited</AppliedLine>;
	if (applied.memoryLimitMB < 0) return null;
	return (
		<AppliedLine>
			{applied.memoryLimitMB} MB ({(applied.memoryLimitBytes / (1024 * 1024)).toFixed(0)} MiB)
		</AppliedLine>
	);
}

function MemoryLimitCard({ memMB, saving, applied, onCommit }: { memMB: number; saving: boolean; applied: ResourceLimitsApplied | null; onCommit: (n: number) => void }) {
	return (
		<Card>
			<CardHeader>
				<span className="text-[13px] font-semibold text-[var(--color-fg-0)]">
					Memory limit
				</span>
				<span className="text-[11px] text-[var(--color-fg-3)]">
					soft GC target — ssg process only
				</span>
			</CardHeader>
			<CardContent className="flex flex-col gap-3 overflow-visible">
				<div className="flex items-center gap-3">
					<IntInput
						value={memMB}
						min={0}
						disabled={saving}
						placeholder="0"
						onCommit={onCommit}
					/>
					<span className="text-(length:--text-xs) text-[var(--color-fg-2)]">MB</span>
					{memMB === 0 && (
						<span className="text-[11px] text-[var(--color-fg-3)]">
							(unlimited)
						</span>
					)}
				</div>
				<p className="text-[11px] leading-snug text-[var(--color-fg-3)]">
					When set, the Go runtime's{" "}
					<code className="font-mono">debug.SetMemoryLimit</code> is called
					with this value. The GC steers toward keeping total memory below the
					target, but it is a soft target — the process can still exceed it
					under transient pressure. Minimum enforced floor is 64 MB if set
					above zero. Never set this so low that it prevents the daemon from
					starting.
				</p>
				<AppliedMemory applied={applied} />
			</CardContent>
		</Card>
	);
}

function appliedCpuText(applied: ResourceLimitsApplied): string {
	return applied.cpuPercent === 0
		? `unlimited (GOMAXPROCS ${applied.effectiveGOMAXPROCS})`
		: `${applied.cpuPercent}% → GOMAXPROCS ${applied.effectiveGOMAXPROCS} of ${applied.numCPU} cores`;
}

function CpuSummary({ cpuPct, numCPU, cores }: { cpuPct: number; numCPU: number; cores: number }) {
	if (cpuPct === 0) {
		return (
			<span className="text-[11px] text-[var(--color-fg-3)]">
				(unlimited — all {numCPU > 0 ? numCPU : "?"} cores available)
			</span>
		);
	}
	return (
		<Badge variant="outline" className="font-mono text-[11px]">
			{cpuPct}% of {numCPU} cores ={" "}
			<span className="font-semibold text-[var(--color-fg-0)]">
				GOMAXPROCS <CountUp to={cores} duration={0.6} />
			</span>
		</Badge>
	);
}

interface CpuLimitCardProps {
	cpuPct: number;
	numCPU: number;
	cores: number;
	saving: boolean;
	applied: ResourceLimitsApplied | null;
	onCommit: (n: number) => void;
}

function CpuLimitCard({ cpuPct, numCPU, cores, saving, applied, onCommit }: CpuLimitCardProps) {
	return (
		<Card>
			<CardHeader>
				<span className="text-[13px] font-semibold text-[var(--color-fg-0)]">
					CPU limit
				</span>
				<span className="text-[11px] text-[var(--color-fg-3)]">
					caps GOMAXPROCS — ssg process only
				</span>
			</CardHeader>
			<CardContent className="flex flex-col gap-3 overflow-visible">
				<div className="flex flex-wrap items-center gap-3">
					<IntInput
						value={cpuPct}
						min={0}
						max={100}
						disabled={saving}
						placeholder="0"
						onCommit={onCommit}
					/>
					<span className="text-(length:--text-xs) text-[var(--color-fg-2)]">
						% of cores
					</span>
					<CpuSummary cpuPct={cpuPct} numCPU={numCPU} cores={cores} />
				</div>
				<p className="text-[11px] leading-snug text-[var(--color-fg-3)]">
					Sets{" "}
					<code className="font-mono">runtime.GOMAXPROCS</code> to{" "}
					<code className="font-mono">
						max(1, round(numCPU &times; pct / 100))
					</code>
					, limiting how many OS threads the ssg process may use in parallel.
					0 leaves GOMAXPROCS at the Go default (all cores). This affects the
					ssg process only — not the OS scheduler, not child processes.
				</p>
				{applied && <AppliedLine>{appliedCpuText(applied)}</AppliedLine>}
			</CardContent>
		</Card>
	);
}

function WarningsAlert({ warnings }: { warnings: string[] }) {
	if (warnings.length === 0) return null;
	return (
		<ElectricBorder borderRadius={6} color="var(--ds-decision-ask)">
			<Alert tone="warn" title="Warnings">
				<ul className="list-disc pl-4 text-[11px]">
					{warnings.map((w, i) => (
						// biome-ignore lint/suspicious/noArrayIndexKey: static list from server
						<li key={i}>{w}</li>
					))}
				</ul>
			</Alert>
		</ElectricBorder>
	);
}

function RestartNote() {
	return (
		<Alert tone="info">
			Settings saved. The new limits will take effect on the next daemon
			restart — run{" "}
			<code className="font-mono">ssg daemon --stop</code> then{" "}
			<code className="font-mono">ssg daemon</code>, or restart the
			desktop app.
		</Alert>
	);
}

type ResourceEditor = ReturnType<typeof useResourceLimitsEditor>;

function ApplyChangesCard({ editor }: { editor: ResourceEditor }) {
	const { saving, dirty } = editor;
	const saveLocked = useRoleDisabled("config_admin", saving || !dirty);
	return (
		<Card>
			<CardHeader>
				<span className="text-[13px] font-semibold text-[var(--color-fg-0)]">
					Apply changes
				</span>
				{saving && (
					<span className="text-[11px] text-[var(--color-fg-3)]">
						saving…
					</span>
				)}
			</CardHeader>
			<CardContent className="flex flex-col gap-3 overflow-visible">
				<div className="flex items-center gap-2">
					<span className="inline-block shrink-0">
						<ClickSpark sparkColor="var(--ds-link)">
							<Button
								variant="primary"
								size="sm"
								disabled={saveLocked}
								title={roleLimit("config_admin")}
								onClick={() => void editor.save()}
							>
								{saving ? "Saving…" : "Save limits"}
							</Button>
						</ClickSpark>
					</span>
					{dirty && (
						<Button
							variant="ghost"
							size="sm"
							disabled={saving}
							onClick={editor.discard}
						>
							Discard
						</Button>
					)}
				</div>

				{editor.saveErr && (
					<Alert tone="critical">{editor.saveErr}</Alert>
				)}

				<WarningsAlert warnings={editor.warnings} />

				{editor.restartNote && <RestartNote />}

				<p className="text-[11px] leading-snug text-[var(--color-fg-3)]">
					Changes are written to{" "}
					<code className="font-mono">~/.sigmashake/resource-limits.json</code>.
					Both the daemon and serve process pick them up on next start — a
					restart is required for the new values to take effect. Env overrides{" "}
					<code className="font-mono">SSG_MEMORY_LIMIT_MB</code> and{" "}
					<code className="font-mono">SSG_CPU_PERCENT</code> take precedence
					over the config file.
				</p>
			</CardContent>
		</Card>
	);
}

function StateRow({ label, children, valueClass }: { label: string; children: React.ReactNode; valueClass: string }) {
	return (
		<TableRow>
			<TableCell className="pr-4 text-[11px] uppercase tracking-wider text-[var(--color-fg-3)]">
				{label}
			</TableCell>
			<TableCell className={valueClass}>{children}</TableCell>
		</TableRow>
	);
}

function LiveAppliedCard({ applied }: { applied: ResourceLimitsApplied | null }) {
	if (!applied) return null;
	const mono = "font-mono text-[var(--color-fg-0)]";
	return (
		<Card>
			<CardHeader>
				<span className="text-[13px] font-semibold text-[var(--color-fg-0)]">
					Live applied state
				</span>
				<span className="text-[11px] text-[var(--color-fg-3)]">
					what the running ssg process is using right now
				</span>
			</CardHeader>
			<CardContent className="overflow-visible">
				<Table className="text-left text-(length:--text-xs)">
					<TableBody>
						<StateRow label="Memory target" valueClass={mono}>
							{applied.memoryLimitMB > 0
								? `${applied.memoryLimitMB} MB (soft target)`
								: "unlimited"}
						</StateRow>
						<StateRow label="CPU" valueClass={mono}>
							{applied.cpuPercent > 0
								? `${applied.cpuPercent}% → GOMAXPROCS ${applied.effectiveGOMAXPROCS}`
								: `unlimited (GOMAXPROCS ${applied.effectiveGOMAXPROCS})`}
						</StateRow>
						<StateRow label="Host cores" valueClass={mono}>
							<CountUp to={applied.numCPU} duration={0.6} />
						</StateRow>
						<StateRow label="Scope" valueClass="text-[var(--color-fg-3)]">
							ssg process only — OS, child processes, and other programs
							are unaffected
						</StateRow>
					</TableBody>
				</Table>
			</CardContent>
		</Card>
	);
}

function limitsEarlyView(
	loading: boolean,
	error: string | null,
	data: ResourceLimitsResponse | null,
): React.ReactElement | null {
	if (loading && !data) {
		return (
			<div
				role="status"
				aria-busy="true"
				aria-label="Loading resource limits"
				className="p-6 text-[var(--color-fg-3)]"
			>
				Loading…
			</div>
		);
	}
	if (error && !data) {
		return (
			<div className="p-6">
				<Alert tone="critical">Failed to load resource limits: {error}</Alert>
			</div>
		);
	}
	return null;
}

export function ResourceLimitsPage() {
	const { data, loading, error, refetch } =
		useFetch<ResourceLimitsResponse>("/api/json/resource-limits");

	const editor = useResourceLimitsEditor(data, refetch);
	const numCPU = data?.numCPU ?? data?.applied?.numCPU ?? 0;

	const early = limitsEarlyView(loading, error, data);
	if (early) return early;

	const applied = data?.applied ?? null;
	const cores = effectiveCores(numCPU, editor.cpuPct);

	return (
		<div className="flex flex-col gap-4 p-4 sm:p-6">
			<div>
				<SectionHeader level={1} title="Process Resource Limits" />
				<p className="mt-1 max-w-2xl text-(length:--text-xs) leading-snug text-[var(--color-fg-3)]">
					Constrain how much memory and CPU the ssg process may use. These are
					soft, in-process limits applied via the Go runtime — they steer the
					garbage collector and cap CPU parallelism for the ssg daemon and serve
					process only. They do not limit the OS, child processes, or any other
					program. Set to 0 for no limit.
				</p>
			</div>

			<MemoryLimitCard
				memMB={editor.memMB}
				saving={editor.saving}
				applied={applied}
				onCommit={editor.setDraftMemMB}
			/>

			<CpuLimitCard
				cpuPct={editor.cpuPct}
				numCPU={numCPU}
				cores={cores}
				saving={editor.saving}
				applied={applied}
				onCommit={editor.setDraftCpuPct}
			/>

			<ApplyChangesCard editor={editor} />

			<LiveAppliedCard applied={applied} />
		</div>
	);
}
