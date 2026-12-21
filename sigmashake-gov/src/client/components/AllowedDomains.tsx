import {useMemo, useState} from "react";
import {useFetch} from "../hooks/useFetch";
import {useSseEvents} from "../hooks/useSseEvents";
import {csrfHeaders} from "../lib/csrf";
import {
	type BatchResultLike,
	type DomainRowLike,
	batchResultProblem,
	buildBatchBody,
	httpFailureText,
	domainListView,
	isAlreadyAllowed,
	makeId,
} from "../lib/allowlist-manager-state";
import {
	DOMAIN_ALLOW_OVERRIDE_PRIORITY,
	type DomainPattern,
	type RuleLike,
	displayFromRule,
	domainInputRefusal,
	parseDomainInput,
	parseDomainShape,
} from "../lib/domain-pattern";
import { BuiltinOwnedRows, decodeBuiltinRows } from "./BuiltinOwnedRows";
import { roleLimit, useRoleDisabled } from "../lib/whoami";
import { Button } from "./ui/button";
import { Checkbox } from "./ui/check";
import { Input } from "./ui/field";
import { Eyebrow } from "./ui/section-header";
import { TagPill } from "./ui/tag-pill";
import {
	Table,
	TableBody,
	TableCell,
	TableHead,
	TableHeader,
	TableRow,
} from "./ui/table";

interface RuleCondition {
	field: string;
	operator: string;
	value: string;
	negate?: boolean;
}
interface RuleGroup {
	conditions?: RuleCondition[];
}
interface FullRule {
	id: string;
	decision: string;
	target: string;
	enabled: boolean;
	priority?: number;
	groups?: RuleGroup[];
}
interface Ruleset {
	file: string;
	content?: string;
	rules?: FullRule[];
}
interface RulesPayload {
	rulesets?: Ruleset[];
}

interface AllowlistWireEntry {
	ruleId: string;
	kind: string;
	display: string;
	wildcard: boolean;
	override: boolean;
	enabled: boolean;
}
interface AllowlistPayload {
	entries?: AllowlistWireEntry[];
	builtin?: unknown;
}
interface BatchResponse {
	results?: BatchResultLike[];
}

interface DomainRow extends DomainRowLike {
	file: string;
	wildcard: boolean;
	dontAsk: boolean;
	enabled: boolean;
}

function addRefusalText(input: string): string {
	return domainInputRefusal(input) ?? "Enter a domain like api.example.com or *.example.com";
}

function errorText(e: unknown): string {
	return e instanceof Error ? e.message : String(e);
}

function networkAllowRows(data: RulesPayload | null): DomainRow[] {
	const out: DomainRow[] = [];
	for (const rs of data?.rulesets ?? []) {
		for (const r of rs.rules ?? []) {
			if (r.target !== "network") continue;
			if (String(r.decision).toLowerCase() !== "allow") continue;
			const domain = displayFromRule(r as RuleLike) || r.id;
			out.push({
				ruleId: r.id,
				file: rs.file,
				domain,
				wildcard: domain.startsWith("*."),
				dontAsk: r.id.startsWith("autopilot-allow-"),
				enabled: r.enabled,
				override: (r.priority ?? 0) >= DOMAIN_ALLOW_OVERRIDE_PRIORITY,
			});
		}
	}
	return out;
}

function allowlistRows(
	allowlist: AllowlistPayload | null,
	seen: Set<string>,
): DomainRow[] {
	const out: DomainRow[] = [];
	for (const e of allowlist?.entries ?? []) {
		if (e.kind !== "domain" || seen.has(e.ruleId)) continue;
		out.push({
			ruleId: e.ruleId,
			file: "",
			domain: e.display,
			wildcard: e.wildcard,
			dontAsk: false,
			enabled: e.enabled,
			override: e.override,
		});
	}
	return out;
}

function buildDomainRows(
	data: RulesPayload | null,
	allowlist: AllowlistPayload | null,
): DomainRow[] {
	const out = networkAllowRows(data);
	const seen = new Set(out.map((r) => r.ruleId));
	out.push(...allowlistRows(allowlist, seen));
	out.sort((a, b) => a.domain.localeCompare(b.domain));
	return out;
}

async function mirrorToClient(p: DomainPattern, op: "add" | "remove") {
	try {
		await fetch("/api/allowed-domains/webfetch", {
			method: "POST",
			headers: {"Content-Type": "application/json", ...csrfHeaders()},
			body: JSON.stringify({base: p.base, wildcard: p.wildcard, op}),
		});
	} catch {
	}
}

