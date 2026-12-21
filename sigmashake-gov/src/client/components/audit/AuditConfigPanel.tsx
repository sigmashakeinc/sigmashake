import { useCallback, useEffect, useMemo, useState } from "react";
import { Button } from "../ui/button";
import { Input } from "../ui/field";
import { readJsonBody } from "../../lib/utils";
import { roleLimit, useRoleDisabled } from "../../lib/whoami";

interface AuditConfig {
	maxRows: number;
	absoluteMaxRows: number;
	minRetentionHours: number;
	maxBytes: number | null;
}

interface AuditUsage {
	rows: number;
	bytes: number | null;
	oldestTimestampSec: number | null;
	newestTimestampSec: number | null;
}

interface Limits {
	maxRows: { min: number; max: number };
	absoluteMaxRows: { min: number; max: number };
	minRetentionHours: { min: number; max: number };
	maxBytes: { min: number; max: number };
}

interface AuditConfigResponse {
	config: AuditConfig;
	defaults: AuditConfig;
	usage: AuditUsage;
	limits: Limits;
}

function formatBytes(b: number | null): string {
	if (b == null) return "—";
	if (b < 1024) return `${b} B`;
	if (b < 1024 * 1024) return `${(b / 1024).toFixed(1)} KB`;
	if (b < 1024 * 1024 * 1024) return `${(b / (1024 * 1024)).toFixed(1)} MB`;
	return `${(b / (1024 * 1024 * 1024)).toFixed(2)} GB`;
}

function formatTimespan(seconds: number): string {
	if (seconds < 60) return `${seconds}s`;
	const mins = Math.floor(seconds / 60);
	if (mins < 60) return `${mins}m`;
	const hours = Math.floor(mins / 60);
	if (hours < 24) return `${hours}h`;
	const days = Math.floor(hours / 24);
	return `${days}d ${hours % 24}h`;
}

interface FormValues {
	maxRows: string;
	absMax: string;
	hours: string;
	maxMb: string;
}

function formFromConfig(config: AuditConfig): FormValues {
	return {
		maxRows: String(config.maxRows),
		absMax: String(config.absoluteMaxRows),
		hours: String(config.minRetentionHours),
		maxMb:
			config.maxBytes == null
				? ""
				: String(Math.round(config.maxBytes / (1024 * 1024))),
	};
}

function maxBytesPatch(
	maxMb: string,
	current: number | null,
): Record<string, number | null> {
	if (maxMb.trim() === "") {
		return current != null ? { maxBytes: null } : {};
	}
	const mb = Number(maxMb);
	if (!Number.isFinite(mb)) return {};
	const bytes = Math.round(mb * 1024 * 1024);
	return bytes !== current ? { maxBytes: bytes } : {};
}

function numberPatch(
	body: Record<string, number | null>,
	key: string,
	text: string,
	current: number,
): void {
	const n = Number(text);
	if (Number.isFinite(n) && n !== current) body[key] = n;
}

function buildSavePatch(
	config: AuditConfig,
	form: FormValues,
): Record<string, number | null> {
	const body: Record<string, number | null> = {};
	numberPatch(body, "maxRows", form.maxRows, config.maxRows);
	numberPatch(body, "absoluteMaxRows", form.absMax, config.absoluteMaxRows);
	numberPatch(body, "minRetentionHours", form.hours, config.minRetentionHours);
	return { ...body, ...maxBytesPatch(form.maxMb, config.maxBytes) };
}

async function postAuditConfig(body: unknown): Promise<void> {
	const r = await fetch("/api/json/audit-config", {
		method: "POST",
		headers: { "content-type": "application/json" },
		body: JSON.stringify(body),
	});
	if (!r.ok) {
		const j = await readJsonBody<{ error?: string }>(r);
		throw new Error(j?.error ?? `HTTP ${r.status}`);
	}
}

function errorText(e: unknown): string {
	return e instanceof Error ? e.message : String(e);
}

