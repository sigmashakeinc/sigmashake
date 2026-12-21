import { useCallback, useEffect, useMemo, useState } from "react";
import { roleLimit, useRoleDisabled } from "../../lib/whoami";
import { Button } from "../ui/button";
import { Input, Select, Textarea } from "../ui/field";

type SinkType = "http-json" | "splunk-hec" | "datadog" | "file-jsonl";

interface AuthBearer {
	type: "bearer";
	token: string;
}
interface AuthBasic {
	type: "basic";
	username: string;
	password: string;
}
interface AuthHeader {
	type: "header";
	name: string;
	value: string;
}
interface AuthNone {
	type: "none";
}
type AuthConfig = AuthBearer | AuthBasic | AuthHeader | AuthNone;

interface LogSink {
	id: string;
	name: string;
	type: SinkType;
	enabled: boolean;
	endpoint?: string | undefined;
	path?: string | undefined;
	region?: string;
	auth: AuthConfig;
	batch: { maxEvents: number; maxBytes: number; intervalMs: number };
	retry: { maxAttempts: number; baseMs: number; maxMs: number };
	filter: {
		decisions?: readonly string[];
		tools?: readonly string[];
		clients?: readonly string[];
		maxAgeSeconds?: number;
	};
	payload: {
		template?: unknown;
		contentType?: string;
		extra?: Record<string, unknown>;
	};
}

interface SinkCursor {
	sink_id: string;
	last_rowid: number;
	last_sent_at: number;
	last_status: string | null;
	last_error: string | null;
	dropped_count: number;
}

interface SinksResponse {
	sinks: LogSink[];
	status: SinkCursor[];
	starterTemplates: Record<SinkType, unknown>;
	sinkTypes: readonly SinkType[];
}

const SINK_TYPE_LABELS: Record<SinkType, string> = {
	"http-json": "HTTP webhook (generic JSON)",
	"splunk-hec": "Splunk HEC",
	datadog: "Datadog logs",
	"file-jsonl": "Local JSONL file",
};

function formatRelative(epochSec: number): string {
	if (!epochSec) return "never";
	const delta = Date.now() / 1000 - epochSec;
	if (delta < 60) return `${Math.floor(delta)}s ago`;
	if (delta < 3600) return `${Math.floor(delta / 60)}m ago`;
	if (delta < 86400) return `${Math.floor(delta / 3600)}h ago`;
	return `${Math.floor(delta / 86400)}d ago`;
}

export async function httpErrorText(r: Response): Promise<string> {
	try {
		const body: unknown = JSON.parse(await r.text());
		if (typeof body === "object" && body !== null) {
			const err = (body as { error?: unknown }).error;
			if (typeof err === "string" && err !== "") return err;
		}
	} catch {
	}
	return `HTTP ${r.status}`;
}

type Msg = { kind: "ok" | "err"; text: string };

interface TestResult {
	ok: boolean;
	status: number;
	error?: string;
	rendered?: unknown;
}

type SetDraft = (draft: LogSink) => void;

const CAPTION_CLASS =
	"text-[10.5px] font-mono text-[var(--color-fg-4)] tabular-nums";
const INPUT_CLASS = "font-mono text-[11px]";
const LABEL_CLASS =
	"text-[10.5px] uppercase tracking-wider text-[var(--color-fg-4)]";
const UNDERLINE_BLOCK =
	"text-[var(--ds-text-primary)] underline decoration-[var(--ds-decision-block)] decoration-2 underline-offset-2";

function errorText(e: unknown): string {
	return e instanceof Error ? e.message : String(e);
}

function errMsg(e: unknown): Msg {
	return { kind: "err", text: errorText(e) };
}

const JSON_POST = { "content-type": "application/json" };

async function postSink(sink: unknown): Promise<void> {
	const r = await fetch("/api/json/audit-sinks", {
		method: "POST",
		headers: JSON_POST,
		body: JSON.stringify(sink),
	});
	if (!r.ok) throw new Error(await httpErrorText(r));
}

