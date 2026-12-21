import {
	Fragment,
	useCallback,
	useEffect,
	useRef,
	useState,
	type ChangeEvent,
	type KeyboardEvent,
	type ReactElement,
	type ReactNode,
} from "react";
import { BAR_TOOL_IDS, type BarToolId } from "./barLayout";
import { Button } from "../components/ui/button";
import { useConfigGuardToggle } from "../hooks/useConfigGuard";
import type { GuardToggle } from "../hooks/useGuard";
import { useMemoryGuardToggle } from "../hooks/useMemoryGuard";
import { useRuleWriteProtection } from "../hooks/useRuleWriteProtection";
import { roleLimit, useCan, useRoleDisabled } from "../lib/whoami";
import { after } from "../lib/timers";
import {
	MSG_CAPTURE_CANCELLED,
	MSG_TERMINAL_NOT_READY,
	captureDisplayFrame,
	checkAttachFile,
	isCaptureCancelled,
	isDisplayCaptureSupported,
	syncRulesToDb,
	uploadShellFile,
} from "../terminal/shellCapture";
import { trackUpload } from "../terminal/terminalDrop";

export const BAR_BTN =
	"min-h-6 px-2 text-[10px] font-medium " +
	"aria-pressed:border-[var(--ds-color-primary)] aria-pressed:bg-[var(--ds-color-primary)] aria-pressed:text-[var(--ds-button-primary-fg)] " +
	"aria-expanded:border-[var(--ds-color-primary)] aria-expanded:bg-[var(--ds-color-primary)] aria-expanded:text-[var(--ds-button-primary-fg)]";

const STATUS_TTL_MS = 10_000;

export type ShellBarStatus = { kind: "info" | "error"; text: string } | null;

export function ShellBarStatusText({ status }: { status: ShellBarStatus }): ReactElement | null {
	if (status === null) return null;
	return (
		<span
			className="home-terminal-shell-bar-status"
			role={status.kind === "error" ? "alert" : "status"}
			data-kind={status.kind}
			title={status.text}
		>
			{status.text}
		</span>
	);
}

export function RuleLockButton({
	enforced,
	loaded,
	saving,
	onToggle,
}: {
	enforced: boolean;
	loaded: boolean;
	saving: boolean;
	onToggle: () => void;
}): ReactElement {
	const state = loaded ? (enforced ? "ON" : "OFF") : "…";
	const off = useRoleDisabled("config_admin", !loaded || saving);
	return (
		<Button variant="outline" size="sm"
			type="button"
			className={BAR_BTN}
			aria-pressed={loaded ? enforced : undefined}
			disabled={off}
			onClick={onToggle}
			title={roleLimit(
				"config_admin",
				enforced
					? "Rule lock is ON: AI agents cannot edit .rules files. Click to turn it OFF (humans only)"
					: "Rule lock is OFF: AI agents can edit .rules files. Click to turn it ON",
			)}
		>
			Rule lock: {state}
		</Button>
	);
}

const MSG_ATTACH_BLOCKED = "Focus a pane of this host to attach files";

function attachTitle(blocked: boolean, normal: string): string | undefined {
	return roleLimit("exec", blocked ? MSG_ATTACH_BLOCKED : normal);
}

function guardButtonTitle(label: string, enabled: boolean, locked: boolean): string | undefined {
	if (locked) return roleLimit("config_admin");
	return enabled
		? `${label} is ON: AI-agent files are watched. Click to turn it OFF (humans only)`
		: `${label} is OFF: nothing is watched. Click to turn it ON`;
}

