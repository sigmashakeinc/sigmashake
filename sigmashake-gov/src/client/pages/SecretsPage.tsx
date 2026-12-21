import { useState } from "react";
import { SpotlightCard } from "../components/bits";
import { Alert } from "../components/ui/alert";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Card, CardContent, CardHeader } from "../components/ui/card";
import { EmptyState } from "../components/ui/empty-state";
import { SectionHeader } from "../components/ui/section-header";
import { Sheet } from "../components/ui/sheet";
import {
	Table,
	TableBody,
	TableCell,
	TableHead,
	TableHeader,
	TableRow,
} from "../components/ui/table";
import { useSecretsReport } from "../hooks/useSecretsReport";
import {
	REDACT_PATH,
	RUN_PATH,
	redactSecrets,
	type SecretsFailure,
	startScan,
} from "../lib/secrets-api";
import {
	type AutoScan,
	type LastRedact,
	type RedactOutcome,
	type SecretFinding,
	type SecretsReport,
	type SecretsSnapshot,
	sourceText,
	whenText,
} from "../lib/secrets-model";

import { callLimit, useCallDisabled } from "../lib/whoami";

const ROW_STEP = 200;

const plural = (n: number, one: string, many: string): string =>
	`${n} ${n === 1 ? one : many}`;

function failureText(failure: SecretsFailure): string {
	return failure.message;
}

export function SecretsPage() {
	const { state, refresh } = useSecretsReport();
	return (
		<div className="flex flex-col gap-4" data-testid="secrets-page">
			<SectionHeader level={1} title="Secrets in transcripts" />
			{state.status === "loading" && (
				<p
					role="status"
					className="m-0 text-sm text-[var(--ds-text-secondary)]"
				>
					Loading…
				</p>
			)}
			{state.status === "error" && (
				<Alert
					tone="critical"
					title="Could not load the scan report"
					action={
						<Button size="sm" variant="secondary" onClick={refresh}>
							Try again
						</Button>
					}
				>
					{state.message}
				</Alert>
			)}
			{state.status === "ready" && (
				<SecretsBody snapshot={state.snapshot} refresh={refresh} />
			)}
		</div>
	);
}

function Stat({ label, value }: { label: string; value: string }) {
	return (
		<div className="flex min-w-[9rem] flex-col gap-0.5">
			<dt className="text-xs font-semibold uppercase tracking-[0.06em] text-[var(--ds-text-secondary)]">
				{label}
			</dt>
			<dd className="m-0 text-sm text-[var(--ds-text-primary)]">{value}</dd>
		</div>
	);
}

function lastScanText(report: SecretsReport | null): string {
	if (report === null) return "never";
	return `${whenText(report.scannedAt)} (${sourceText(report.source)})`;
}

function lastRemovalText(last: LastRedact | null): string {
	if (last === null) return "none yet";
	return `${whenText(last.at)}: ${plural(last.redacted, "secret", "secrets")} in ${plural(last.filesChanged, "file", "files")}`;
}

function AutoScanLine({ autoScan }: { autoScan: AutoScan | null }) {
	if (autoScan?.enabled !== true) return null;
	return (
		<p className="m-0 mt-3 text-xs text-[var(--ds-text-secondary)]">
			Automatic scan every {plural(autoScan.intervalHours, "hour", "hours")}
			{autoScan.nextAt === null
				? "."
				: `. Next scan: ${whenText(autoScan.nextAt)}.`}
		</p>
	);
}

function Summary({ snapshot }: { snapshot: SecretsSnapshot }) {
	const { report, autoScan } = snapshot;
	const summary = report?.summary;
	return (
		<SpotlightCard bare>
			<Card as="section" aria-label="Summary">
				<CardContent className="overflow-visible">
					<dl className="m-0 flex flex-wrap gap-x-8 gap-y-3">
						<Stat
							label="Likely secrets"
							value={String(summary?.findings ?? 0)}
						/>
						<Stat label="Sessions" value={String(summary?.sessions ?? 0)} />
						<Stat
							label="Sent to the provider"
							value={String(summary?.sentToProvider ?? 0)}
						/>
						<Stat label="Last scan" value={lastScanText(report)} />
						<Stat
							label="Last removal"
							value={lastRemovalText(report?.lastRedact ?? null)}
						/>
					</dl>
					<AutoScanLine autoScan={autoScan} />
				</CardContent>
			</Card>
		</SpotlightCard>
	);
}

function SentCell({ sent }: { sent: SecretFinding["sent"] }) {
	return <Badge variant={sent === "yes" ? "red" : "outline"}>{sent}</Badge>;
}