async function deleteSink(id: string): Promise<void> {
	const r = await fetch(`/api/json/audit-sinks?id=${encodeURIComponent(id)}`, {
		method: "DELETE",
	});
	if (!r.ok) throw new Error(await httpErrorText(r));
}

async function runSinkTest(sink: LogSink): Promise<TestResult> {
	try {
		const r = await fetch("/api/json/audit-sinks/test", {
			method: "POST",
			headers: JSON_POST,
			body: JSON.stringify(sink),
		});
		if (!r.ok) {
			return { ok: false, status: r.status, error: await httpErrorText(r) };
		}
		const j = (await r.json()) as {
			result: { ok: boolean; status: number; error?: string };
			rendered?: unknown;
		};
		return { ...j.result, rendered: j.rendered };
	} catch (e) {
		return { ok: false, status: 0, error: errorText(e) };
	}
}

function newSinkStub(type: SinkType, starterTemplate: unknown): LogSink {
	const id = `${type}-${Date.now().toString(36).slice(-4)}`;
	return {
		id,
		name: SINK_TYPE_LABELS[type],
		type,
		enabled: false,
		endpoint: type === "file-jsonl" ? undefined : "",
		path: type === "file-jsonl" ? "audit-export.jsonl" : undefined,
		auth: { type: "none" },
		batch: { maxEvents: 100, maxBytes: 1_000_000, intervalMs: 30_000 },
		retry: { maxAttempts: 5, baseMs: 1_000, maxMs: 60_000 },
		filter: {},
		payload: { template: starterTemplate },
	};
}

const EMPTY_AUTH: Record<AuthConfig["type"], () => AuthConfig> = {
	bearer: () => ({ type: "bearer", token: "" }),
	basic: () => ({ type: "basic", username: "", password: "" }),
	header: () => ({ type: "header", name: "", value: "" }),
	none: () => ({ type: "none" }),
};

function emptyAuth(t: AuthConfig["type"]): AuthConfig {
	return Object.hasOwn(EMPTY_AUTH, t) ? EMPTY_AUTH[t]() : { type: "none" };
}

function parseRawSink(rawText: string): LogSink | null {
	try {
		return JSON.parse(rawText) as LogSink;
	} catch {
		return null;
	}
}

function statusDotClass(sink: LogSink, status: SinkCursor | undefined): string {
	if (!sink.enabled) return "bg-[var(--color-fg-4)]";
	if (status?.last_status === "ok") return "bg-[var(--ds-decision-allow)]";
	if (status?.last_status === "dead-lettered") {
		return "bg-[var(--ds-decision-block)]";
	}
	return "bg-[var(--ds-decision-ask)]";
}

function sinksSummary(sinks: LogSink[]): string {
	if (sinks.length === 0) return "no destinations";
	return `${sinks.filter((s) => s.enabled).length} of ${sinks.length} active`;
}

function SinkStatusLine({
	sink,
	status,
}: {
	sink: LogSink;
	status: SinkCursor | undefined;
}) {
	return (
		<div className={`${CAPTION_CLASS} truncate`}>
			{sink.endpoint ?? sink.path ?? ""}
			{status && (
				<>
					{" · "}sent: {status.last_status ?? "—"} · last:{" "}
					{formatRelative(status.last_sent_at)}
					{status.dropped_count > 0 && (
						<span className={UNDERLINE_BLOCK}>
							{" · "}dropped: {status.dropped_count}
						</span>
					)}
				</>
			)}
		</div>
	);
}

interface SinkRowProps {
	sink: LogSink;
	status: SinkCursor | undefined;
	busy: boolean;
	onToggle: (sink: LogSink) => void;
	onEdit: (sink: LogSink) => void;
	onRemove: (id: string) => void;
}

