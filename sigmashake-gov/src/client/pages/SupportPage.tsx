import { useEffect, useRef, useState } from "react";
import { Alert } from "../components/ui/alert";
import { Button, IconButton } from "../components/ui/button";
import { SegmentedControl } from "../components/ui/SegmentedControl";
import { Card, CardContent } from "../components/ui/card";
import { CodeBlock } from "../components/ui/code-block";
import { FieldError, Input, Label, Textarea } from "../components/ui/field";
import { Eyebrow, SectionHeader } from "../components/ui/section-header";
import { csrfHeaders } from "../lib/csrf";
import { after } from "../lib/timers";
import { readJsonAny } from "../lib/utils";
import { roleLimit, useRoleDisabled } from "../lib/whoami";
import { ClickSpark, ElectricBorder, SpotlightCard } from "../components/bits";

type Category = "issue" | "feature_request" | "question" | "incident";
type Severity = "p1" | "p2" | "p3" | "p4";

interface SubmitResult {
	ok: boolean;
	ticket_id?: string;
	message?: string;
	error?: string;
}

interface ImageFile {
	file: File;
	preview: string;
}

interface Diagnostics {
	app_version?: string;
	platform?: string;
	arch?: string;
	electrobun_channel?: string;
	[k: string]: unknown;
}

function osLabel(platform: string | undefined): string {
	switch (platform) {
		case "darwin":
			return "macOS";
		case "win32":
			return "Windows";
		case "linux":
			return "Linux";
		default:
			return platform ?? "unknown OS";
	}
}

function envSummary(d: Diagnostics | null): string {
	if (!d) return "";
	const version = d.app_version
		? `ssg ${d.app_version}`
		: "ssg (unknown version)";
	const os = `${osLabel(d.platform)}${d.arch ? ` ${d.arch}` : ""}`;
	const channel =
		d.electrobun_channel && d.electrobun_channel !== "web"
			? ` · ${d.electrobun_channel}`
			: "";
	return `${version} · ${os}${channel}`;
}

const CATEGORIES: Array<{ value: Category; label: string; hint: string }> = [
	{ value: "issue", label: "Bug / Issue", hint: "Something is broken" },
	{
		value: "feature_request",
		label: "Feature Request",
		hint: "Suggest an improvement",
	},
	{ value: "question", label: "Question", hint: "How does X work?" },
	{
		value: "incident",
		label: "Incident",
		hint: "Urgent outage or data concern",
	},
];

const SEVERITIES: Array<{ value: Severity; label: string }> = [
	{ value: "p4", label: "P4 — Low" },
	{ value: "p3", label: "P3 — Normal" },
	{ value: "p2", label: "P2 — High (4h SLA)" },
	{ value: "p1", label: "P1 — Critical (1h SLA)" },
];

const MAX_IMAGES = 5;
const MAX_IMAGE_SIZE = 8 * 1024 * 1024;

function useCopyToClipboard() {
	const [copied, setCopied] = useState<"" | "summary" | "json">("");

	async function copyToClipboard(text: string, which: "summary" | "json") {
		try {
			await navigator.clipboard.writeText(text);
			setCopied(which);
			after(1500, () => setCopied(""));
		} catch {
		}
	}

	return { copied, copyToClipboard };
}

function useDiagnostics() {
	const [diagnostics, setDiagnostics] = useState<Diagnostics | null>(null);

	useEffect(() => {
		fetch(
			`/api/support/diagnostics?route=${encodeURIComponent(window.location.pathname)}`,
		)
			.then((r) => (r.ok ? (r.json() as Promise<Diagnostics>) : null))
			.then((data) => setDiagnostics(data))
			.catch(() => {});
	}, []);

	return diagnostics;
}

function prefillDescription(errMsg: string | null, fromPage: string | null): string {
	const prefix = fromPage ? `Page: ${fromPage}\n\n` : "";
	const errPart = errMsg ? `Error: ${errMsg}\n\n` : "";
	return `${prefix}${errPart}`;
}