function usageSpan(data: AuditConfigResponse | null): number | null {
	if (!data?.usage.oldestTimestampSec || !data?.usage.newestTimestampSec) {
		return null;
	}
	return data.usage.newestTimestampSec - data.usage.oldestTimestampSec;
}

const INPUT_CLASS = "w-32 font-mono text-[11px]";
const LABEL_CLASS =
	"text-[10.5px] uppercase tracking-wider text-[var(--color-fg-4)]";
const CAPTION_CLASS =
	"text-[10.5px] font-mono text-[var(--color-fg-4)] tabular-nums";

interface FieldProps {
	label: string;
	unit: string;
	help: string;
	value: string;
	onChange: (v: string) => void;
	min?: number;
	max?: number;
	step?: string;
	placeholder?: string;
}

function ConfigField({
	label,
	unit,
	help,
	value,
	onChange,
	min,
	max,
	step,
	placeholder,
}: FieldProps) {
	return (
		<div className="space-y-1">
			<label className={LABEL_CLASS}>{label}</label>
			<div className="flex items-center gap-2">
				<Input controlSize="sm"
					type="number"
					value={value}
					step={step}
					min={min}
					max={max}
					placeholder={placeholder}
					onChange={(e) => onChange(e.target.value)}
					className={INPUT_CLASS}
				/>
				<span className={CAPTION_CLASS}>{unit}</span>
			</div>
			<p className="text-[10.5px] text-[var(--color-fg-4)] leading-relaxed">
				{help}
			</p>
		</div>
	);
}

function UsageHeader({
	data,
	open,
	span,
	onToggle,
}: {
	data: AuditConfigResponse;
	open: boolean;
	span: number | null;
	onToggle: () => void;
}) {
	return (
		<button
			onClick={onToggle}
			title={open ? "Collapse storage budget settings" : "Expand storage budget settings"}
			className="w-full flex items-center justify-between px-3 py-2 hover:bg-[var(--ds-fill-4)] cursor-pointer"
		>
			<div className="flex items-center gap-3 text-[11.5px]">
				<span className="font-medium text-[var(--color-fg-1)]">
					Storage budget
				</span>
				<span className={CAPTION_CLASS}>
					{data.usage.rows.toLocaleString()} rows
					{data.usage.bytes != null && ` · ${formatBytes(data.usage.bytes)}`}
					{span != null && ` · spans ${formatTimespan(span)}`}
				</span>
			</div>
			<span className={CAPTION_CLASS}>{open ? "▾" : "▸"}</span>
		</button>
	);
}

type Msg = { kind: "ok" | "err"; text: string };

function MsgLine({ msg }: { msg: Msg }) {
	return (
		<p
			className={`text-[11px] font-mono ${
				msg.kind === "err" ? "text-[var(--ds-text-primary)] underline decoration-[var(--ds-decision-block)] decoration-2 underline-offset-2" : "text-[var(--ds-decision-allow)]"
			}`}
		>
			{msg.text}
		</p>
	);
}

function ActionRow({
	busy,
	onSave,
	onReset,
}: {
	busy: boolean;
	onSave: () => void;
	onReset: () => void;
}) {
	const locked = useRoleDisabled("config_admin", busy);
	return (
		<div className="flex items-center gap-2 pt-1">
			<Button variant="secondary" size="sm"
				onClick={onSave}
				disabled={locked}
				title={roleLimit("config_admin", "Save audit retention budget changes — applies within ~60 seconds")}
				
			>
				{busy ? "saving…" : "save"}
			</Button>
			<Button variant="outline" size="sm"
				onClick={onReset}
				disabled={locked}
				title={roleLimit("config_admin", "Reset all audit retention settings to their default values")}
				
			>
				reset to defaults
			</Button>
		</div>
	);
}

interface FormState {
	form: FormValues;
	setForm: (patch: Partial<FormValues>) => void;
}