function SinkRow({ sink, status, busy, onToggle, onEdit, onRemove }: SinkRowProps) {
	const locked = useRoleDisabled("config_admin", busy);
	return (
		<div className="flex items-center gap-3 px-3 py-2 rounded-sm border border-[var(--color-line-1)] bg-[var(--color-surface-0)]">
			<span
				className={`w-1.5 h-1.5 rounded-full shrink-0 ${statusDotClass(sink, status)}`}
			/>
			<div className="flex-1 min-w-0">
				<div className="flex items-center gap-2 text-[11.5px] font-mono">
					<span className="text-[var(--color-fg-1)] truncate">
						{sink.name}
					</span>
					<span className="text-[var(--color-fg-4)]">·</span>
					<span className="text-[var(--color-fg-3)]">
						{SINK_TYPE_LABELS[sink.type]}
					</span>
				</div>
				<SinkStatusLine sink={sink} status={status} />
				{status?.last_error && (
					<div className="text-[10.5px] font-mono text-[var(--ds-text-primary)] border-l-2 border-l-[var(--ds-decision-block)] pl-2 truncate">
						{status.last_error}
					</div>
				)}
			</div>
			<Button variant="outline" size="sm"
				onClick={() => onToggle(sink)}
				disabled={locked}
				title={roleLimit("config_admin", sink.enabled ? `Disable sink "${sink.name}" — stop forwarding new events here` : `Enable sink "${sink.name}" — start forwarding audit events here`)}
				
			>
				{sink.enabled ? "disable" : "enable"}
			</Button>
			<Button variant="outline" size="sm"
				onClick={() => onEdit(sink)}
				disabled={locked}
				title={roleLimit("config_admin", `Edit configuration for sink "${sink.name}"`)}
				
			>
				edit
			</Button>
			<Button variant="outline" size="sm" className="hover:shadow-[inset_0_-2px_0_var(--ds-decision-block)]"
				onClick={() => onRemove(sink.id)}
				disabled={locked}
				title={roleLimit("config_admin", `Delete sink "${sink.name}" — removes this destination; previously forwarded events are unaffected`)}
				
			>
				delete
			</Button>
		</div>
	);
}

function SinkField({
	label,
	type,
	value,
	onChange,
	placeholder,
	wrapperClass,
}: {
	label: string;
	type: "text" | "password";
	value: string;
	onChange: (v: string) => void;
	placeholder?: string;
	wrapperClass?: string;
}) {
	return (
		<div className={wrapperClass ?? "space-y-1"}>
			<label className={LABEL_CLASS}>{label}</label>
			<Input controlSize="sm"
				type={type}
				value={value}
				placeholder={placeholder}
				onChange={(e) => onChange(e.target.value)}
				className={`${INPUT_CLASS} w-full`}
			/>
		</div>
	);
}

function AuthFields({
	draft,
	setDraft,
}: {
	draft: LogSink;
	setDraft: SetDraft;
}) {
	const auth = draft.auth;
	const setAuth = (next: AuthConfig) => setDraft({ ...draft, auth: next });
	if (auth.type === "bearer") {
		return (
			<SinkField
				label="Token"
				type="password"
				value={auth.token}
				onChange={(v) => setAuth({ type: "bearer", token: v })}
				wrapperClass="space-y-1 md:col-span-2"
			/>
		);
	}
	if (auth.type === "basic") {
		return (
			<>
				<SinkField
					label="Username"
					type="text"
					value={auth.username}
					onChange={(v) => setAuth({ ...auth, username: v })}
				/>
				<SinkField
					label="Password"
					type="password"
					value={auth.password}
					onChange={(v) => setAuth({ ...auth, password: v })}
				/>
			</>
		);
	}
	if (auth.type === "header") {
		return (
			<>
				<SinkField
					label="Header name"
					type="text"
					value={auth.name}
					onChange={(v) => setAuth({ ...auth, name: v })}
				/>
				<SinkField
					label="Header value"
					type="password"
					value={auth.value}
					onChange={(v) => setAuth({ ...auth, value: v })}
				/>
			</>
		);
	}
	return null;
}

function AuthSelect({ draft, setDraft }: { draft: LogSink; setDraft: SetDraft }) {
	return (
		<div className="space-y-1">
			<label className={LABEL_CLASS}>Auth</label>
			<Select controlSize="sm"
				value={draft.auth.type}
				onChange={(e) => {
					const t = e.target.value as AuthConfig["type"];
					setDraft({ ...draft, auth: emptyAuth(t) });
				}}
				className={`${INPUT_CLASS} w-full cursor-pointer`}
			>
				<option value="none">none</option>
				<option value="bearer">bearer token</option>
				<option value="basic">basic auth</option>
				<option value="header">custom header</option>
			</Select>
		</div>
	);
}

