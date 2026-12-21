import {useMemo, useState} from "react";
import {AllowlistManager} from "../components/AllowlistManager";
import {
	ClickSpark,
	CountUp,
	ElectricBorder,
	Noise,
	SpotlightCard,
} from "../components/bits";
import {Button} from "../components/ui/button";
import {Card, CardContent} from "../components/ui/card";
import {Input} from "../components/ui/field";
import {Eyebrow, SectionHeader} from "../components/ui/section-header";
import {
	Table,
	TableBody,
	TableCell,
	TableHead,
	TableHeader,
	TableRow,
} from "../components/ui/table";
import {Toggle} from "../components/ui/toggle";
import {useFetch} from "../hooks/useFetch";
import {useSseEvents} from "../hooks/useSseEvents";
import {csrfHeaders} from "../lib/csrf";
import {displayFromIpRule} from "../lib/ip-pattern";
import {
	type GateRuleLike,
	gateRuleIsPresent,
} from "../lib/network-policy";
import {
	addIpAction,
	type RuleScope,
	revokeIpAction,
	toggleGateAction,
} from "../lib/trusted-hosts-actions";
import {roleLimit, useCan, useRoleDisabled} from "../lib/whoami";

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

interface IpRow {
	ruleId: string;
	file: string;
	scope: RuleScope;
	address: string;
	enabled: boolean;
}

type IpCondition = {field: string; operator: string; value: string; negate?: boolean};
type IpRuleShape = {groups?: {conditions?: IpCondition[]}[]};

function ipRowsOfRuleset(rs: Ruleset, scope: RuleScope): IpRow[] {
	const out: IpRow[] = [];
	for (const r of rs.rules ?? []) {
		if (r.target !== "network") continue;
		if (String(r.decision).toLowerCase() !== "allow") continue;
		const address = displayFromIpRule(r as IpRuleShape);
		if (!address) continue;
		out.push({
			ruleId: r.id,
			file: rs.file,
			scope,
			address,
			enabled: r.enabled,
		});
	}
	return out;
}

function buildIpRows(data: RulesPayload | null, userData: RulesPayload | null): IpRow[] {
	const sources: [RuleScope, RulesPayload | null][] = [
		["user", userData],
		["project", data],
	];
	const out: IpRow[] = [];
	for (const [scope, payload] of sources) {
		for (const rs of payload?.rulesets ?? []) {
			out.push(...ipRowsOfRuleset(rs, scope));
		}
	}
	out.sort((a, b) => a.address.localeCompare(b.address));
	return out;
}

function IpTableRow({row, onRevoke}: {row: IpRow; onRevoke: (row: IpRow) => void}) {
	const locked = useRoleDisabled("rules_write", false);
	return (
		<TableRow>
			<TableCell className="font-mono">
				{row.address}
				{!row.enabled && (
					<span className="ml-2 text-xs text-[var(--ds-text-secondary)]">
						(disabled)
					</span>
				)}
			</TableCell>
			<TableCell>
				<span className="text-xs uppercase text-[var(--ds-text-secondary)]">
					manual
				</span>
			</TableCell>
			<TableCell className="text-right">
				<span className="inline-block">
					<ClickSpark sparkColor="var(--ds-decision-block)">
						<Button
							type="button"
							variant="secondary"
							size="sm"
							disabled={locked}
							title={roleLimit("rules_write")}
							onClick={() => onRevoke(row)}
						>
							Revoke
						</Button>
					</ClickSpark>
				</span>
			</TableCell>
		</TableRow>
	);
}

function IpTable({
	rows,
	loading,
	onRevoke,
}: {
	rows: IpRow[];
	loading: boolean;
	onRevoke: (row: IpRow) => void;
}) {
	if (rows.length === 0 && loading) {
		return (
			<p role="status" aria-busy="true" className="text-sm text-[var(--ds-text-secondary)] py-2">
				Loading allowed addresses…
			</p>
		);
	}
	if (rows.length === 0) {
		return (
			<div className="relative overflow-hidden rounded-[var(--ss-radius-md)]">
				<Noise patternAlpha={5} />
				<p className="relative z-10 text-sm text-[var(--ds-text-secondary)] py-2">
					No IP addresses are auto-allowed yet.
				</p>
			</div>
		);
	}
	return (
		<Table>
			<TableHeader>
				<TableRow>
					<TableHead>Address</TableHead>
					<TableHead>Type</TableHead>
					<TableHead />
				</TableRow>
			</TableHeader>
			<TableBody>
				{rows.map((r) => (
					<IpTableRow
						key={`${r.scope}::${r.file}::${r.ruleId}`}
						row={r}
						onRevoke={onRevoke}
					/>
				))}
			</TableBody>
		</Table>
	);
}