function FindingsTable({ findings }: { findings: readonly SecretFinding[] }) {
	const [limit, setLimit] = useState(ROW_STEP);
	const shown = findings.slice(0, limit);
	return (
		<Card as="section" aria-label="Findings">
			<CardHeader>
				<h2 className="m-0 text-sm font-semibold">Findings</h2>
			</CardHeader>
			<CardContent>
				<Table aria-label="Likely secrets">
					<TableHeader>
						<TableRow>
							<TableHead>Agent</TableHead>
							<TableHead>Session</TableHead>
							<TableHead>Time</TableHead>
							<TableHead>Location</TableHead>
							<TableHead>Sent to provider</TableHead>
							<TableHead>Type</TableHead>
							<TableHead>Masked value</TableHead>
							<TableHead>Count</TableHead>
							<TableHead>Fix</TableHead>
						</TableRow>
					</TableHeader>
					<TableBody>
						{shown.map((f) => (
							<TableRow key={f.key} data-testid="secret-row">
								<TableCell>{f.agent}</TableCell>
								<TableCell className="font-mono">{f.session}</TableCell>
								<TableCell className="whitespace-nowrap">
									{whenText(f.time)}
								</TableCell>
								<TableCell>{f.location}</TableCell>
								<TableCell>
									<SentCell sent={f.sent} />
								</TableCell>
								<TableCell>{f.type}</TableCell>
								<TableCell className="font-mono">{f.masked}</TableCell>
								<TableCell>{f.count}</TableCell>
								<TableCell className="min-w-[14rem]">{f.fix}</TableCell>
							</TableRow>
						))}
					</TableBody>
				</Table>
				{findings.length > limit && (
					<div className="mt-3">
						<Button
							size="sm"
							variant="secondary"
							onClick={() => setLimit((n) => n + ROW_STEP)}
						>
							Show more ({findings.length - limit} left)
						</Button>
					</div>
				)}
			</CardContent>
		</Card>
	);
}

function OutcomeView({ outcome }: { outcome: RedactOutcome }) {
	const { counts, remaining, dryRun } = outcome;
	return (
		<div className="flex flex-col gap-1 text-sm" data-testid="redact-outcome">
			<p className="m-0 font-semibold">
				{dryRun
					? `Preview: ${plural(counts.redacted, "secret", "secrets")} in ${plural(counts.filesChanged, "file", "files")} would be replaced. No file changed.`
					: `Done: ${plural(counts.redacted, "secret", "secrets")} replaced in ${plural(counts.filesChanged, "file", "files")}.`}
			</p>
			{counts.unlocated > 0 && (
				<p className="m-0">
					{plural(counts.unlocated, "secret", "secrets")} could not be located.{" "}
					{counts.unlocated === 1 ? "It stays" : "They stay"} in the file.
				</p>
			)}
			{!dryRun && (
				<p className="m-0">Likely secrets that remain: {remaining.findings}.</p>
			)}
			{counts.skippedCount > 0 && (
				<>
					<p className="m-0">
						{plural(counts.skippedCount, "file", "files")} skipped:
					</p>
					<ul className="m-0 pl-5">
						{counts.skippedReasons.map((r) => (
							<li key={r.reason}>
								{r.reason} ({r.count})
							</li>
						))}
					</ul>
				</>
			)}
		</div>
	);
}

type Busy = "scan" | "preview" | "remove" | null;

function useSecretsActions(refresh: () => void) {
	const [open, setOpen] = useState(false);
	const [busy, setBusy] = useState<Busy>(null);
	const [notice, setNotice] = useState<string | null>(null);
	const [dialogError, setDialogError] = useState<string | null>(null);
	const [outcome, setOutcome] = useState<RedactOutcome | null>(null);

	async function onScan() {
		setBusy("scan");
		setNotice(null);
		const result = await startScan();
		setBusy(null);
		if (!result.ok) setNotice(failureText(result.failure));
		refresh();
	}

	function openDialog() {
		setOutcome(null);
		setDialogError(null);
		setOpen(true);
	}

	async function onRedact(dryRun: boolean) {
		setBusy(dryRun ? "preview" : "remove");
		setDialogError(null);
		const result = await redactSecrets(dryRun);
		setBusy(null);
		if (!result.ok) {
			setDialogError(failureText(result.failure));
			return;
		}
		setOutcome(result.value);
		if (!dryRun) refresh();
	}

	return {
		open,
		setOpen,
		busy,
		notice,
		setNotice,
		dialogError,
		outcome,
		onScan,
		openDialog,
		onRedact,
	};
}