function TemplateField({
	draft,
	setDraft,
	setMsg,
}: {
	draft: LogSink;
	setDraft: SetDraft;
	setMsg: (m: Msg | null) => void;
}) {
	return (
		<div className="space-y-1 md:col-span-2">
			<label className={LABEL_CLASS}>
				Payload template (JSON; {`{{field}}`} placeholders)
			</label>
			<Textarea controlSize="sm"
				value={JSON.stringify(draft.payload.template ?? {}, null, 2)}
				rows={10}
				onChange={(e) => {
					try {
						const parsed = JSON.parse(e.target.value);
						setDraft({
							...draft,
							payload: { ...draft.payload, template: parsed },
						});
						setMsg(null);
					} catch {
						setMsg({ kind: "err", text: "Template is not valid JSON" });
					}
				}}
				className={`${INPUT_CLASS} w-full leading-snug`}
			/>
		</div>
	);
}

function DraftForm({
	draft,
	setDraft,
	setMsg,
}: {
	draft: LogSink;
	setDraft: SetDraft;
	setMsg: (m: Msg | null) => void;
}) {
	const isFile = draft.type === "file-jsonl";
	return (
		<div className="grid grid-cols-1 md:grid-cols-2 gap-x-6 gap-y-3">
			<SinkField
				label="Display name"
				type="text"
				value={draft.name}
				onChange={(v) => setDraft({ ...draft, name: v })}
			/>
			{!isFile && (
				<SinkField
					label="Endpoint URL"
					type="text"
					value={draft.endpoint ?? ""}
					placeholder="https://…"
					onChange={(v) => setDraft({ ...draft, endpoint: v })}
				/>
			)}
			{isFile && (
				<SinkField
					label="File path"
					type="text"
					value={draft.path ?? ""}
					onChange={(v) => setDraft({ ...draft, path: v })}
				/>
			)}
			{!isFile && <AuthSelect draft={draft} setDraft={setDraft} />}
			<AuthFields draft={draft} setDraft={setDraft} />
			<TemplateField draft={draft} setDraft={setDraft} setMsg={setMsg} />
		</div>
	);
}

function TestResultView({ result }: { result: TestResult }) {
	return (
		<div
			className={`rounded-sm border px-3 py-2 text-[11px] font-mono ${
				result.ok
					? "border-[color:color-mix(in_srgb,var(--ds-decision-allow)_40%,transparent)] text-[var(--ds-decision-allow)] bg-[color-mix(in_srgb,var(--ds-decision-allow)_5%,transparent)]"
					: "border-[color:color-mix(in_srgb,var(--ds-decision-block)_40%,transparent)] text-[var(--ds-text-primary)] bg-[color-mix(in_srgb,var(--ds-decision-block)_5%,transparent)]"
			}`}
		>
			<div>
				{result.ok ? "✓ delivered" : "✗ failed"} (HTTP{" "}
				{result.status})
				{result.error && (
					<span className={`ml-2 ${UNDERLINE_BLOCK}`}>{result.error}</span>
				)}
			</div>
			{result.rendered != null && (
				<details className="mt-1">
					<summary
						title="Show the exact payload that was sent to the sink during the test"
						className="cursor-pointer text-[10px] text-[var(--color-fg-4)]"
					>
						payload sent
					</summary>
					<pre className="mt-1 text-[10px] whitespace-pre-wrap break-all bg-[var(--ds-bg-subtle)] rounded-sm px-2 py-1 max-h-48 overflow-y-auto">
						{JSON.stringify(result.rendered, null, 2)}
					</pre>
				</details>
			)}
		</div>
	);
}

function MsgLine({ msg }: { msg: Msg }) {
	return (
		<p
			className={`text-[11px] font-mono ${
				msg.kind === "err" ? UNDERLINE_BLOCK : "text-[var(--ds-decision-allow)]"
			}`}
		>
			{msg.text}
		</p>
	);
}