export function GuardToggleButton({
	label,
	enabled,
	loaded,
	supported,
	saving,
	locked = false,
	onToggle,
}: {
	label: string;
	enabled: boolean;
	loaded: boolean;
	supported: boolean;
	saving: boolean;
	locked?: boolean;
	onToggle: () => void;
}): ReactElement | null {
	if (!supported) return null;
	const state = loaded ? (enabled ? "ON" : "OFF") : "…";
	return (
		<Button variant="outline" size="sm"
			type="button"
			className={`${BAR_BTN} home-terminal-shell-bar-btn`}
			data-state={loaded ? (enabled ? "on" : "off") : undefined}
			aria-pressed={loaded ? enabled : undefined}
			disabled={!loaded || saving || locked}
			onClick={onToggle}
			title={guardButtonTitle(label, enabled, locked)}
		>
			{label}: {state}
		</Button>
	);
}

export function ShellBarGuardButtons({
	configGuard,
	memoryGuard,
	locked = false,
}: {
	configGuard: GuardToggle;
	memoryGuard: GuardToggle;
	locked?: boolean;
}): ReactElement {
	return (
		<>
			<GuardToggleButton
				label="Config Guard"
				enabled={configGuard.enabled}
				loaded={configGuard.loaded}
				supported={configGuard.supported}
				saving={configGuard.toggling}
				locked={locked}
				onToggle={() => void configGuard.setEnabled(!configGuard.enabled)}
			/>
			<GuardToggleButton
				label="Memory Guard"
				enabled={memoryGuard.enabled}
				loaded={memoryGuard.loaded}
				supported={memoryGuard.supported}
				saving={memoryGuard.toggling}
				locked={locked}
				onToggle={() => void memoryGuard.setEnabled(!memoryGuard.enabled)}
			/>
		</>
	);
}

export function SyncRulesControl({
	confirming,
	busy,
	onAsk,
	onConfirm,
	onCancel,
}: {
	confirming: boolean;
	busy: boolean;
	onAsk: () => void;
	onConfirm: () => void;
	onCancel: () => void;
}): ReactElement {
	const askRef = useRef<HTMLButtonElement | null>(null);
	const cancelRef = useRef<HTMLButtonElement | null>(null);
	const wasConfirming = useRef(false);
	const off = useRoleDisabled("config_admin", busy);

	useEffect(() => {
		if (confirming) {
			cancelRef.current?.focus();
		} else if (wasConfirming.current) {
			askRef.current?.focus();
		}
		wasConfirming.current = confirming;
	}, [confirming]);

	if (!confirming) {
		return (
			<Button variant="outline" size="sm"
				ref={askRef}
				type="button"
				className={BAR_BTN}
				disabled={off}
				onClick={onAsk}
				title={roleLimit("config_admin", "Overwrite the rule database from the .rules files")}
			>
				Sync rules
			</Button>
		);
	}
	return (
		<span
			className="home-terminal-shell-bar-confirm"
			role="group"
			aria-label="Confirm rule sync"
			onKeyDown={(event: KeyboardEvent<HTMLSpanElement>) => {
				if (event.key === "Escape") onCancel();
			}}
		>
			<span id="shell-sync-confirm-text">
				Sync overwrites the rule DB from the .rules files.
			</span>
			<Button variant="outline" size="sm"
				type="button"
				className={BAR_BTN}
				aria-describedby="shell-sync-confirm-text"
				disabled={off}
				title={roleLimit("config_admin")}
				onClick={onConfirm}
			>
				Confirm sync
			</Button>
			<Button variant="outline" size="sm"
				ref={cancelRef}
				type="button"
				className={BAR_BTN}
				onClick={onCancel}
			>
				Cancel
			</Button>
		</span>
	);
}

export type AttachResult = { ok: true; path: string } | { ok: false; message: string };

export async function attachOneFile(
	file: File,
	onAttachPath: (path: string) => boolean,
	fetchImpl: typeof fetch,
	focusedSessionId: string | null,
): Promise<AttachResult> {
	const uploaded = await uploadShellFile(file, fetchImpl, focusedSessionId);
	if (!uploaded.ok) return { ok: false, message: uploaded.message };
	if (!onAttachPath(uploaded.paste ?? uploaded.path)) {
		return { ok: false, message: MSG_TERMINAL_NOT_READY };
	}
	return { ok: true, path: uploaded.path };
}