function Toolbar({
	running,
	busy,
	total,
	onScan,
	openDialog,
}: {
	running: boolean;
	busy: Busy;
	total: number;
	onScan: () => void;
	openDialog: () => void;
}) {
	const scanOff = useCallDisabled("POST", RUN_PATH, false);
	const redactOff = useCallDisabled("POST", REDACT_PATH, false);
	return (
		<div className="flex flex-wrap items-center gap-2">
			<Button
				variant="secondary"
				onClick={onScan}
				disabled={running || busy === "scan" || scanOff}
				title={callLimit("POST", RUN_PATH)}
			>
				Scan now
			</Button>
			<Button
				variant="danger"
				onClick={openDialog}
				disabled={running || total === 0 || redactOff}
				title={callLimit("POST", REDACT_PATH)}
			>
				Remove secrets from transcripts
			</Button>
			{running && (
				<span role="status" className="text-sm text-[var(--ds-text-secondary)]">
					A scan is running…
				</span>
			)}
		</div>
	);
}

function LastRemovalCard({
	outcome,
	open,
}: {
	outcome: RedactOutcome | null;
	open: boolean;
}) {
	if (outcome === null || outcome.dryRun || open) return null;
	return (
		<Card as="section" aria-label="Result of the last removal">
			<CardContent className="overflow-visible">
				<OutcomeView outcome={outcome} />
			</CardContent>
		</Card>
	);
}

function ReportBody({ report }: { report: SecretsReport | null }) {
	if (report === null)
		return (
			<EmptyState
				title="No scan yet"
				description="Run a scan to look for secrets in your transcripts."
			/>
		);
	if (report.findings.length === 0)
		return (
			<EmptyState
				title="No likely secrets found"
				description={`Last scan: ${whenText(report.scannedAt)}.`}
			/>
		);
	return <FindingsTable findings={report.findings} />;
}

function busyText(busy: Busy): string | null {
	if (busy === null || busy === "scan") return null;
	return busy === "preview" ? "Checking the files…" : "Removing secrets…";
}

type RedactActions = ReturnType<typeof useSecretsActions>;

function RedactSheet({
	actions,
	total,
}: {
	actions: RedactActions;
	total: number;
}) {
	const { open, setOpen, busy, dialogError, outcome, onRedact } = actions;
	const redactOff = useCallDisabled("POST", REDACT_PATH, false);
	const blocked = busy !== null || total === 0 || redactOff;
	const status = busyText(busy);
	return (
		<Sheet
			open={open}
			onClose={() => {
				if (busy === null) setOpen(false);
			}}
			title="Remove secrets from transcripts"
			footer={
				<>
					<Button
						variant="secondary"
						onClick={() => setOpen(false)}
						disabled={busy !== null}
					>
						{outcome !== null && !outcome.dryRun ? "Close" : "Cancel"}
					</Button>
					<Button
						variant="outline"
						onClick={() => void onRedact(true)}
						disabled={blocked}
					>
						Preview
					</Button>
					<Button
						variant="danger"
						onClick={() => void onRedact(false)}
						disabled={blocked}
					>
						Remove {plural(total, "secret", "secrets")}
					</Button>
				</>
			}
		>
			<div className="flex flex-col gap-3 text-sm">
				<p className="m-0">
					ssg replaces each secret in the transcript files with a mask of the
					same length.
				</p>
				<p className="m-0 font-semibold">
					This cannot be undone. ssg keeps no copy.
				</p>
				<p className="m-0">
					A secret that went to the model provider is still exposed. Rotate it.
				</p>
				{dialogError !== null && <Alert tone="critical">{dialogError}</Alert>}
				{status !== null && (
					<p role="status" className="m-0 text-[var(--ds-text-secondary)]">
						{status}
					</p>
				)}
				{outcome !== null && <OutcomeView outcome={outcome} />}
			</div>
		</Sheet>
	);
}

function SecretsBody({
	snapshot,
	refresh,
}: {
	snapshot: SecretsSnapshot;
	refresh: () => void;
}) {
	const actions = useSecretsActions(refresh);
	const { report, running } = snapshot;
	const total = report?.summary.findings ?? 0;
	return (
		<>
			<Summary snapshot={snapshot} />
			<Toolbar
				running={running}
				busy={actions.busy}
				total={total}
				onScan={actions.onScan}
				openDialog={actions.openDialog}
			/>
			{actions.notice !== null && (
				<Alert tone="warn" onDismiss={() => actions.setNotice(null)}>
					{actions.notice}
				</Alert>
			)}
			<LastRemovalCard outcome={actions.outcome} open={actions.open} />
			<ReportBody report={report} />
			<RedactSheet actions={actions} total={total} />
		</>
	);
}
