import { toneTextStyle } from "../components/ui/tone";
import { useCallback, useLayoutEffect, useState } from "react";
import { ClickSpark } from "../components/bits";
import { Alert } from "../components/ui/alert";
import { Button } from "../components/ui/button";
import { Card, CardContent, CardHeader } from "../components/ui/card";
import { CodeBlock } from "../components/ui/code-block";
import { Eyebrow } from "../components/ui/section-header";
import { csrfHeaders } from "../lib/csrf";
import { populateGovernedTerminal } from "../lib/terminalExec";
import { roleLimit, useCan } from "../lib/whoami";
import {
	backendDisplay,
	commandCardsForPayload,
	enabledBadge,
	firewallAuthStamp,
	forgetFirewallStatus,
	keepFirewallStatus,
	keptFirewallStatus,
	parseFirewallStatusPayload,
	statusBadge,
	type FirewallCommandCard,
	type FirewallStatusPayload,
} from "./firewallModel";

function goToTerminalSession(sessionId: string) {
	history.pushState(null, "", `/terminal?session=${encodeURIComponent(sessionId)}`);
	window.dispatchEvent(new PopStateEvent("popstate"));
}

type PageStatus = "loading" | "ok" | "network-error";

async function firewallFetch(path: string, init?: RequestInit): Promise<Response> {
	return fetch(`/api/json/security/firewall${path}`, {
		...init,
		headers: { ...csrfHeaders(), ...(init?.headers ?? {}) },
	});
}

function Badge({ label, colorVar }: { label: string; colorVar: string }) {
	return (
		<span className="text-[11px] font-medium" style={toneTextStyle(colorVar)}>
			{label}
		</span>
	);
}

type FirewallOutcome =
	| { status: "ok"; data: FirewallStatusPayload | null }
	| { status: "network-error" };

async function loadFirewallStatus(): Promise<FirewallOutcome> {
	const stamp = firewallAuthStamp();
	try {
		const res = await firewallFetch("");
		const body: unknown = await res.json().catch(() => null);
		const data = parseFirewallStatusPayload(body);
		if (res.ok && data !== null) keepFirewallStatus(data, Date.now(), stamp);
		else forgetFirewallStatus();
		return { status: "ok", data };
	} catch {
		forgetFirewallStatus();
		return { status: "network-error" };
	}
}

function useFirewallStatus() {
	const [kept] = useState(() => keptFirewallStatus());
	const [status, setStatus] = useState<PageStatus>(kept ? "ok" : "loading");
	const [data, setData] = useState<FirewallStatusPayload | null>(kept);

	const refresh = useCallback(async () => {
		const outcome = await loadFirewallStatus();
		if (outcome.status === "ok") {
			setData(outcome.data);
			setStatus("ok");
		} else {
			setStatus("network-error");
			setData(null);
		}
	}, []);

	useLayoutEffect(() => {
		void refresh();
	}, [refresh]);

	return { status, data, refresh };
}

function FirewallRoot({ children }: { children: React.ReactNode }) {
	return <div className="flex flex-col gap-4 p-4 max-w-2xl">{children}</div>;
}

function BackendRow({ data }: { data: FirewallStatusPayload }) {
	const eBadge = enabledBadge(data.enabled);
	return (
		<div className="flex items-center justify-between gap-3">
			<div className="flex flex-col gap-0.5">
				<span className="text-[12px] font-medium text-[var(--color-fg-1)]">
					Backend: {backendDisplay(data.backend)}
				</span>
				{data.summary && (
					<span className="text-[11px] text-[var(--color-fg-4)]">
						{data.summary}
					</span>
				)}
			</div>
			{eBadge && <Badge label={eBadge.label} colorVar={eBadge.colorVar} />}
		</div>
	);
}

function NetworkErrorNotice({ onRetry }: { onRetry: () => void }) {
	return (
		<>
			<Alert tone="warn">
				Could not reach the ssg daemon on this origin — is `ssg serve` running?
				Command cards below still show suggested host commands.
			</Alert>
			<Button variant="secondary" size="sm" onClick={onRetry}>
				Retry
			</Button>
		</>
	);
}