function useEmailPrefill(setEmail: (email: string) => void) {
	useEffect(() => {
		fetch("/api/json/profile", { headers: csrfHeaders() })
			.then((r) => (r.ok ? r.json() : null))
			.then((data: { email?: string } | null) => {
				if (data?.email) setEmail(data.email);
			})
			.catch(() => {});
	}, []);
}

function useDeepLinkPrefill(
	setCategory: (c: Category) => void,
	setDescription: (fn: (prev: string) => string) => void,
) {
	useEffect(() => {
		const url = new URL(window.location.href);
		const errMsg = url.searchParams.get("error");
		const fromPage = url.searchParams.get("from");
		if (errMsg || fromPage) {
			setCategory("issue");
			setDescription((prev) => prev || prefillDescription(errMsg, fromPage));
		}
	}, []);
}

function submitFailure(err: unknown): SubmitResult {
	return {
		ok: false,
		error: err instanceof Error ? err.message : "Network error",
	};
}

function planImageAdd(files: File[], existingCount: number): { toAdd: File[] | null; error: string } {
	let error = "";
	const allowed = files.filter((f) => f.type.startsWith("image/"));
	if (allowed.length < files.length) {
		error = "Only image files are accepted.";
	}
	const toAdd = allowed.slice(0, MAX_IMAGES - existingCount);
	if (toAdd.length < allowed.length) {
		error = `Maximum ${MAX_IMAGES} images. Some were dropped.`;
	}
	const oversized = toAdd.filter((f) => f.size > MAX_IMAGE_SIZE);
	if (oversized.length > 0) {
		return { toAdd: null, error: `"${oversized[0].name}" exceeds 8 MiB.` };
	}
	return { toAdd, error };
}

function useImageAttachments() {
	const [images, setImages] = useState<ImageFile[]>([]);
	const [imageError, setImageError] = useState("");
	const fileInputRef = useRef<HTMLInputElement>(null);

	function addFiles(files: File[]) {
		const plan = planImageAdd(files, images.length);
		setImageError(plan.error);
		if (!plan.toAdd) return;
		const previews = plan.toAdd.map((f) => ({
			file: f,
			preview: URL.createObjectURL(f),
		}));
		setImages((prev) => [...prev, ...previews]);
	}

	function handleFileDrop(e: React.DragEvent) {
		e.preventDefault();
		addFiles(Array.from(e.dataTransfer.files));
	}

	function handleFileInput(e: React.ChangeEvent<HTMLInputElement>) {
		addFiles(Array.from(e.target.files ?? []));
		if (fileInputRef.current) fileInputRef.current.value = "";
	}

	function removeImage(i: number) {
		setImages((prev) => {
			URL.revokeObjectURL(prev[i].preview);
			return prev.filter((_, idx) => idx !== i);
		});
	}

	return {
		images,
		setImages,
		imageError,
		fileInputRef,
		handleFileDrop,
		handleFileInput,
		removeImage,
	};
}

type Attachments = ReturnType<typeof useImageAttachments>;

function SubmitSuccess({ result, onReset }: { result: SubmitResult; onReset: () => void }) {
	return (
		<Card>
			<CardContent>
				<div className="space-y-3 py-2">
					<Alert tone="success">✓ {result.message ?? "Ticket created."}</Alert>
					{result.ticket_id && (
						<p className="text-xs text-[var(--ds-text-secondary)] font-mono">
							Ticket ID:{" "}
							<span className="text-[var(--ds-text-primary)]">
								{result.ticket_id}
							</span>
						</p>
					)}
					<Button
						variant="ghost"
						size="sm"
						onClick={onReset}
						title="Clear result and submit another support ticket"
					>
						Submit another
					</Button>
				</div>
			</CardContent>
		</Card>
	);
}

