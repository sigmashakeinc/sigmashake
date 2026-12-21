import { useEffect, useRef, useState } from "react";
import { ClickSpark, ElectricBorder } from "../components/bits";
import { Button } from "../components/ui/button";
import { Alert } from "../components/ui/alert";
import { Card, CardContent, CardHeader } from "../components/ui/card";
import { Checkbox, Radio } from "../components/ui/check";
import { CodeBlock } from "../components/ui/code-block";
import { Input, Textarea } from "../components/ui/field";
import { DECISION_TEXT_CLASS } from "../components/ui/tone";
import { useSsgUpdate } from "../hooks/useSsgUpdate";
import { csrfHeaders } from "../lib/csrf";
import { after } from "../lib/timers";
import { readJsonAny } from "../lib/utils";
import { roleLimit, useRoleDisabled } from "../lib/whoami";
import { applyUiPrefs, collectUiPrefs } from "../lib/ui-prefs";

interface BundleFileRef {
	name: string;
	content: string;
}

interface ConfigBundle {
	rules: BundleFileRef[];
	presets: BundleFileRef[];
	config: string | null;
	budget: string | null;
	uiPrefs?: Record<string, string> | null;
}

interface PlanItem {
	kind: string;
	name: string;
	action: string;
	reason?: string;
}

interface ApplyResult {
	ok?: boolean;
	dryRun?: boolean;
	mode?: string;
	plan?: PlanItem[];
	backupDir?: string | null;
	counts?: { added: number; updated: number; removed: number; skipped: number };
	reconcile?: { ok: boolean; upserted?: number; error?: string };
	error?: string;
}

type Msg = { kind: "ok" | "err"; text: string } | null;
const SEMVER_RE = /^\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?$/;

const NO_NATIVE_PICKER_REASONS = new Set([
	"use_in_app_browser",
	"no_picker_found",
	"no_display",
	"spawn_failed",
]);

function changeCount(c?: ApplyResult["counts"]): number {
	if (!c) return 0;
	return c.added + c.updated + c.removed;
}

const NO_PICKER_TEXT =
	"No file picker available here — drop the bundle below or paste its JSON.";

function msgClass(msg: NonNullable<Msg>): string {
	return `text-sm ${
		msg.kind === "ok" ? DECISION_TEXT_CLASS.allow : DECISION_TEXT_CLASS.block
	}`;
}

function errText(e: unknown): string {
	return e instanceof Error ? e.message : String(e);
}

interface RollbackGuardInput {
	storeManaged: boolean;
	valid: boolean;
	target: string;
	running: string | null | undefined;
}

function rollbackBlockText(g: RollbackGuardInput): string | null {
	if (g.storeManaged) {
		return "This install is store-managed; use the store update history to change versions.";
	}
	if (!g.valid) return "Enter an exact version such as 1.0.7.";
	if (g.target === g.running) return "That version is already running.";
	return null;
}

export function useRollback() {
	const { runningVersion, storeManaged, rollbackTo, applyState } = useSsgUpdate();
	const [rollbackVersion, setRollbackVersion] = useState("");
	const [rollbackArmed, setRollbackArmed] = useState(false);
	const [rollbackMsg, setRollbackMsg] = useState<Msg>(null);

	useEffect(() => {
		if (!rollbackArmed) return;
		return after(4000, () => setRollbackArmed(false));
	}, [rollbackArmed]);

	const rollbackTarget = rollbackVersion.trim();
	const rollbackTargetValid = SEMVER_RE.test(rollbackTarget);
	const rollbackBusy =
		applyState.phase === "running" || applyState.phase === "restarting";

	async function doRollback() {
		const blocked = rollbackBlockText({
			storeManaged,
			valid: rollbackTargetValid,
			target: rollbackTarget,
			running: runningVersion,
		});
		if (blocked) {
			setRollbackMsg({ kind: "err", text: blocked });
			return;
		}
		if (!rollbackArmed) {
			setRollbackArmed(true);
			setRollbackMsg({
				kind: "ok",
				text: "Click rollback again to confirm. SSG will restart.",
			});
			return;
		}
		setRollbackArmed(false);
		setRollbackMsg(null);
		await rollbackTo(rollbackTarget);
	}

	function onVersionChange(value: string) {
		setRollbackVersion(value);
		setRollbackArmed(false);
		setRollbackMsg(null);
	}

	return {
		runningVersion,
		storeManaged,
		applyState,
		rollbackVersion,
		rollbackArmed,
		rollbackMsg,
		rollbackTarget,
		rollbackBusy,
		doRollback,
		onVersionChange,
	};
}