interface DomainActions {
	setMsg: (msg: string) => void;
	refresh: () => void;
}

async function revokeDomain(row: DomainRow, actions: DomainActions) {
	actions.setMsg("");
	try {
		const res = await fetch("/api/rules/delete", {
			method: "POST",
			headers: {
				"Content-Type": "application/json",
				"X-SSG-Human-Confirm": "1",
				...csrfHeaders(),
			},
			body: JSON.stringify(
				row.file ? {file: row.file, ruleId: row.ruleId} : {ruleId: row.ruleId},
			),
		});
		if (!res.ok) throw new Error(await httpFailureText(res));
		const parsed = parseDomainShape(row.domain);
		if (parsed) void mirrorToClient(parsed, "remove");
		actions.refresh();
	} catch (e) {
		actions.setMsg(`Could not revoke: ${errorText(e)}`);
	}
}

type AddPlan =
	| {error: string}
	| {error?: undefined; parsed: DomainPattern; body: unknown};

function planAdd(input: string, rows: DomainRow[], override: boolean): AddPlan {
	const parsed = parseDomainInput(input);
	if (!parsed) return {error: addRefusalText(input)};
	if (isAlreadyAllowed(rows, parsed, override)) {
		return {error: `${parsed.display} is already allowed`};
	}
	const batch = buildBatchBody([
		{
			id: makeId(),
			entry: {kind: "domain", value: parsed.display, wildcard: parsed.wildcard},
			checked: true,
			override,
		},
	]);
	if (!batch.ok) return {error: batch.error};
	return {parsed, body: batch.body};
}

async function postAdd(
	plan: {parsed: DomainPattern; body: unknown},
	actions: DomainActions,
): Promise<boolean> {
	const res = await fetch("/api/allowlist/batch", {
		method: "POST",
		headers: {"Content-Type": "application/json", ...csrfHeaders()},
		body: JSON.stringify(plan.body),
	});
	if (!res.ok) throw new Error(await httpFailureText(res));
	const json = (await res.json()) as BatchResponse;
	const problem = batchResultProblem(json.results?.[0]);
	if (problem) {
		actions.setMsg(`Could not add: ${problem}`);
		actions.refresh();
		return false;
	}
	void mirrorToClient(plan.parsed, "add");
	return true;
}

function DomainRowView({
	row: r,
	onRevoke,
}: {
	row: DomainRow;
	onRevoke: (row: DomainRow) => void;
}) {
	const locked = useRoleDisabled("rules_write", false);
	return (
		<TableRow>
			<TableCell className="font-mono">
				{r.domain}
				{r.wildcard && (
					<TagPill
						label="wildcard"
						className="ml-2"
						title="Matches this domain and every subdomain"
					/>
				)}
				{!r.enabled && (
					<span className="ml-2 text-[10px] text-[var(--ds-text-muted)]">
						(disabled)
					</span>
				)}
			</TableCell>
			<TableCell>
				{r.dontAsk ? (
					<span className="text-[10px] uppercase font-bold text-[var(--ds-decision-ask)]">
						don't-ask-again
					</span>
				) : (
					<span className="text-[10px] uppercase text-[var(--ds-text-muted)]">
						manual
					</span>
				)}
			</TableCell>
			<TableCell className="text-right">
				<Button
					type="button"
					variant="secondary" size="sm"
					disabled={locked}
					title={roleLimit("rules_write")}
					onClick={() => onRevoke(r)}
				>
					Revoke
				</Button>
			</TableCell>
		</TableRow>
	);
}

function DomainTable({
	rows,
	onRevoke,
}: {
	rows: DomainRow[];
	onRevoke: (row: DomainRow) => void;
}) {
	return (
		<Table>
			<TableHeader>
				<TableRow>
					<TableHead>Domain</TableHead>
					<TableHead>Source</TableHead>
					<TableHead />
				</TableRow>
			</TableHeader>
			<TableBody>
				{rows.map((r) => (
					<DomainRowView
						key={`${r.file}::${r.ruleId}`}
						row={r}
						onRevoke={onRevoke}
					/>
				))}
			</TableBody>
		</Table>
	);
}

function DomainIntro() {
	return (
		<p className="text-xs text-[var(--ds-text-muted)] mt-1 mb-3">
			Domains your agents may reach without a prompt. Use{" "}
			<span className="font-mono text-[var(--ds-text-secondary)]">*.example.com</span>{" "}
			to allow every subdomain. Ones tagged{" "}
			<span className="text-[var(--ds-decision-ask)] font-mono">don't-ask-again</span> were
			captured when you chose “always allow / don't ask again” — review and
			revoke any you didn't mean to keep.
		</p>
	);
}