function CategoryPicker({ category, setCategory }: { category: Category; setCategory: (c: Category) => void }) {
	return (
		<SpotlightCard className="!p-0 !border-0 !bg-transparent !rounded-none">
		<Card>
			<CardContent>
				<Eyebrow className="mb-2">Type</Eyebrow>
				<SegmentedControl
					aria-label="Ticket type"
					value={category}
					onChange={setCategory}
					items={CATEGORIES.map((c) => ({
						value: c.value,
						label: c.label,
						title: `Set ticket type to "${c.label}" — ${c.hint}`,
					}))}
				/>
				<p className="mt-2 text-xs text-[var(--ds-text-secondary)]">
					{CATEGORIES.find((c) => c.value === category)?.hint}
				</p>
			</CardContent>
		</Card>
		</SpotlightCard>
	);
}

function SeverityPicker({ category, severity, setSeverity }: { category: Category; severity: Severity; setSeverity: (s: Severity) => void }) {
	if (category !== "incident") return null;
	return (
		<Card>
			<CardContent>
				<Eyebrow className="mb-2">Severity</Eyebrow>
				<SegmentedControl
					aria-label="Incident severity"
					value={severity}
					onChange={setSeverity}
					items={SEVERITIES.map((s) => ({
						value: s.value,
						label: s.label,
						title: `Set incident severity to ${s.label}`,
					}))}
				/>
			</CardContent>
		</Card>
	);
}

interface DetailsFieldsProps {
	subject: string;
	setSubject: (v: string) => void;
	description: string;
	setDescription: (v: string) => void;
	contactEmail: string;
	setEmail: (v: string) => void;
}

function DetailsFields(p: DetailsFieldsProps) {
	return (
		<Card>
			<CardContent>
				<div className="space-y-4">
					<div>
						<Label htmlFor="support-subject">Subject</Label>
						<Input
							id="support-subject"
							data-tutorial="support-subject"
							type="text"
							value={p.subject}
							onChange={(e) => p.setSubject(e.target.value)}
							placeholder="Short summary (required)"
							maxLength={200}
							required
						/>
					</div>
					<div>
						<Label htmlFor="support-description">Description</Label>
						<Textarea
							id="support-description"
							data-tutorial="support-desc"
							value={p.description}
							onChange={(e) => p.setDescription(e.target.value)}
							placeholder="Describe the issue in detail (10–10000 characters)"
							minLength={10}
							maxLength={10000}
							required
							rows={6}
							className="resize-y"
						/>
					</div>
					<div>
						<Label htmlFor="support-email">Contact email</Label>
						<Input
							id="support-email"
							type="email"
							value={p.contactEmail}
							onChange={(e) => p.setEmail(e.target.value)}
							placeholder="user@example.com"
							required
						/>
					</div>
				</div>
			</CardContent>
		</Card>
	);
}

function ImageThumb({ img, onRemove }: { img: ImageFile; onRemove: () => void }) {
	return (
		<div className="relative group">
			<img
				src={img.preview}
				alt={img.file.name}
				className="h-20 w-20 object-cover rounded-[var(--ss-radius-md)] border border-[var(--ds-border-subtle)]"
			/>
			<IconButton
				type="button"
				size="sm"
				aria-label={`Remove ${img.file.name}`}
				onClick={onRemove}
				className="absolute -top-2 -right-2 !size-6 rounded-full border-[var(--ds-border-strong)] bg-[var(--ds-bg-surface)]"
				title="Remove"
			>
				✕
			</IconButton>
			<p className="text-[10px] font-mono text-[var(--ds-text-muted)] mt-0.5 max-w-[80px] truncate">
				{img.file.name}
			</p>
		</div>
	);
}