export async function attachFilesInOrder(
	files: readonly File[],
	attachOne: (file: File) => Promise<AttachResult>,
): Promise<{ attached: string[]; failed: string[] }> {
	const attached: string[] = [];
	const failed: string[] = [];
	for (const file of files) {
		const problem = checkAttachFile(file);
		if (problem !== null) {
			failed.push(`${file.name}: ${problem}`);
			continue;
		}
		const result = await attachOne(file);
		if (result.ok) attached.push(result.path);
		else failed.push(`${file.name}: ${result.message}`);
	}
	return { attached, failed };
}

export function uploadingText(count: number): string {
	return count === 1 ? "Uploading file…" : `Uploading ${count} files…`;
}

export function attachSummary(
	attached: string[],
	failed: string[],
): { kind: "info" | "error"; text: string } {
	const saved = `Attached: ${attached.join(", ")}`;
	if (failed.length === 0) return { kind: "info", text: saved };
	const failedText = `Failed: ${failed.join("; ")}`;
	return {
		kind: "error",
		text: attached.length === 0 ? failedText : `${saved}. ${failedText}`,
	};
}

export interface ShellBarToolsProps {
	onAttachPath: (path: string) => boolean;
	getFocusedSessionId?: () => string | null;
	attachBlocked?: boolean;
	captureSupported?: boolean;
}

type StatusValue = NonNullable<ShellBarStatus>;

function captureErrorStatus(err: unknown): StatusValue {
	if (isCaptureCancelled(err)) return { kind: "info", text: MSG_CAPTURE_CANCELLED };
	return {
		kind: "error",
		text: `Capture failed: ${err instanceof Error ? err.message : String(err)}`,
	};
}

async function captureAndAttach(
	attachFile: (file: File) => Promise<AttachResult>,
): Promise<StatusValue> {
	try {
		const frame = await captureDisplayFrame();
		const result = await trackUpload(attachFile(frame));
		return result.ok
			? attachSummary([result.path], [])
			: { kind: "error", text: result.message };
	} catch (err) {
		return captureErrorStatus(err);
	}
}

function takePickedFiles(input: HTMLInputElement): File[] {
	const files = Array.from(input.files ?? []);
	input.value = "";
	return files;
}

function useErrorStatus(
	label: string,
	error: string | null,
	setStatus: (s: ShellBarStatus) => void,
) {
	useEffect(() => {
		if (error !== null) {
			setStatus({ kind: "error", text: `${label}: ${error}` });
		}
	}, [error]);
}

export function ShellBarTools(props: ShellBarToolsProps): ReactElement {
	const parts = useShellBarTools(props);
	return (
		<>
			{BAR_TOOL_IDS.map((id) => (
				<Fragment key={id}>{parts[id]}</Fragment>
			))}
		</>
	);
}