const DEFAULT_NOTE =
	"SSG does not manage the host firewall. Click a card to populate the governed terminal, then press Enter yourself.";

interface StatusCardProps {
	status: PageStatus;
	data: FirewallStatusPayload | null;
	msg: string;
	onRetry: () => void;
}

function StatusNote({ loading, note }: { loading: boolean; note: string }) {
	return (
		<p
			className="text-[12px] text-[var(--color-fg-3)]"
			role={loading ? "status" : undefined}
			aria-busy={loading ? true : undefined}
		>
			{loading ? "Loading firewall command cards…" : note}
		</p>
	);
}

function FirewallStatusCard({ status, data, msg, onRetry }: StatusCardProps) {
	const sBadge = data ? statusBadge(data.status) : null;
	return (
		<Card>
			<CardHeader>
				<Eyebrow>Firewall</Eyebrow>
				{sBadge && <Badge label={sBadge.label} colorVar={sBadge.colorVar} />}
			</CardHeader>
			<CardContent className="flex flex-col gap-3">
				<StatusNote
					loading={status === "loading"}
					note={data?.note || DEFAULT_NOTE}
				/>
				{status === "network-error" && <NetworkErrorNotice onRetry={onRetry} />}
				{data && <BackendRow data={data} />}
				{msg && <p className="text-[11px] text-[var(--color-fg-3)]">{msg}</p>}
			</CardContent>
		</Card>
	);
}

function CommandCardRow({ card, busy, onOpen }: { card: FirewallCommandCard; busy: boolean; onOpen: (card: FirewallCommandCard) => void }) {
	return (
		<Card className="gap-1.5 p-2">
			<div className="flex items-start justify-between gap-2">
				<div className="flex flex-col gap-0.5 min-w-0">
					<span className="text-[12px] font-medium text-[var(--color-fg-1)]">
						{card.title}
					</span>
					<span className="text-[11px] text-[var(--color-fg-4)]">
						{card.description}
					</span>
				</div>
				<ClickSpark sparkColor="var(--ds-decision-allow)">
					<Button
						variant="primary"
						size="sm"
						disabled={busy}
						title={roleLimit("exec")}
						onClick={() => onOpen(card)}
					>
						Open in terminal
					</Button>
				</ClickSpark>
			</div>
			<CodeBlock className="text-[11px] break-all whitespace-pre-wrap">
				{card.command}
			</CodeBlock>
		</Card>
	);
}

function CommandCardsCard({ cards, busy, onOpen }: { cards: FirewallCommandCard[]; busy: boolean; onOpen: (card: FirewallCommandCard) => void }) {
	return (
		<Card>
			<CardHeader>
				<Eyebrow>Command cards</Eyebrow>
				<span className="caption text-[var(--color-fg-3)]">
					Opens the ssg terminal with the command populated. You press Enter.
				</span>
			</CardHeader>
			<CardContent className="flex flex-col gap-2">
				{cards.map((card) => (
					<CommandCardRow key={card.id} card={card} busy={busy} onOpen={onOpen} />
				))}
			</CardContent>
		</Card>
	);
}

export function FirewallPage() {
	const { status, data, refresh } = useFirewallStatus();
	const [busy, setBusy] = useState(false);
	const [msg, setMsg] = useState("");
	const canExec = useCan("exec");

	const openCard = useCallback(async (card: FirewallCommandCard) => {
		if (!canExec) return;
		setBusy(true);
		setMsg("");
		const result = await populateGovernedTerminal(
			card.command,
			`Firewall: ${card.title}`,
			csrfHeaders(),
		);
		if (result.ok) {
			goToTerminalSession(result.sessionId);
			return;
		}
		setMsg(result.error);
		setBusy(false);
	}, [canExec]);

	return (
		<FirewallRoot>
			<FirewallStatusCard
				status={status}
				data={data}
				msg={msg}
				onRetry={() => void refresh()}
			/>
			{status !== "loading" && (
				<CommandCardsCard
					cards={commandCardsForPayload(data)}
					busy={busy || !canExec}
					onOpen={(card) => void openCard(card)}
				/>
			)}
		</FirewallRoot>
	);
}