function ImageDropzone({ att }: { att: Attachments }) {
	const { images, imageError, fileInputRef } = att;
	return (
		<Card>
			<CardContent>
				<Eyebrow className="mb-2">
					Screenshots / attachments{" "}
					<span className="normal-case font-normal text-[var(--ds-text-muted)]">
						(optional, up to {MAX_IMAGES} images)
					</span>
				</Eyebrow>

				{images.length < MAX_IMAGES && (
					<div
						data-tutorial="support-attach"
						onDragOver={(e) => e.preventDefault()}
						onDrop={att.handleFileDrop}
						onClick={() => fileInputRef.current?.click()}
						className="border border-dashed border-[var(--ds-border-strong)] rounded-[var(--ss-radius-md)] p-6 text-center cursor-pointer hover:bg-[var(--ds-bg-subtle)] transition-colors"
					>
						<p className="text-sm text-[var(--ds-text-secondary)]">
							drag &amp; drop images, or{" "}
							<span className="font-semibold text-[var(--ds-text-primary)] underline">
								click to browse
							</span>
						</p>
						<p className="text-xs text-[var(--ds-text-muted)] mt-1">
							PNG · JPEG · WebP · GIF · HEIC — max 8 MiB each
						</p>
					</div>
				)}
				<input
					ref={fileInputRef}
					type="file"
					accept="image/*"
					multiple
					className="hidden"
					onChange={att.handleFileInput}
				/>

				{imageError && <FieldError className="mt-2">{imageError}</FieldError>}

				{images.length > 0 && (
					<div className="mt-3 flex flex-wrap gap-2">
						{images.map((img, i) => (
							<ImageThumb key={i} img={img} onRemove={() => att.removeImage(i)} />
						))}
					</div>
				)}
			</CardContent>
		</Card>
	);
}

function EnvironmentCard({ diagnostics, copied, onCopy }: { diagnostics: Diagnostics | null; copied: string; onCopy: () => void }) {
	return (
		<Card>
			<CardContent>
				<div className="flex items-center justify-between gap-3">
					<div className="min-w-0">
						<Eyebrow className="mb-0.5">Environment</Eyebrow>
						<code className="block text-xs font-mono text-[var(--ds-text-primary)] truncate">
							{diagnostics ? envSummary(diagnostics) : "Detecting…"}
						</code>
					</div>
					<Button
						type="button"
						variant="secondary"
						size="sm"
						disabled={!diagnostics}
						onClick={onCopy}
						title="Copy your ssg version and OS for a bug report"
						className="shrink-0"
					>
						{copied === "summary" ? "copied ✓" : "copy"}
					</Button>
				</div>
				<p className="text-xs text-[var(--ds-text-muted)] mt-1.5">
					attached to your report automatically — copy it to share when
					asking for help elsewhere
				</p>
			</CardContent>
		</Card>
	);
}

interface DiagnosticsPanelProps {
	diagnostics: Diagnostics | null;
	open: boolean;
	setOpen: (fn: (v: boolean) => boolean) => void;
	copied: string;
	onCopyJson: () => void;
}

function DiagnosticsPanel({ diagnostics, open, setOpen, copied, onCopyJson }: DiagnosticsPanelProps) {
	return (
		<Card>
			<button
				type="button"
				onClick={() => setOpen((v) => !v)}
				aria-expanded={open}
				title={open ? "Collapse full diagnostics panel" : "Expand full diagnostics panel that will be attached to your report"}
				className="w-full flex items-center justify-between px-4 py-2 text-[var(--ds-text-secondary)] hover:bg-[var(--ds-bg-subtle)] focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-[var(--ds-focus-ring)] transition-colors"
			>
				<Eyebrow>full diagnostics that will be attached</Eyebrow>
				<span aria-hidden="true">{open ? "▲" : "▼"}</span>
			</button>
			{open && (
				<div className="border-t border-[var(--ds-border-subtle)]">
					<div className="flex justify-end px-3 pt-2">
						<Button
							type="button"
							variant="secondary"
							size="sm"
							disabled={!diagnostics}
							onClick={onCopyJson}
							title="Copy full diagnostics JSON to clipboard"
						>
							{copied === "json" ? "copied ✓" : "copy JSON"}
						</Button>
					</div>
					<div className="px-3 py-2 max-h-64 overflow-auto">
						{diagnostics ? (
							<CodeBlock>{JSON.stringify(diagnostics, null, 2)}</CodeBlock>
						) : (
							<p className="text-xs text-[var(--ds-text-muted)]">
								Loading…
							</p>
						)}
					</div>
				</div>
			)}
		</Card>
	);
}