interface IpAddFormProps {
	input: string;
	setInput: (value: string) => void;
	busy: boolean;
	msg: string;
	onAdd: () => void;
}

function IpAddForm({input, setInput, busy, msg, onAdd}: IpAddFormProps) {
	const locked = useRoleDisabled("rules_write", busy);
	return (
		<div className="flex flex-wrap items-center gap-2 mt-3">
			<Input
				controlSize="sm"
				value={input}
				onChange={(e) => setInput(e.target.value)}
				onKeyDown={(e) => {
					if (e.key === "Enter") onAdd();
				}}
				placeholder="192.168.1.10 or 2001:db8::1"
				aria-label="IP address to allow"
				className="flex-1 min-w-[180px] w-auto font-mono"
			/>
			<Button
				type="button"
				variant="secondary"
				size="sm"
				disabled={locked}
				title={roleLimit("rules_write")}
				onClick={onAdd}
			>
				Allow IP
			</Button>
			{msg && (
				<span className="text-sm text-[var(--ds-text-secondary)]">{msg}</span>
			)}
		</div>
	);
}

function AllowedIpsIntro() {
	return (
		<p className="text-sm text-[var(--ds-text-secondary)] mt-1 mb-3">
			Exact IPv4 or IPv6 addresses your agents may reach without a prompt.
			Enter a bare address like{" "}
			<span className="font-mono text-[var(--ds-text-primary)]">192.168.1.10</span>{" "}
			or{" "}
			<span className="font-mono text-[var(--ds-text-primary)]">2001:db8::1</span>.
			CIDR ranges and wildcards are not supported — add each address individually.
		</p>
	);
}

function AllowedIps({
	data,
	userData,
	refetch,
	loading,
}: {
	data: RulesPayload | null;
	userData: RulesPayload | null;
	refetch: () => void;
	loading: boolean;
}) {
	const [input, setInput] = useState("");
	const [msg, setMsg] = useState("");
	const [busy, setBusy] = useState(false);

	const rows = useMemo<IpRow[]>(() => buildIpRows(data, userData), [data, userData]);

	async function revokeIp(row: IpRow) {
		setMsg("");
		const res = await revokeIpAction({
			file: row.file,
			ruleId: row.ruleId,
			scope: row.scope,
			fetchFn: (url, init) => fetch(url, init),
			headers: csrfHeaders(),
		});
		setMsg(res.message);
		if (res.ok) refetch();
	}

	async function addIp() {
		setBusy(true);
		setMsg("");
		const res = await addIpAction({
			rawInput: input,
			existingDisplays: rows.map((r) => r.address),
			fetchFn: (url, init) => fetch(url, init),
			headers: csrfHeaders(),
		});
		setBusy(false);
		setMsg(res.message);
		if (res.ok) {
			setInput("");
			refetch();
		}
	}

	return (
		<SpotlightCard className="!rounded-sm !border-0 !bg-transparent !p-0">
		<section aria-label="Allowed IP addresses">
		<Card>
			<CardContent>
			<Eyebrow role="heading" aria-level={2}>
				allowed ip addresses · network
				{rows.length > 0 && (
					<span className="ml-1.5 font-mono text-[var(--ds-text-muted)] normal-case tracking-normal">
						(<CountUp to={rows.length} duration={0.4} />)
					</span>
				)}
			</Eyebrow>
			<AllowedIpsIntro />
			<IpTable rows={rows} loading={loading} onRevoke={revokeIp} />
			<IpAddForm input={input} setInput={setInput} busy={busy} msg={msg} onAdd={addIp} />
			</CardContent>
		</Card>
		</section>
		</SpotlightCard>
	);
}

const GATE_FILE = "network-gates.rules";

interface GateToggleProps {
	label: string;
	description: string;
	active: boolean;
	busy: boolean;
	onToggle: () => void;
}

function GateToggle({label, description, active, busy, onToggle}: GateToggleProps) {
	const canWrite = useCan("rules_write");
	const canSync = useCan("config_admin");
	const limit = roleLimit(canWrite ? "config_admin" : "rules_write");
	return (
		<div className="flex items-start gap-3 py-2.5 border-t border-[var(--ds-border-subtle)] first:border-t-0">
			<Toggle
				checked={active}
				disabled={busy || !canWrite || !canSync}
				onChange={() => onToggle()}
				label={label}
				title={limit}
			/>
			<div className="flex flex-col gap-0.5">
				<span className="text-sm font-medium leading-tight">{label}</span>
				<span className="text-sm text-[var(--ds-text-secondary)]">{description}</span>
			</div>
		</div>
	);
}

