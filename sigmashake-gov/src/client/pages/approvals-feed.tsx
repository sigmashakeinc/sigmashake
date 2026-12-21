import { type ReactElement, useEffect, useState } from "react";
import { AllowlistSeeder } from "../components/AllowlistManager";
import { ClickSpark } from "../components/bits";
import { FeedMessage, decisionAvatar } from "../components/shell/FeedMessage";
import { Alert } from "../components/ui/alert";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { FieldTable } from "../components/ui/formatted-input";
import { roleLimit, useCan } from "../lib/whoami";
import { RulePopover } from "../components/ui/rule-popover";
import { Eyebrow } from "../components/ui/section-header";
import {
	type AllowBatchResult,
	type ApprovalRow,
	DECISION_VARIANT,
	type PendingItem,
	SOURCE_LABEL,
	type SweepResult,
	type SweepScope,
	approveAll,
	decide,
	formatDelta,
	formatTs,
	getCommandSnippet,
	getInputPretty,
	matchingPending,
	sweepOfferText,
	sweepResultText,
} from "./approvals-model";

export function AdjustIcon() {
	return (
		<svg
			width="13"
			height="13"
			viewBox="0 0 24 24"
			fill="none"
			stroke="currentColor"
			strokeWidth="2"
			strokeLinecap="round"
			strokeLinejoin="round"
			aria-hidden="true"
		>
			<line x1="4" y1="21" x2="4" y2="14" />
			<line x1="4" y1="10" x2="4" y2="3" />
			<line x1="12" y1="21" x2="12" y2="12" />
			<line x1="12" y1="8" x2="12" y2="3" />
			<line x1="20" y1="21" x2="20" y2="16" />
			<line x1="20" y1="12" x2="20" y2="3" />
			<line x1="1" y1="14" x2="7" y2="14" />
			<line x1="9" y1="8" x2="15" y2="8" />
			<line x1="17" y1="16" x2="23" y2="16" />
		</svg>
	);
}

function approveLimit(): string {
	return roleLimit("approve") ?? "Your role cannot approve or deny.";
}

function useApproveAllowed(): boolean {
	return useCan("approve");
}

export function PendingDecisionButtons({
	item,
	onDecided,
	onError,
	canApprove,
}: {
	item: PendingItem;
	onDecided: () => void;
	onError?: ((message: string) => void) | undefined;
	canApprove?: boolean | undefined;
}) {
	const allowed = canApprove === true;
	const limit = allowed ? undefined : approveLimit();
	return (
		<>
			<span className="inline-block">
				<ClickSpark sparkColor="var(--color-decision-allow)">
					<Button
						size="sm"
						variant="primary"
						disabled={!allowed}
						title={limit}
						onClick={async () => {
							if (!allowed) return;
							const res = await decide(item.id, "allow");
							if (!res.ok && res.error) onError?.(res.error);
							onDecided();
						}}
					>
						approve
					</Button>
				</ClickSpark>
			</span>
			<Button
				size="sm"
				variant="danger"
				disabled={!allowed}
				title={limit}
				onClick={async () => {
					if (!allowed) return;
					const res = await decide(item.id, "block");
					if (!res.ok && res.error) onError?.(res.error);
					onDecided();
				}}
			>
				deny
			</Button>
		</>
	);
}

function sweepApproveButton(
	count: number,
	busy: boolean,
	canApprove: boolean | undefined,
	onApprove: () => void,
): ReactElement | undefined {
	if (count === 0) return undefined;
	return (
		<Button
			size="sm"
			variant="primary"
			disabled={busy || canApprove !== true}
			title={canApprove === true ? undefined : approveLimit()}
			onClick={onApprove}
		>
			{busy ? "Approving…" : `Approve these ${count}`}
		</Button>
	);
}