function SubmitError({ result }: { result: SubmitResult | null }) {
	if (!result || result.ok) return null;
	return (
		<ElectricBorder color="var(--ds-decision-block)" borderRadius={6} className="!overflow-visible">
			<Alert tone="critical">
				{result.error ?? "Submission failed. Please try again."}
			</Alert>
		</ElectricBorder>
	);
}

interface ReportForm {
	category: Category;
	severity: Severity;
	subject: string;
	description: string;
	contactEmail: string;
	images: ImageFile[];
}

async function postFeedback(f: ReportForm): Promise<SubmitResult> {
	const form = new FormData();
	form.append("category", f.category);
	form.append("severity", f.severity);
	form.append("subject", f.subject.trim());
	form.append("description", f.description.trim());
	form.append("contact_email", f.contactEmail.trim());
	form.append("route", window.location.pathname);
	for (const { file } of f.images) {
		form.append("images", file, file.name);
	}
	const res = await fetch("/api/support/feedback", {
		method: "POST",
		headers: csrfHeaders(),
		body: form,
	});
	return readJsonAny<SubmitResult>(res);
}

export function SupportPage() {
	const [category, setCategory] = useState<Category>("issue");
	const [severity, setSeverity] = useState<Severity>("p3");
	const [subject, setSubject] = useState("");
	const [description, setDescription] = useState("");
	const [contactEmail, setEmail] = useState("");
	const att = useImageAttachments();
	const [submitting, setSubmitting] = useState(false);
	const submitLocked = useRoleDisabled("config_admin", submitting);
	const [result, setResult] = useState<SubmitResult | null>(null);
	const [diagOpen, setDiagOpen] = useState(false);
	const { copied, copyToClipboard } = useCopyToClipboard();

	useEmailPrefill(setEmail);

	const diagnostics = useDiagnostics();

	useDeepLinkPrefill(setCategory, setDescription);

	async function handleSubmit(e: React.FormEvent) {
		e.preventDefault();
		setSubmitting(true);
		setResult(null);

		try {
			const data = await postFeedback({
				category,
				severity,
				subject,
				description,
				contactEmail,
				images: att.images,
			});
			setResult(data);
			if (data.ok) {
				setSubject("");
				setDescription("");
				att.setImages([]);
			}
		} catch (err) {
			setResult(submitFailure(err));
		} finally {
			setSubmitting(false);
		}
	}

	return (
		<div className="max-w-2xl mx-auto space-y-5">
			<div>
				<SectionHeader level={1} title="Support &amp; Feedback" />
				<p className="mt-1 text-sm text-[var(--ds-text-secondary)]">
					Report a bug, request a feature, or ask a question.
				</p>
			</div>

			{result?.ok ? (
				<SubmitSuccess result={result} onReset={() => setResult(null)} />
			) : (
				<form onSubmit={handleSubmit} className="space-y-4">
					<CategoryPicker category={category} setCategory={setCategory} />

					<SeverityPicker category={category} severity={severity} setSeverity={setSeverity} />

					<DetailsFields
						subject={subject}
						setSubject={setSubject}
						description={description}
						setDescription={setDescription}
						contactEmail={contactEmail}
						setEmail={setEmail}
					/>

					<ImageDropzone att={att} />

					<EnvironmentCard
						diagnostics={diagnostics}
						copied={copied}
						onCopy={() => copyToClipboard(envSummary(diagnostics), "summary")}
					/>

					<DiagnosticsPanel
						diagnostics={diagnostics}
						open={diagOpen}
						setOpen={setDiagOpen}
						copied={copied}
						onCopyJson={() =>
							copyToClipboard(JSON.stringify(diagnostics, null, 2), "json")
						}
					/>

					<SubmitError result={result} />

					<span className="shrink-0 inline-block">
						<ClickSpark sparkColor="var(--color-brand)">
							<Button
								type="submit"
								variant="primary"
								disabled={submitLocked}
								title={roleLimit("config_admin")}
							>
								{submitting ? "submitting…" : "submit feedback"}
							</Button>
						</ClickSpark>
					</span>
				</form>
			)}
		</div>
	);
}