interface EditorProps {
	editingId: string;
	draft: LogSink;
	rawMode: boolean;
	rawText: string;
	busy: boolean;
	msg: Msg | null;
	testResult: TestResult | null;
	setDraft: SetDraft;
	setMsg: (m: Msg | null) => void;
	setRawMode: (f: (m: boolean) => boolean) => void;
	setRawText: (t: string) => void;
	onSave: () => void;
	onTest: () => void;
	onCancel: () => void;
}

function SinkEditor(p: EditorProps) {
	const locked = useRoleDisabled("config_admin", p.busy);
	return (
		<div className="rounded-sm border border-[var(--color-brand)]/30 bg-[var(--color-surface-0)] p-3 space-y-3">
			<div className="flex items-center justify-between">
				<div className="text-[11.5px] font-medium text-[var(--color-fg-1)]">
					{p.editingId} · {SINK_TYPE_LABELS[p.draft.type]}
				</div>
				<Button variant="outline" size="sm"
					onClick={() => p.setRawMode((m) => !m)}
					title={p.rawMode ? "Switch to guided form view" : "Switch to raw JSON editor"}
					
				>
					{p.rawMode ? "form view" : "raw JSON"}
				</Button>
			</div>

			{!p.rawMode && (
				<DraftForm draft={p.draft} setDraft={p.setDraft} setMsg={p.setMsg} />
			)}

			{p.rawMode && (
				<Textarea controlSize="sm"
					value={p.rawText}
					rows={20}
					onChange={(e) => p.setRawText(e.target.value)}
					className={`${INPUT_CLASS} w-full leading-snug`}
				/>
			)}

			{p.testResult && <TestResultView result={p.testResult} />}

			{p.msg && <MsgLine msg={p.msg} />}

			<div className="flex items-center gap-2">
				<Button variant="secondary" size="sm" onClick={p.onSave} disabled={locked} title={roleLimit("config_admin", "Save the current sink configuration")} >
					{p.busy ? "saving…" : "save"}
				</Button>
				<Button variant="outline" size="sm"
					onClick={p.onTest}
					disabled={locked}
					title={roleLimit("config_admin", "Send a test audit event to this sink to verify delivery")}
					
				>
					send test event
				</Button>
				<Button variant="outline" size="sm"
					onClick={p.onCancel}
					disabled={p.busy}
					title="Discard unsaved changes and close the editor"
					
				>
					cancel
				</Button>
			</div>
		</div>
	);
}

export function AddDestinationRow({
	types,
	onStart,
}: {
	types: readonly SinkType[];
	onStart: (t: SinkType) => void;
}) {
	const locked = useRoleDisabled("config_admin", false);
	return (
		<div className="flex flex-wrap items-center gap-2">
			<span className={CAPTION_CLASS}>add destination:</span>
			{types.map((t) => (
				<Button variant="outline" size="sm"
					key={t}
					onClick={() => onStart(t)}
					disabled={locked}
					title={roleLimit("config_admin", `Add a new ${SINK_TYPE_LABELS[t]} destination`)}
					
				>
					+ {SINK_TYPE_LABELS[t]}
				</Button>
			))}
		</div>
	);
}

async function fetchSinks(): Promise<SinksResponse | undefined> {
	try {
		const r = await fetch("/api/json/audit-sinks");
		if (!r.ok) return undefined;
		return (await r.json()) as SinksResponse;
	} catch {
		return undefined;
	}
}

interface ActionCtl {
	setBusy: (b: boolean) => void;
	setMsg: (m: Msg | null) => void;
	setTestResult: (r: TestResult | null) => void;
	refresh: () => Promise<void>;
	cancelEdit: () => void;
}

async function runGuarded(
	ctl: ActionCtl,
	work: () => Promise<void>,
): Promise<void> {
	try {
		await work();
	} catch (e) {
		ctl.setMsg(errMsg(e));
	} finally {
		ctl.setBusy(false);
	}
}