function FieldGrid({ limits, form, setForm }: FormState & { limits: Limits }) {
	return (
		<div className="grid grid-cols-1 md:grid-cols-2 gap-x-6 gap-y-3">
			<ConfigField
				label="Soft row cap"
				unit="rows"
				help="Above this, old rows are rotated — but never within the retention window."
				value={form.maxRows}
				min={limits.maxRows.min}
				max={limits.maxRows.max}
				onChange={(v) => setForm({ maxRows: v })}
			/>
			<ConfigField
				label="Hard ceiling"
				unit="rows"
				help="Pruned regardless of age once exceeded. Protects against runaway disk growth."
				value={form.absMax}
				min={limits.absoluteMaxRows.min}
				max={limits.absoluteMaxRows.max}
				onChange={(v) => setForm({ absMax: v })}
			/>
			<ConfigField
				label="Retention floor"
				unit="hours"
				help="Rows newer than this are never deleted by the soft cap. Set 0 to disable the floor."
				value={form.hours}
				step="0.5"
				min={limits.minRetentionHours.min}
				max={limits.minRetentionHours.max}
				onChange={(v) => setForm({ hours: v })}
			/>
			<ConfigField
				label="Size cap (optional)"
				unit="MB"
				help="Bytes-based eviction. Leave blank to disable. Honors the retention floor like the soft cap."
				value={form.maxMb}
				placeholder="off"
				min={1}
				onChange={(v) => setForm({ maxMb: v })}
			/>
		</div>
	);
}

export function AuditConfigPanel(): React.ReactElement {
	const [data, setData] = useState<AuditConfigResponse | null>(null);
	const [open, setOpen] = useState(false);
	const [form, setFormState] = useState<FormValues>({
		maxRows: "",
		absMax: "",
		hours: "",
		maxMb: "",
	});
	const [busy, setBusy] = useState(false);
	const [msg, setMsg] = useState<Msg | null>(null);
	const setForm = useCallback(
		(patch: Partial<FormValues>) => setFormState((f) => ({ ...f, ...patch })),
		[],
	);

	const refresh = useCallback(async (): Promise<void> => {
		try {
			const r = await fetch("/api/json/audit-config");
			if (!r.ok) return;
			const j = (await r.json()) as AuditConfigResponse;
			setData(j);
			setFormState(formFromConfig(j.config));
		} catch {
		}
	}, []);

	useEffect(() => {
		void refresh();
	}, [refresh]);

	const span = useMemo(() => usageSpan(data), [data]);

	const submit = async (body: unknown, okText: string): Promise<void> => {
		try {
			await postAuditConfig(body);
			await refresh();
			setMsg({ kind: "ok", text: okText });
		} catch (e) {
			setMsg({ kind: "err", text: errorText(e) });
		} finally {
			setBusy(false);
		}
	};

	const save = async (): Promise<void> => {
		if (!data) return;
		setBusy(true);
		setMsg(null);
		const body = buildSavePatch(data.config, form);
		if (Object.keys(body).length === 0) {
			setMsg({ kind: "ok", text: "No changes." });
			setBusy(false);
			return;
		}
		await submit(body, "Saved. New budget applies within ~60 seconds.");
	};

	const reset = async (): Promise<void> => {
		if (!data) return;
		setBusy(true);
		setMsg(null);
		await submit(data.defaults, "Reset to defaults.");
	};

	if (!data) return <></>;

	return (
		<div className="rounded-sm border border-[var(--color-line-1)] bg-[var(--color-surface-1)]">
			<UsageHeader
				data={data}
				open={open}
				span={span}
				onToggle={() => setOpen((o) => !o)}
			/>

			{open && (
				<div className="border-t border-[var(--color-line-1)] px-3 py-3 space-y-3">
					<FieldGrid limits={data.limits} form={form} setForm={setForm} />
					{msg && <MsgLine msg={msg} />}
					<ActionRow busy={busy} onSave={save} onReset={reset} />
				</div>
			)}
		</div>
	);
}