export function SweepNoticeView({
	count,
	result,
	busy,
	onApprove,
	onDismiss,
	live = true,
	canApprove,
}: {
	count: number;
	result: SweepResult | null;
	busy: boolean;
	onApprove: () => void;
	onDismiss: () => void;
	live?: boolean;
	canApprove?: boolean | undefined;
}) {
	if (count === 0 && !result) return null;
	return (
		<Alert
			tone="info"
			aria-live={live ? "polite" : undefined}
			data-testid="sweep-notice"
			onDismiss={onDismiss}
			action={sweepApproveButton(count, busy, canApprove, onApprove)}
		>
			{count > 0 && <span className="block">{sweepOfferText(count)}</span>}
			{result && <span className="block">{sweepResultText(result)}</span>}
		</Alert>
	);
}

export function SweepNotice({
	scope,
	pending,
	onApproved,
	onDismiss,
}: {
	scope: SweepScope;
	pending: PendingItem[];
	onApproved: () => void;
	onDismiss: () => void;
}) {
	const [busy, setBusy] = useState(false);
	const [result, setResult] = useState<SweepResult | null>(null);
	const [ready, setReady] = useState(false);
	useEffect(() => setReady(true), []);
	const canApprove = useApproveAllowed();
	const matches = matchingPending(pending, scope);
	return (
		<div aria-live="polite">
			{ready && (
				<SweepNoticeView
					live={false}
					canApprove={canApprove}
					count={matches.length}
					result={result}
					busy={busy}
					onApprove={async () => {
						setBusy(true);
						setResult(await approveAll(matches));
						setBusy(false);
						onApproved();
					}}
					onDismiss={onDismiss}
				/>
			)}
		</div>
	);
}

export function PendingMessage({
	item,
	selected,
	onOpen,
	onDecided,
	onError,
}: {
	item: PendingItem;
	selected: boolean;
	onOpen: () => void;
	onDecided: () => void;
	onError?: ((message: string) => void) | undefined;
}) {
	const canApprove = useApproveAllowed();
	const avatar = decisionAvatar("ask");
	return (
		<FeedMessage
			avatar={avatar.glyph}
			tone={avatar.tone}
			name={item.toolCall.tool}
			time="waiting for you"
			body={item.ruleMessage}
			selected={selected}
			onOpen={onOpen}
			openText="Review"
			openLabel={`Review the pending ${item.toolCall.tool} call`}
			data-decision="ask"
		>
			<div className="mt-1.5 flex flex-wrap items-center gap-2">
				<PendingDecisionButtons
					item={item}
					canApprove={canApprove}
					onDecided={onDecided}
					onError={onError}
				/>
			</div>
		</FeedMessage>
	);
}

export function HistoryMessage({
	row,
	selected,
	onOpen,
}: {
	row: ApprovalRow;
	selected: boolean;
	onOpen: () => void;
}) {
	const avatar = decisionAvatar(row.decision);
	const cmd = getCommandSnippet(row.input);
	const delta = formatDelta(row.created_at, row.resolved_at);
	return (
		<FeedMessage
			avatar={avatar.glyph}
			tone={avatar.tone}
			name={row.tool}
			time={formatTs(row.resolved_at ?? row.created_at)}
			body={
				<>
					<span className="flex flex-wrap items-center gap-2">
						<Badge variant={DECISION_VARIANT[row.decision] ?? "gray"}>
							{row.decision}
						</Badge>
						{row.source && (
							<span
								className="font-mono text-[10px] uppercase tracking-wider"
								title={`Approval source: ${row.source}`}
							>
								{SOURCE_LABEL[row.source] ?? row.source}
							</span>
						)}
						{delta && (
							<span className="font-mono text-[10px]">Δ{delta}</span>
						)}
					</span>
					<span className="block">{row.rule_message || row.rule_id || "—"}</span>
					{cmd && (
						<span className="block truncate font-mono text-[11px] opacity-80">
							{cmd}
						</span>
					)}
				</>
			}
			selected={selected}
			onOpen={onOpen}
			openText="Details"
			openLabel={`Open details of the ${row.decision} decision for ${row.tool}`}
			data-decision={row.decision}
		/>
	);
}

function Field({ label, children }: { label: string; children: React.ReactNode }) {
	return (
		<span>
			<span className="text-[10px] uppercase tracking-wider opacity-70">
				{label}
			</span>{" "}
			{children}
		</span>
	);
}

export interface AdjustTarget {
	ruleId: string;
	ruleMessage: string;
	fireCount: number;
	pendingId?: string;
}