type Rollback = ReturnType<typeof useRollback>;

function rollbackButtonLabel(busy: boolean, armed: boolean): string {
	if (busy) return "Rolling back…";
	return armed ? "Confirm rollback" : "Rollback SSG";
}

function RollbackAlert({ rb }: { rb: Rollback }) {
	const { rollbackMsg, applyState } = rb;
	if (!rollbackMsg && applyState.phase === "idle") return null;
	return (
		<Alert
			tone={
				rollbackMsg?.kind === "err" || applyState.phase === "error"
					? "critical"
					: "warn"
			}
		>
			{rollbackMsg?.text || applyState.statusLine}
			{applyState.howToUpdate ? ` ${applyState.howToUpdate}` : ""}
			{applyState.recovery ? ` ${applyState.recovery}` : ""}
		</Alert>
	);
}

export function RollbackCard({ rb }: { rb: Rollback }) {
	const { rollbackBusy, storeManaged, rollbackTarget, runningVersion } = rb;
	const rollbackLocked = useRoleDisabled("exec", rollbackBusy || storeManaged || !rollbackTarget);
	return (
		<Card>
			<CardHeader>
				<h2 className="font-medium">Recover from an SSG update</h2>
			</CardHeader>
			<CardContent className="space-y-3">
				<p className="text-sm opacity-70">
					Roll back the local ssg binary to an exact version, then use the
					bundle importer below if you need to restore settings. Config files
					are not overwritten by rollback.
				</p>
				<div className="flex flex-wrap items-center gap-3">
					<Input
						placeholder="Version, e.g. 1.0.7"
						value={rb.rollbackVersion}
						onChange={(e) => rb.onVersionChange(e.target.value)}
						disabled={rollbackBusy || storeManaged}
						aria-label="SSG version to roll back to"
					/>
					<span className="inline-block shrink-0">
						<ClickSpark sparkColor="var(--color-decision-block)">
							<Button
								variant="danger"
								onClick={rb.doRollback}
								disabled={rollbackLocked}
								title={roleLimit("exec", "Install the exact SSG version and restart the local daemon")}
							>
								{rollbackButtonLabel(rollbackBusy, rb.rollbackArmed)}
							</Button>
						</ClickSpark>
					</span>
					<span className="text-sm opacity-70">
						Current: {runningVersion ? `v${runningVersion}` : "unknown"}
					</span>
				</div>
				<RollbackAlert rb={rb} />
			</CardContent>
		</Card>
	);
}

interface ExportOptions {
	incConfig: boolean;
	incPresets: boolean;
	incHub: boolean;
	incBudget: boolean;
	label: string;
}

function exportQuery(o: ExportOptions): string {
	const p = new URLSearchParams();
	if (!o.incConfig) p.set("config", "0");
	if (!o.incPresets) p.set("presets", "0");
	if (!o.incHub) p.set("hub", "0");
	if (!o.incBudget) p.set("budget", "0");
	if (o.label.trim()) p.set("label", o.label.trim());
	return p.toString();
}

function downloadBundleText(finalText: string): void {
	const blob = new Blob([finalText], { type: "application/json" });
	const url = URL.createObjectURL(blob);
	const a = document.createElement("a");
	a.href = url;
	a.download = "ssg-config-bundle.json";
	document.body.appendChild(a);
	a.click();
	a.remove();
	URL.revokeObjectURL(url);
}

function exportSummary(bundle: ConfigBundle): string {
	const extras: string[] = [];
	if (bundle.config) extras.push("config.toml");
	if (bundle.budget) extras.push("spend & usage limits");
	if (bundle.uiPrefs && Object.keys(bundle.uiPrefs).length > 0)
		extras.push("UI preferences");
	return (
		`Downloaded ${bundle.rules.length} rule(s), ` +
		`${bundle.presets.length} preset(s)` +
		(extras.length ? `, ${extras.join(", ")}.` : ".")
	);
}