export function useShellBarTools({
	onAttachPath,
	getFocusedSessionId = () => null,
	attachBlocked = false,
	captureSupported = isDisplayCaptureSupported(),
}: ShellBarToolsProps): Record<BarToolId, ReactNode> {
	const rule = useRuleWriteProtection();
	const configGuard = useConfigGuardToggle();
	const memoryGuard = useMemoryGuardToggle();
	const [status, setStatus] = useState<ShellBarStatus>(null);
	const [busy, setBusy] = useState(false);
	const [confirming, setConfirming] = useState(false);
	const fileInputRef = useRef<HTMLInputElement | null>(null);
	const uploadOff = useRoleDisabled("exec", busy);
	const guardLocked = !useCan("config_admin");

	useEffect(() => {
		if (status === null) return;
		return after(STATUS_TTL_MS, () => setStatus(null));
	}, [status]);

	useErrorStatus("Rule lock", rule.error, setStatus);

	useErrorStatus("Config Guard", configGuard.error, setStatus);
	useErrorStatus("Memory Guard", memoryGuard.error, setStatus);

	const attachFile = useCallback(
		(file: File): Promise<AttachResult> =>
			attachOneFile(file, onAttachPath, fetch, getFocusedSessionId()),
		[onAttachPath, getFocusedSessionId],
	);

	const capture = useCallback(async () => {
		if (busy) return;
		setBusy(true);
		setStatus({ kind: "info", text: "Pick a screen to capture…" });
		try {
			setStatus(await captureAndAttach(attachFile));
		} finally {
			setBusy(false);
		}
	}, [busy, attachFile]);

	const onFilePicked = useCallback(
		async (event: ChangeEvent<HTMLInputElement>) => {
			const files = takePickedFiles(event.currentTarget);
			if (files.length === 0 || busy) return;
			setBusy(true);
			setStatus({
				kind: "info",
				text: uploadingText(files.length),
			});
			try {
				const { attached, failed } = await trackUpload(
					attachFilesInOrder(files, attachFile),
				);
				setStatus(attachSummary(attached, failed));
			} finally {
				setBusy(false);
			}
		},
		[busy, attachFile],
	);

	const runSync = useCallback(async () => {
		setConfirming(false);
		setBusy(true);
		setStatus({ kind: "info", text: "Syncing rules…" });
		try {
			const outcome = await syncRulesToDb();
			setStatus({ kind: outcome.ok ? "info" : "error", text: outcome.message });
		} finally {
			setBusy(false);
		}
	}, []);

	return {
		"tool-status": status === null ? null : <ShellBarStatusText status={status} />,
		capture: captureSupported ? (
			<Button variant="outline" size="sm"
				type="button"
				aria-label="Capture screenshot"
				title={attachTitle(attachBlocked, "Capture a screenshot and attach it to the terminal")}
				className={BAR_BTN}
				disabled={uploadOff || attachBlocked}
				onClick={() => void capture()}
			>
				Capture
			</Button>
		) : null,
		attach: (
			<>
				<Button variant="outline" size="sm"
					type="button"
					aria-label="Attach files"
					title={attachTitle(attachBlocked, "Attach files to the terminal (any type, up to 20 MB each)")}
					className={BAR_BTN}
					disabled={uploadOff || attachBlocked}
					onClick={() => fileInputRef.current?.click()}
				>
					Attach
				</Button>
				<input
					ref={fileInputRef}
					type="file"
					multiple
					hidden
					tabIndex={-1}
					aria-hidden="true"
					onChange={(event) => void onFilePicked(event)}
				/>
			</>
		),
		"rule-lock": (
			<RuleLockButton
				enforced={rule.enforced}
				loaded={rule.loaded}
				saving={rule.saving}
				onToggle={() => void rule.setEnforced(!rule.enforced)}
			/>
		),
		"config-guard": configGuard.supported ? (
			<GuardToggleButton
				label="Config Guard"
				enabled={configGuard.enabled}
				loaded={configGuard.loaded}
				supported={configGuard.supported}
				saving={configGuard.toggling}
				locked={guardLocked}
				onToggle={() => void configGuard.setEnabled(!configGuard.enabled)}
			/>
		) : null,
		"memory-guard": memoryGuard.supported ? (
			<GuardToggleButton
				label="Memory Guard"
				enabled={memoryGuard.enabled}
				loaded={memoryGuard.loaded}
				supported={memoryGuard.supported}
				saving={memoryGuard.toggling}
				locked={guardLocked}
				onToggle={() => void memoryGuard.setEnabled(!memoryGuard.enabled)}
			/>
		) : null,
		"sync-rules": (
			<SyncRulesControl
				confirming={confirming}
				busy={busy}
				onAsk={() => setConfirming(true)}
				onConfirm={() => void runSync()}
				onCancel={() => setConfirming(false)}
			/>
		),
	};
}