async function saveSink(sink: LogSink, ctl: ActionCtl): Promise<void> {
	ctl.setBusy(true);
	ctl.setMsg(null);
	await runGuarded(ctl, async () => {
		await postSink(sink);
		await ctl.refresh();
		ctl.setMsg({ kind: "ok", text: "Saved." });
		ctl.cancelEdit();
	});
}

async function removeSink(id: string, ctl: ActionCtl): Promise<void> {
	if (
		!confirm(
			`Delete sink "${id}"? Forwarded events stay; new events won't be sent here.`,
		)
	)
		return;
	ctl.setBusy(true);
	await runGuarded(ctl, async () => {
		await deleteSink(id);
		await ctl.refresh();
		ctl.setMsg({ kind: "ok", text: "Deleted." });
	});
}

async function testSinkAction(sink: LogSink, ctl: ActionCtl): Promise<void> {
	ctl.setBusy(true);
	ctl.setTestResult(null);
	try {
		ctl.setTestResult(await runSinkTest(sink));
	} finally {
		ctl.setBusy(false);
	}
}

async function toggleSink(sink: LogSink, ctl: ActionCtl): Promise<void> {
	ctl.setBusy(true);
	await runGuarded(ctl, async () => {
		await postSink({ ...sink, enabled: !sink.enabled });
		await ctl.refresh();
	});
}

function PanelHeader({
	sinks,
	open,
	onToggle,
}: {
	sinks: LogSink[];
	open: boolean;
	onToggle: () => void;
}) {
	return (
		<button
			onClick={onToggle}
			title={open ? "Collapse centralized logging panel" : "Expand centralized logging panel"}
			className="w-full flex items-center justify-between px-3 py-2 hover:bg-[var(--ds-fill-4)] cursor-pointer"
		>
			<div className="flex items-center gap-3 text-[11.5px]">
				<span className="font-medium text-[var(--color-fg-1)]">
					Centralized logging
				</span>
				<span className={CAPTION_CLASS}>{sinksSummary(sinks)}</span>
			</div>
			<span className={CAPTION_CLASS}>{open ? "▾" : "▸"}</span>
		</button>
	);
}

interface PanelBodyProps {
	data: SinksResponse;
	editingId: string | null;
	draft: LogSink | null;
	rawMode: boolean;
	rawText: string;
	busy: boolean;
	msg: Msg | null;
	testResult: TestResult | null;
	setDraft: SetDraft;
	setMsg: (m: Msg | null) => void;
	setRawMode: (f: (m: boolean) => boolean) => void;
	setRawText: (t: string) => void;
	onToggle: (sink: LogSink) => void;
	onEdit: (sink: LogSink) => void;
	onRemove: (id: string) => void;
	onStart: (t: SinkType) => void;
	onSave: () => void;
	onTest: () => void;
	onCancel: () => void;
}

function SinkList({
	data,
	busy,
	onToggle,
	onEdit,
	onRemove,
}: Pick<PanelBodyProps, "data" | "busy" | "onToggle" | "onEdit" | "onRemove">) {
	const statusBySinkId = useMemo<Map<string, SinkCursor>>(
		() => new Map(data.status.map((s) => [s.sink_id, s])),
		[data],
	);
	return (
		<div className="space-y-1.5">
			{data.sinks.map((sink) => (
				<SinkRow
					key={sink.id}
					sink={sink}
					status={statusBySinkId.get(sink.id)}
					busy={busy}
					onToggle={onToggle}
					onEdit={onEdit}
					onRemove={onRemove}
				/>
			))}
		</div>
	);
}