async function exportAndDownload(
	opts: ExportOptions,
	incUiPrefs: boolean,
): Promise<ConfigBundle> {
	const r = await fetch(`/api/json/config/export?${exportQuery(opts)}`, {
		headers: csrfHeaders(),
	});
	if (!r.ok) throw new Error(`HTTP ${r.status}`);
	const text = await r.text();
	const bundle = JSON.parse(text) as ConfigBundle;
	if (incUiPrefs) {
		bundle.uiPrefs = collectUiPrefs();
	}
	downloadBundleText(JSON.stringify(bundle, null, 2) + "\n");
	return bundle;
}

function useExportBundle() {
	const [incConfig, setIncConfig] = useState(true);
	const [incPresets, setIncPresets] = useState(true);
	const [incHub, setIncHub] = useState(true);
	const [incBudget, setIncBudget] = useState(true);
	const [incUiPrefs, setIncUiPrefs] = useState(true);
	const [label, setLabel] = useState("");
	const [exporting, setExporting] = useState(false);
	const [exportMsg, setExportMsg] = useState<Msg>(null);

	async function doExport() {
		setExporting(true);
		setExportMsg(null);
		try {
			const bundle = await exportAndDownload(
				{ incConfig, incPresets, incHub, incBudget, label },
				incUiPrefs,
			);
			setExportMsg({ kind: "ok", text: exportSummary(bundle) });
		} catch (e) {
			setExportMsg({ kind: "err", text: errText(e) });
		} finally {
			setExporting(false);
		}
	}

	return {
		incConfig,
		setIncConfig,
		incPresets,
		setIncPresets,
		incHub,
		setIncHub,
		incBudget,
		setIncBudget,
		incUiPrefs,
		setIncUiPrefs,
		label,
		setLabel,
		exporting,
		exportMsg,
		doExport,
	};
}

type ExportState = ReturnType<typeof useExportBundle>;

function ExportCard({ ex }: { ex: ExportState }) {
	return (
		<Card>
			<CardHeader>
				<h2 className="font-medium">Export your settings</h2>
			</CardHeader>
			<CardContent className="space-y-3">
				<p className="text-sm opacity-70">
					Bundles config.toml, every rule file, presets, your installed hub
					rulesets, spend &amp; usage limits, and UI preferences into one
					JSON file.
				</p>
				<div className="flex flex-col gap-1 text-sm">
					<Checkbox label="Include config.toml" checked={ex.incConfig} onChange={(e) => ex.setIncConfig(e.target.checked)} />
					<Checkbox label="Include presets" checked={ex.incPresets} onChange={(e) => ex.setIncPresets(e.target.checked)} />
					<Checkbox label="Include hub-ruleset list" checked={ex.incHub} onChange={(e) => ex.setIncHub(e.target.checked)} />
					<Checkbox label="Include spend &amp; usage limits" checked={ex.incBudget} onChange={(e) => ex.setIncBudget(e.target.checked)} />
					<Checkbox label="Include UI preferences (theme, font scale, layout…)" checked={ex.incUiPrefs} onChange={(e) => ex.setIncUiPrefs(e.target.checked)} />
				</div>
				<Input
					className="w-full"
					placeholder="Optional label (e.g. Acme team baseline)"
					value={ex.label}
					onChange={(e) => ex.setLabel(e.target.value)}
				/>
				<div className="flex items-center gap-3">
					<span className="inline-block shrink-0">
						<ClickSpark sparkColor="var(--ss-brand)">
							<Button
								onClick={ex.doExport}
								disabled={ex.exporting}
								title="Download your settings as a portable JSON bundle"
							>
								{ex.exporting ? "Exporting…" : "Download bundle"}
							</Button>
						</ClickSpark>
					</span>
					{ex.exportMsg && (
						<span className={msgClass(ex.exportMsg)}>{ex.exportMsg.text}</span>
					)}
				</div>
			</CardContent>
		</Card>
	);
}

interface PickFileResponse {
	ok: boolean;
	name?: string;
	content?: string;
	reason?: string;
	error?: string;
}

type PickOutcome = "loaded" | "cancelled" | "fallback" | "error";

function classifyPick(j: PickFileResponse): PickOutcome {
	if (j.ok && typeof j.content === "string") return "loaded";
	if (j.reason === "user_cancelled") return "cancelled";
	if (j.reason && NO_NATIVE_PICKER_REASONS.has(j.reason)) return "fallback";
	return "error";
}

