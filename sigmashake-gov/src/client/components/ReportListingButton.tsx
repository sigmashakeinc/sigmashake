import { useEffect, useState } from "react";
import { Alert } from "./ui/alert";
import { Button } from "./ui/button";
import { Label, Select, Textarea, Input } from "./ui/field";
import { csrfHeaders } from "../lib/csrf";
import { isUgcGatedWebview } from "../lib/mas";
import { roleLimit, useRoleDisabled } from "../lib/whoami";
import {
	REPORT_REASONS,
	submitListingReport,
	type ReportResult,
	type ReportTargetKind,
} from "../lib/ugc-report";

export interface ReportListingButtonProps {
	kind: ReportTargetKind;
	id: string;
	name: string;
	version?: string;
	author?: string;
	className?: string;
}

function useProfileEmail(open: boolean, setEmail: (f: (prev: string) => string) => void) {
	useEffect(() => {
		if (!open) return;
		let live = true;
		fetch("/api/json/profile", { headers: csrfHeaders() })
			.then((r) => (r.ok ? r.json() : null))
			.then((data: { email?: string } | null) => {
				if (live && data?.email) setEmail((prev) => prev || data.email || "");
			})
			.catch(() => {});
		return () => {
			live = false;
		};
	}, [open]);
}

function ReportResultView({ result }: { result: ReportResult | null }) {
	if (!result) return null;
	if (!result.ok) {
		return <Alert tone="critical">{result.error ?? "Report failed."}</Alert>;
	}
	return (
		<Alert tone="success">
			Report sent.
			{result.ticket_id ? ` Ticket ${result.ticket_id}.` : ""}
		</Alert>
	);
}

interface ReportPanelProps {
	fieldId: string;
	reason: string;
	setReason: (v: string) => void;
	details: string;
	setDetails: (v: string) => void;
	email: string;
	setEmail: (v: string) => void;
	busy: boolean;
	result: ReportResult | null;
	onSubmit: () => void;
	onCancel: () => void;
}

function ReportPanel(p: ReportPanelProps) {
	const { fieldId } = p;
	const locked = useRoleDisabled("config_admin", p.busy);
	return (
		<div id={`${fieldId}-panel`} className="mt-2 space-y-3">
			<div>
				<Label htmlFor={`${fieldId}-reason`}>Reason</Label>
				<Select
					id={`${fieldId}-reason`}
					value={p.reason}
					onChange={(e) => p.setReason(e.target.value)}
				>
					{REPORT_REASONS.map((r) => (
						<option key={r.value} value={r.value}>
							{r.label}
						</option>
					))}
				</Select>
			</div>
			<div>
				<Label htmlFor={`${fieldId}-details`}>Details (optional)</Label>
				<Textarea
					id={`${fieldId}-details`}
					rows={3}
					maxLength={2000}
					value={p.details}
					onChange={(e) => p.setDetails(e.target.value)}
				/>
			</div>
			<div>
				<Label htmlFor={`${fieldId}-email`}>Contact email</Label>
				<Input
					id={`${fieldId}-email`}
					type="email"
					autoComplete="email"
					value={p.email}
					onChange={(e) => p.setEmail(e.target.value)}
				/>
			</div>
			<div className="flex gap-2">
				<Button
					type="button"
					size="sm"
					disabled={locked}
					title={roleLimit("config_admin")}
					aria-busy={p.busy}
					onClick={p.onSubmit}
				>
					Submit
				</Button>
				<Button type="button" variant="secondary" size="sm" onClick={p.onCancel}>
					Cancel
				</Button>
			</div>
			<div role="status">
				<ReportResultView result={p.result} />
			</div>
		</div>
	);
}

export function ReportListingButton({
	kind,
	id,
	name,
	version,
	author,
	className,
}: ReportListingButtonProps) {
	const [open, setOpen] = useState(false);
	const [reason, setReason] = useState(REPORT_REASONS[0]?.value ?? "other");
	const [details, setDetails] = useState("");
	const [email, setEmail] = useState("");
	const [busy, setBusy] = useState(false);
	const [result, setResult] = useState<ReportResult | null>(null);

	useProfileEmail(open, setEmail);

	if (isUgcGatedWebview()) return null;

	const fieldId = `report-${kind}-${id}`;

	async function submit() {
		setBusy(true);
		setResult(null);
		const res = await submitListingReport({
			kind,
			id,
			name,
			version,
			author,
			reason,
			details,
			contactEmail: email,
			route: window.location.pathname,
		});
		setResult(res);
		setBusy(false);
		if (res.ok) setDetails("");
	}

	return (
		<div
			className={className}
			onKeyDown={(e) => {
				if (e.key === "Escape" && open) {
					e.stopPropagation();
					setOpen(false);
				}
			}}
		>
			<Button
				type="button"
				variant="ghost"
				size="sm"
				aria-expanded={open}
				aria-controls={`${fieldId}-panel`}
				title={`Report this ${kind} to SigmaShake support`}
				onClick={() => setOpen((v) => !v)}
			>
				Report
			</Button>
			{open ? (
				<ReportPanel
					fieldId={fieldId}
					reason={reason}
					setReason={setReason}
					details={details}
					setDetails={setDetails}
					email={email}
					setEmail={setEmail}
					busy={busy}
					result={result}
					onSubmit={() => void submit()}
					onCancel={() => setOpen(false)}
				/>
			) : null}
		</div>
	);
}