function PanelBody(p: PanelBodyProps) {
	const { data, editingId, draft } = p;
	return (
		<div className="border-t border-[var(--color-line-1)] px-3 py-3 space-y-3">
			<p className="text-[11px] text-[var(--color-fg-3)] leading-relaxed">
				Forward every audit event to your SIEM or log lake. Each destination
				has its own filter + payload template — edit the JSON directly to
				map fields to whatever shape your destination expects.
			</p>

			{data.sinks.length > 0 && (
				<SinkList
					data={data}
					busy={p.busy}
					onToggle={p.onToggle}
					onEdit={p.onEdit}
					onRemove={p.onRemove}
				/>
			)}

			{editingId === null && (
				<AddDestinationRow types={data.sinkTypes ?? []} onStart={p.onStart} />
			)}

			{editingId !== null && draft && (
				<SinkEditor
					editingId={editingId}
					draft={draft}
					rawMode={p.rawMode}
					rawText={p.rawText}
					busy={p.busy}
					msg={p.msg}
					testResult={p.testResult}
					setDraft={p.setDraft}
					setMsg={p.setMsg}
					setRawMode={p.setRawMode}
					setRawText={p.setRawText}
					onSave={p.onSave}
					onTest={p.onTest}
					onCancel={p.onCancel}
				/>
			)}
		</div>
	);
}

export function AuditSinksPanel(): React.ReactElement {
	const [data, setData] = useState<SinksResponse | null>(null);
	const [open, setOpen] = useState(false);
	const [editingId, setEditingId] = useState<string | null>(null);
	const [draft, setDraft] = useState<LogSink | null>(null);
	const [rawMode, setRawMode] = useState(false);
	const [rawText, setRawText] = useState("");
	const [busy, setBusy] = useState(false);
	const [msg, setMsg] = useState<Msg | null>(null);
	const [testResult, setTestResult] = useState<TestResult | null>(null);

	const refresh = useCallback(async (): Promise<void> => {
		const next = await fetchSinks();
		if (next !== undefined) setData(next);
	}, []);

	useEffect(() => {
		void refresh();
	}, [refresh]);

	const openEditor = (sink: LogSink, working: LogSink): void => {
		setEditingId(sink.id);
		setDraft(working);
		setRawMode(false);
		setRawText(JSON.stringify(sink, null, 2));
		setMsg(null);
		setTestResult(null);
	};

	const startNew = (type: SinkType): void => {
		if (!data) return;
		const stub = newSinkStub(type, data.starterTemplates[type]);
		openEditor(stub, stub);
	};

	const startEdit = (sink: LogSink): void => {
		openEditor(sink, JSON.parse(JSON.stringify(sink)) as LogSink);
	};

	const cancelEdit = (): void => {
		setEditingId(null);
		setDraft(null);
		setRawMode(false);
		setRawText("");
		setMsg(null);
		setTestResult(null);
	};

	const effectiveSink = (): LogSink | null =>
		rawMode ? parseRawSink(rawText) : draft;

	const ctl: ActionCtl = {
		setBusy,
		setMsg,
		setTestResult,
		refresh,
		cancelEdit,
	};

	const sinkOrReport = (): LogSink | null => {
		const sink = effectiveSink();
		if (!sink) setMsg({ kind: "err", text: "JSON is invalid" });
		return sink;
	};

	const save = async (): Promise<void> => {
		const sink = sinkOrReport();
		if (sink) await saveSink(sink, ctl);
	};

	const remove = (id: string): Promise<void> => removeSink(id, ctl);

	const test = async (): Promise<void> => {
		const sink = sinkOrReport();
		if (sink) await testSinkAction(sink, ctl);
	};

	const toggleEnabled = (sink: LogSink): Promise<void> =>
		toggleSink(sink, ctl);

	if (!data) return <></>;

	return (
		<div className="rounded-sm border border-[var(--color-line-1)] bg-[var(--color-surface-1)]">
			<PanelHeader
				sinks={data.sinks}
				open={open}
				onToggle={() => setOpen((o) => !o)}
			/>

			{open && (
				<PanelBody
					data={data}
					editingId={editingId}
					draft={draft}
					rawMode={rawMode}
					rawText={rawText}
					busy={busy}
					msg={msg}
					testResult={testResult}
					setDraft={setDraft}
					setMsg={setMsg}
					setRawMode={setRawMode}
					setRawText={setRawText}
					onToggle={toggleEnabled}
					onEdit={startEdit}
					onRemove={remove}
					onStart={startNew}
					onSave={save}
					onTest={test}
					onCancel={cancelEdit}
				/>
			)}
		</div>
	);
}