function applyBundleUiPrefs(bundleText: string): string | null {
	try {
		const parsed = JSON.parse(bundleText) as ConfigBundle;
		if (parsed.uiPrefs && typeof parsed.uiPrefs === "object") {
			applyUiPrefs(parsed.uiPrefs);
			return "UI preferences applied — reload to see them take effect.";
		}
	} catch {
	}
	return null;
}

function importSummary(j: ApplyResult): string {
	const c = j.counts;
	return `Imported: ${c?.added ?? 0} added, ${c?.updated ?? 0} updated, ${c?.removed ?? 0} removed.${j.backupDir ? ` Backup → ${j.backupDir}` : ""}`;
}

interface ImportSink {
	setPreview: (v: ApplyResult | null) => void;
	setFileName: (v: string) => void;
	setBundleText: (v: string) => void;
	setImportMsg: (v: Msg) => void;
}

type PickEffect =
	| { kind: "load"; name: string; content: string }
	| { kind: "browse" }
	| { kind: "error"; text: string }
	| { kind: "none" };

function describePick(j: PickFileResponse): PickEffect {
	const outcome = classifyPick(j);
	if (outcome === "loaded") {
		return { kind: "load", name: j.name ?? "bundle.json", content: j.content ?? "" };
	}
	if (outcome === "fallback") return { kind: "browse" };
	if (outcome === "error") {
		return { kind: "error", text: j.error ?? "Could not open the file picker." };
	}
	return { kind: "none" };
}

function usePickBundle(sink: ImportSink) {
	const [picking, setPicking] = useState(false);
	const browseInputRef = useRef<HTMLInputElement | null>(null);

	function openBrowseInput(): boolean {
		try {
			browseInputRef.current?.click();
			return true;
		} catch {
			return false;
		}
	}

	function browseOrExplain() {
		if (!openBrowseInput()) {
			sink.setImportMsg({ kind: "err", text: NO_PICKER_TEXT });
		}
	}

	const effects: Record<PickEffect["kind"], (eff: PickEffect) => void> = {
		load: (eff) => {
			const e = eff as Extract<PickEffect, { kind: "load" }>;
			sink.setPreview(null);
			sink.setFileName(e.name);
			sink.setBundleText(e.content);
		},
		browse: browseOrExplain,
		error: (eff) => {
			const e = eff as Extract<PickEffect, { kind: "error" }>;
			sink.setImportMsg({ kind: "err", text: e.text });
		},
		none: () => undefined,
	};

	async function pickViaNative() {
		setPicking(true);
		sink.setImportMsg(null);
		try {
			const r = await fetch("/api/json/pick-file", {
				method: "POST",
				headers: csrfHeaders(),
			});
			const eff = describePick(await readJsonAny<PickFileResponse>(r));
			effects[eff.kind](eff);
		} catch {
			browseOrExplain();
		} finally {
			setPicking(false);
		}
	}

	return { picking, browseInputRef, pickViaNative };
}

async function requestImport(
	bundleText: string,
	mode: string,
	dryRun: boolean,
): Promise<ApplyResult> {
	const r = await fetch("/api/json/config/import", {
		method: "POST",
		headers: { "content-type": "application/json", ...csrfHeaders() },
		body: JSON.stringify({ text: bundleText, mode, dryRun }),
	});
	const j = await readJsonAny<ApplyResult>(r);
	if (!r.ok || j.error) throw new Error(j.error ?? `HTTP ${r.status}`);
	return j;
}

interface ImportRequestInput {
	bundleText: string;
	mode: "merge" | "replace";
	applyUiPrefsOnImport: boolean;
	sink: ImportSink;
	setUiPrefsNote: (v: string | null) => void;
}

function uiPrefsNoteFor(enabled: boolean, bundleText: string): string | null {
	if (!enabled || !bundleText.trim()) return null;
	return applyBundleUiPrefs(bundleText);
}