function OverrideCheckbox({
	override,
	setOverride,
}: {
	override: boolean;
	setOverride: (v: boolean) => void;
}) {
	return (
		<Checkbox
			checked={override}
			onChange={(e) => setOverride(e.target.checked)}
			labelClassName="mt-2 flex items-start select-none"
			className="mt-0.5"
			label={
				<span className="text-xs text-[var(--ds-text-secondary)]">
					Override existing block/ask rules for this domain
					<span className="block text-[var(--ds-text-muted)] mt-0.5">
						Raises this allow above blocking rules — including security guards like the
						support-diagnostics redaction. Use only for domains you fully trust.
					</span>
				</span>
			}
		/>
	);
}

function AddDomainRow({
	input,
	setInput,
	busy,
	msg,
	onAdd,
}: {
	input: string;
	setInput: (v: string) => void;
	busy: boolean;
	msg: string;
	onAdd: () => void;
}) {
	const locked = useRoleDisabled("approve", busy);
	return (
		<div className="flex flex-wrap items-center gap-2 mt-3">
			<Input
				value={input}
				onChange={(e) => setInput(e.target.value)}
				onKeyDown={(e) => {
					if (e.key === "Enter" && !locked) onAdd();
				}}
				placeholder="api.example.com or *.example.com"
				aria-label="Domain to allow"
				controlSize="sm"
				className="flex-1 min-w-[180px] w-auto font-mono"
			/>
			<Button
				type="button"
				variant="secondary" size="sm"
				disabled={locked}
				title={roleLimit("approve")}
				onClick={onAdd}
			>
				Allow domain
			</Button>
			{msg && (
				<span className="text-xs text-[var(--ds-text-muted)] font-mono">
					{msg}
				</span>
			)}
		</div>
	);
}

export function AllowedDomains() {
	const counters = useSseEvents(["rules-changed"]);
	const {data, error, refetch} = useFetch<RulesPayload>("/api/json/rules", [
		counters["rules-changed"],
	]);
	const {
		data: allowlist,
		error: allowlistError,
		refetch: refetchAllowlist,
	} = useFetch<AllowlistPayload>("/api/json/allowlist", [
		counters["rules-changed"],
	]);
	const [input, setInput] = useState("");
	const [override, setOverride] = useState(false);
	const [msg, setMsg] = useState("");
	const [busy, setBusy] = useState(false);

	const rows = useMemo<DomainRow[]>(
		() => buildDomainRows(data, allowlist),
		[data, allowlist],
	);

	const view = domainListView(
		{loaded: data !== null, error},
		{loaded: allowlist !== null, error: allowlistError},
		rows.length,
	);

	const actions: DomainActions = {
		setMsg,
		refresh: () => {
			refetch();
			refetchAllowlist();
		},
	};

	async function addDomain() {
		const plan = planAdd(input, rows, override);
		if (plan.error !== undefined) {
			setMsg(plan.error);
			return;
		}
		setBusy(true);
		setMsg("");
		try {
			if (await postAdd(plan, actions)) {
				setInput("");
				setOverride(false);
				setMsg(`Allowed ${plan.parsed.display}`);
				actions.refresh();
			}
		} catch (e) {
			setMsg(`Could not add: ${errorText(e)}`);
		} finally {
			setBusy(false);
		}
	}

	return (
		<section
			aria-label="Allowed domains"
			className="rounded-sm border border-[var(--ds-line-faint)] bg-[var(--ds-bg-surface)]/60 p-3"
		>
			<Eyebrow as="h2">allowed domains · network</Eyebrow>
			<DomainIntro />
			<BuiltinOwnedRows rows={decodeBuiltinRows(allowlist)} />

			{view.note && (rows.length > 0 || view.empty !== view.note) && (
				<p className="text-xs text-[var(--color-fg-3)] font-mono mb-2">
					{view.note}
				</p>
			)}
			{rows.length === 0 ? (
				<p className="text-xs text-[var(--ds-text-muted)] font-mono">
					{view.empty}
				</p>
			) : (
				<DomainTable rows={rows} onRevoke={(r) => revokeDomain(r, actions)} />
			)}

			<AddDomainRow
				input={input}
				setInput={setInput}
				busy={busy}
				msg={msg}
				onAdd={addDomain}
			/>
			<OverrideCheckbox override={override} setOverride={setOverride} />
		</section>
	);
}