export function PendingDetail({
	item,
	noisyCount,
	onDecided,
	onAdjust,
	onError,
	onAllowCommitted,
}: {
	item: PendingItem;
	noisyCount: number;
	onDecided: () => void;
	onAdjust: (target: AdjustTarget) => void;
	onError?: ((message: string) => void) | undefined;
	onAllowCommitted?: (results: AllowBatchResult[], resolved: boolean) => void;
}) {
	const canApprove = useApproveAllowed();
	return (
		<div className="space-y-3 text-xs">
			<div className="text-sm">{item.ruleMessage}</div>
			<div className="flex flex-wrap items-center gap-2">
				<PendingDecisionButtons
					item={item}
					canApprove={canApprove}
					onDecided={onDecided}
					onError={onError}
				/>
				<Button
					type="button"
					variant="outline"
					size="sm"
					className="shrink-0"
					onClick={() =>
						onAdjust({
							ruleId: item.ruleId,
							ruleMessage: item.ruleMessage,
							fireCount: noisyCount || 1,
							pendingId: item.id,
						})
					}
					aria-label={`Adjust rule ${item.ruleId}`}
					title={`Adjust the rule "${item.ruleMessage}" — change its decision or disable it`}
				>
					<AdjustIcon />
					Adjust rule
				</Button>
			</div>
			<div className="flex flex-wrap items-center gap-3">
				<Eyebrow>tool</Eyebrow>
				<code className="font-mono text-[var(--color-brand-text)]">
					{item.toolCall.tool}
				</code>
				<Eyebrow className="ml-2">rule</Eyebrow>
				<RulePopover ruleId={item.ruleId}>
					<span className="font-mono">{item.ruleId}</span>
				</RulePopover>
				{noisyCount >= 3 && (
					<Badge
						variant="amber"
						title={`Fired ${noisyCount} times in the last 24h`}
					>
						asks often · {noisyCount}×
					</Badge>
				)}
			</div>
			{item.prompt && (
				<div className="flex items-start gap-2">
					<Eyebrow className="shrink-0 pt-0.5">why</Eyebrow>
					<span>{item.prompt}</span>
				</div>
			)}
			<FieldTable inputJson={JSON.stringify(item.toolCall.input ?? {})} />
			<AllowlistSeeder
				tool={item.toolCall.tool}
				input={item.toolCall.input as Record<string, unknown>}
				pendingId={item.id}
				onResolved={onDecided}
				onCommitted={onAllowCommitted}
			/>
		</div>
	);
}

export function HistoryDetail({
	row,
	noisyCount,
	onAdjust,
}: {
	row: ApprovalRow;
	noisyCount: number;
	onAdjust: (target: AdjustTarget) => void;
}) {
	return (
		<div className="space-y-3 text-xs">
			<div className="flex flex-wrap items-center gap-x-4 gap-y-1 font-mono">
				<Field label="rule">
					{row.rule_id ? (
						<RulePopover ruleId={row.rule_id}>
							<span>{row.rule_id}</span>
						</RulePopover>
					) : (
						<span>—</span>
					)}
				</Field>
				<Field label="created">
					<span>{formatTs(row.created_at)}</span>
				</Field>
				{row.resolved_at && (
					<Field label="resolved">
						<span>{formatTs(row.resolved_at)}</span>
					</Field>
				)}
			</div>
			{row.rule_id && (
				<Button
					type="button"
					variant="outline"
					size="sm"
					onClick={() =>
						onAdjust({
							ruleId: row.rule_id,
							ruleMessage: row.rule_message || row.rule_id,
							fireCount: noisyCount || 1,
						})
					}
					aria-label={`Adjust rule ${row.rule_id}`}
					title={`Adjust rule "${row.rule_message || row.rule_id}" — change its decision or disable it`}
				>
					<AdjustIcon />
					Adjust rule
				</Button>
			)}
			{row.prompt && (
				<div className="flex items-start gap-2">
					<Eyebrow className="shrink-0 pt-0.5">why</Eyebrow>
					<span>{row.prompt}</span>
				</div>
			)}
			<FieldTable inputJson={getInputPretty(row.input)} />
		</div>
	);
}