function useImportRequest(input: ImportRequestInput) {
	const { bundleText, mode, applyUiPrefsOnImport, sink, setUiPrefsNote } = input;
	const [busy, setBusy] = useState(false);

	async function postImport(dryRun: boolean): Promise<ApplyResult | null> {
		if (!bundleText.trim()) {
			sink.setImportMsg({ kind: "err", text: "Choose a bundle file first." });
			return null;
		}
		setBusy(true);
		sink.setImportMsg(null);
		try {
			return await requestImport(bundleText, mode, dryRun);
		} catch (e) {
			sink.setImportMsg({ kind: "err", text: errText(e) });
			return null;
		} finally {
			setBusy(false);
		}
	}

	async function doPreview() {
		const j = await postImport(true);
		if (!j) return;
		sink.setPreview(j);
		if (changeCount(j.counts) === 0) {
			sink.setImportMsg({ kind: "ok", text: "Already up to date — nothing to apply." });
		}
	}

	async function doApply() {
		const j = await postImport(false);
		if (!j) return;
		setUiPrefsNote(null);
		const note = uiPrefsNoteFor(applyUiPrefsOnImport, bundleText);
		if (note) setUiPrefsNote(note);
		sink.setPreview(null);
		sink.setBundleText("");
		sink.setFileName("");
		sink.setImportMsg({ kind: "ok", text: importSummary(j) });
	}

	return { busy, doPreview, doApply };
}

function useImportBundle() {
	const [bundleText, setBundleText] = useState("");
	const [fileName, setFileName] = useState("");
	const [applyUiPrefsOnImport, setApplyUiPrefsOnImport] = useState(true);
	const [uiPrefsNote, setUiPrefsNote] = useState<string | null>(null);
	const [mode, setMode] = useState<"merge" | "replace">("merge");
	const [preview, setPreview] = useState<ApplyResult | null>(null);
	const [importMsg, setImportMsg] = useState<Msg>(null);
	const sink: ImportSink = { setPreview, setFileName, setBundleText, setImportMsg };
	const pick = usePickBundle(sink);
	const req = useImportRequest({
		bundleText,
		mode,
		applyUiPrefsOnImport,
		sink,
		setUiPrefsNote,
	});

	async function onFile(e: React.ChangeEvent<HTMLInputElement>) {
		const file = e.target.files?.[0];
		if (!file) return;
		setFileName(file.name);
		setPreview(null);
		setImportMsg(null);
		setBundleText(await file.text());
	}

	function onPaste(value: string) {
		setBundleText(value);
		setFileName(value.trim() ? "(pasted)" : "");
		setPreview(null);
		setImportMsg(null);
	}

	return {
		bundleText,
		fileName,
		applyUiPrefsOnImport,
		setApplyUiPrefsOnImport,
		uiPrefsNote,
		mode,
		setMode,
		preview,
		importMsg,
		busy: req.busy,
		picking: pick.picking,
		browseInputRef: pick.browseInputRef,
		onFile,
		onPaste,
		pickViaNative: pick.pickViaNative,
		doPreview: req.doPreview,
		doApply: req.doApply,
	};
}

type ImportState = ReturnType<typeof useImportBundle>;

function ImportPickRow({ im }: { im: ImportState }) {
	const locked = useRoleDisabled("config_admin", im.picking);
	return (
		<div className="flex flex-wrap items-center gap-3">
			<Button
				onClick={im.pickViaNative}
				disabled={locked}
				title={roleLimit("config_admin", "Open the native file picker to select a settings bundle to import")}
			>
				{im.picking ? "Opening…" : "Choose bundle file…"}
			</Button>
			<Button
				variant="ghost"
				size="sm"
				className="underline decoration-dotted"
				onClick={() => im.browseInputRef.current?.click()}
			>
				or browse
			</Button>
			<input
				ref={im.browseInputRef}
				type="file"
				accept="application/json,.json"
				onChange={im.onFile}
				className="hidden"
				tabIndex={-1}
				aria-hidden="true"
			/>
			{im.fileName && (
				<span className="text-sm opacity-70">Loaded: {im.fileName}</span>
			)}
		</div>
	);
}

function ImportPaste({ im }: { im: ImportState }) {
	return (
		<details className="text-sm">
			<summary
				className="cursor-pointer opacity-70 select-none"
				title="Expand to paste bundle JSON directly instead of choosing a file"
			>
				Or paste the bundle JSON
			</summary>
			<Textarea
				className="w-full mt-2 font-mono text-xs"
				rows={5}
				placeholder='{"rules":[…],"presets":[…],"config":"…"}'
				value={im.bundleText}
				onChange={(e) => im.onPaste(e.target.value)}
			/>
		</details>
	);
}