function flattenGateRules(data: RulesPayload | null): GateRuleLike[] {
	const out: GateRuleLike[] = [];
	for (const rs of data?.rulesets ?? []) {
		for (const r of rs.rules ?? []) {
			out.push({id: r.id, enabled: r.enabled});
		}
	}
	return out;
}

interface UnlistedHostPolicyProps {
	domainGateOn: boolean;
	ipGateOn: boolean;
	domainBusy: boolean;
	ipBusy: boolean;
	gateMsg: string;
	onToggle: (kind: "domains" | "ips", currentlyOn: boolean) => void;
}

function UnlistedHostPolicy(props: UnlistedHostPolicyProps) {
	const {domainGateOn, ipGateOn, domainBusy, ipBusy, gateMsg, onToggle} = props;
	return (
		<ElectricBorder
			color={
				domainGateOn || ipGateOn
					? "var(--ds-decision-ask)"
					: "var(--ds-border-strong)"
			}
			borderRadius={10}
			chaos={0.05}
		>
		<section aria-label="Un-listed host policy">
		<Card>
		<CardContent>
			<Eyebrow role="heading" aria-level={2} className="mb-2">
				un-listed host policy · network
			</Eyebrow>
			<p className="text-sm text-[var(--ds-text-secondary)] mb-3">
				When enabled, network requests to hosts not in your allowlist above
				will be <strong>prompted for your approval</strong> instead of
				proceeding silently. Both toggles are off by default — traffic is
				ungated unless you opt in.
			</p>

			<GateToggle
				label="Ask before reaching un-listed domains"
				description="Any network request to a hostname not in your Allowed Domains list will pause and ask for approval."
				active={domainGateOn}
				busy={domainBusy}
				onToggle={() => onToggle("domains", domainGateOn)}
			/>
			<GateToggle
				label="Ask before reaching un-listed IP addresses"
				description="Any network request to an IP address not in your Allowed IPs list will pause and ask for approval."
				active={ipGateOn}
				busy={ipBusy}
				onToggle={() => onToggle("ips", ipGateOn)}
			/>

			{gateMsg && (
				<p className="mt-2 text-sm text-[var(--ds-text-secondary)]">
					{gateMsg}
				</p>
			)}
		</CardContent>
		</Card>
		</section>
		</ElectricBorder>
	);
}

export function TrustedHostsPage() {
	const counters = useSseEvents(["rules-changed"]);
	const {data, refetch, error} = useFetch<RulesPayload>("/api/json/rules?view=network", [
		counters["rules-changed"],
	]);
	const {data: userData, refetch: refetchUser, error: userError} = useFetch<RulesPayload>(
		"/api/json/rules?scope=user&view=network",
		[counters["rules-changed"]],
	);
	const listLoading = (data === null && !error) || (userData === null && !userError);
	function refetchAll() {
		refetch();
		refetchUser();
	}

	const allRules = useMemo<GateRuleLike[]>(() => flattenGateRules(data), [data]);

	const domainGateOn = gateRuleIsPresent(allRules, "domains");
	const ipGateOn = gateRuleIsPresent(allRules, "ips");

	const [domainBusy, setDomainBusy] = useState(false);
	const [ipBusy, setIpBusy] = useState(false);
	const [gateMsg, setGateMsg] = useState("");

	function gatesFileContent(): string {
		return (
			(data?.rulesets ?? []).find((rs) => rs.file === GATE_FILE)?.content ?? ""
		);
	}

	async function toggleGate(kind: "domains" | "ips", currentlyOn: boolean) {
		const setBusy = kind === "domains" ? setDomainBusy : setIpBusy;
		setBusy(true);
		setGateMsg("");
		const res = await toggleGateAction({
			kind,
			currentlyOn,
			gateFileContent: gatesFileContent(),
			fetchFn: (url, init) => fetch(url, init),
			headers: csrfHeaders(),
		});
		setBusy(false);
		setGateMsg(res.message);
		if (res.ok) refetch();
	}

	return (
		<div className="flex flex-col gap-4 p-4 max-w-2xl">
			<SectionHeader level={1} title="Network" />
			<p className="text-sm text-[var(--ds-text-secondary)] -mt-2">
				Manage the hosts your agents are allowed to reach and control how
				un-listed traffic is handled.
			</p>

			<AllowlistManager />

			<AllowedIps data={data} userData={userData} refetch={refetchAll} loading={listLoading} />

			<UnlistedHostPolicy
				domainGateOn={domainGateOn}
				ipGateOn={ipGateOn}
				domainBusy={domainBusy}
				ipBusy={ipBusy}
				gateMsg={gateMsg}
				onToggle={toggleGate}
			/>
		</div>
	);
}