function ApplyButton({ im }: { im: ImportState }) {
	const locked = useRoleDisabled("config_admin", im.busy || !im.preview);
	if (im.mode === "replace") {
		return (
			<ElectricBorder borderRadius={6} color="var(--color-decision-block)">
				<ClickSpark sparkColor="var(--color-decision-block)">
					<Button
						variant="danger"
						onClick={im.doApply}
						disabled={locked}
						title={roleLimit("config_admin", "Apply bundle in replace mode — overwrites all local rules with the bundle's contents")}
					>
						Apply
					</Button>
				</ClickSpark>
			</ElectricBorder>
		);
	}
	return (
		<span className="inline-block shrink-0">
			<ClickSpark sparkColor="var(--ss-brand)">
				<Button
					variant="primary"
					onClick={im.doApply}
					disabled={locked}
					title={roleLimit("config_admin", "Apply bundle in merge mode — adds and updates rules while keeping local-only rules")}
				>
					Apply
				</Button>
			</ClickSpark>
		</span>
	);
}

function ImportActionRow({ im }: { im: ImportState }) {
	const locked = useRoleDisabled("config_admin", im.busy || !im.bundleText);
	return (
		<div className="flex items-center gap-3">
			<Button
				variant="secondary"
				onClick={im.doPreview}
				disabled={locked}
				title={roleLimit("config_admin", "Dry-run the import to preview which files would be added, updated, or removed")}
			>
				Preview changes
			</Button>
			<ApplyButton im={im} />
			{im.importMsg && (
				<span className={msgClass(im.importMsg)}>{im.importMsg.text}</span>
			)}
		</div>
	);
}

function UiPrefsNoteAlert({ note }: { note: string | null }) {
	if (!note) return null;
	return (
		<Alert
			tone="warn"
			action={
			<Button
				variant="secondary"
				size="sm"
				onClick={() => window.location.reload()}
				title="Reload the page to apply the imported UI preferences"
			>
				Reload now
			</Button>
			}
		>
			{note}
		</Alert>
	);
}

function planLine(p: PlanItem): string {
	return `${p.action.padEnd(7)} ${p.kind === "config" ? "" : `${p.kind}/`}${p.name}`;
}

function PlanPreview({ preview }: { preview: ApplyResult | null }) {
	const shownPlan = preview?.plan?.filter((p) => p.action !== "skip") ?? [];
	if (shownPlan.length === 0) return null;
	return <CodeBlock className="max-h-64">{shownPlan.map(planLine).join("\n")}</CodeBlock>;
}

function ImportCard({ im }: { im: ImportState }) {
	return (
		<Card>
			<CardHeader>
				<h2 className="font-medium">Import a shared bundle</h2>
			</CardHeader>
			<CardContent className="space-y-3">
				<p className="text-sm opacity-70">
					Apply a bundle from a teammate. Overwritten files are backed up
					first. Preview the changes before applying.
				</p>
				<ImportPickRow im={im} />
				<ImportPaste im={im} />
				<div className="flex items-center gap-4 text-sm">
					<Radio name="import-mode" label="Merge (keep my local-only rules)" checked={im.mode === "merge"} onChange={() => im.setMode("merge")} />
					<Radio name="import-mode" label="Replace (mirror the bundle)" checked={im.mode === "replace"} onChange={() => im.setMode("replace")} />
				</div>
				<Checkbox label="Apply UI preferences from bundle (if present)" checked={im.applyUiPrefsOnImport} onChange={(e) => im.setApplyUiPrefsOnImport(e.target.checked)} />
				<ImportActionRow im={im} />
				<UiPrefsNoteAlert note={im.uiPrefsNote} />
				<PlanPreview preview={im.preview} />
			</CardContent>
		</Card>
	);
}

export function BackupPage() {
	const rb = useRollback();
	const ex = useExportBundle();
	const im = useImportBundle();

	return (
		<div className="p-4 space-y-4 max-w-3xl">
			<header>
				<h1 className="text-lg font-semibold">Export &amp; Import</h1>
				<p className="text-sm opacity-70">
					Share your full settings snapshot — rules, config, spend &amp; usage
					limits, and UI preferences — with teammates or another machine.
					Secrets (tokens, audit log) are never included.
				</p>
			</header>

			<RollbackCard rb={rb} />
			<ExportCard ex={ex} />
			<ImportCard im={im} />
		</div>
	);
}
