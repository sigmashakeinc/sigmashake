import { useEffect, useId, useRef, useState } from "react";
import { Button } from "../../ui/button";
import { Input } from "../../ui/field";
import type {
	LivingSourceState,
	LivingSourceStatus,
	PeerValidationError,
} from "./living-peers";

export interface LivingHostsPopoverProps {
	sources: readonly LivingSourceState[];
	addPeer(input: {
		label?: string;
		baseUrl: string;
		token?: string;
	}): PeerValidationError[];
	removePeer(id: string): void;
	className?: string;
}

const STATUS_DOT_CLASS: Record<LivingSourceStatus, string> = {
	ok: "status-dot bg-[var(--color-decision-allow)] pulse-soft",
	error: "status-dot bg-[var(--ds-decision-block)]",
	unauthorized: "status-dot bg-[var(--ds-decision-ask)]",
	unreachable: "status-dot bg-[var(--color-fg-4)] opacity-70",
};

const STATUS_LABEL: Record<LivingSourceStatus, string> = {
	ok: "ok",
	error: "error",
	unauthorized: "unauthorized",
	unreachable: "unreachable",
};

function sourceTitle(s: LivingSourceState): string {
	const parts = [STATUS_LABEL[s.status]];
	if (s.host) parts.push(s.host);
	if (s.os) parts.push(s.os);
	if (s.lastError) parts.push(s.lastError);
	return parts.join(" · ");
}

function usePopoverDismiss(
	open: boolean,
	rootRef: React.RefObject<HTMLDivElement | null>,
	buttonRef: React.RefObject<HTMLButtonElement | null>,
	setOpen: (next: boolean) => void,
): void {
	useEffect(() => {
		if (!open) return undefined;
		const onDown = (e: MouseEvent): void => {
			if (!rootRef.current?.contains(e.target as Node)) setOpen(false);
		};
		const onKey = (e: KeyboardEvent): void => {
			if (e.key === "Escape") {
				setOpen(false);
				buttonRef.current?.focus();
			}
		};
		document.addEventListener("mousedown", onDown);
		document.addEventListener("keydown", onKey);
		return () => {
			document.removeEventListener("mousedown", onDown);
			document.removeEventListener("keydown", onKey);
		};
	}, [open, rootRef, buttonRef, setOpen]);
}

interface PeerForm {
	label: string;
	setLabel(next: string): void;
	baseUrl: string;
	setBaseUrl(next: string): void;
	token: string;
	setToken(next: string): void;
	errors: PeerValidationError[];
	handleAdd(e: React.FormEvent): void;
}

function usePeerForm(addPeer: LivingHostsPopoverProps["addPeer"]): PeerForm {
	const [label, setLabel] = useState("");
	const [baseUrl, setBaseUrl] = useState("");
	const [token, setToken] = useState("");
	const [errors, setErrors] = useState<PeerValidationError[]>([]);

	const handleAdd = (e: React.FormEvent): void => {
		e.preventDefault();
		const result = addPeer({
			label: label.trim() || undefined,
			baseUrl: baseUrl.trim(),
			token: token.trim() || undefined,
		});
		if (result.length > 0) {
			setErrors(result);
			return;
		}
		setLabel("");
		setBaseUrl("");
		setToken("");
		setErrors([]);
	};
	return {
		label,
		setLabel,
		baseUrl,
		setBaseUrl,
		token,
		setToken,
		errors,
		handleAdd,
	};
}

function HostRow({
	source: s,
	removePeer,
}: {
	source: LivingSourceState;
	removePeer(id: string): void;
}): React.ReactElement {
	return (
		<li
			className="flex items-center gap-2 px-2.5 py-1.5 text-[11px]"
			title={sourceTitle(s)}
		>
			<span aria-hidden="true" className={STATUS_DOT_CLASS[s.status]} />
			<span className="min-w-0 flex-1">
				<span className="block truncate font-mono text-[var(--color-fg-2)]">
					{s.label}
					{s.host && s.host !== s.label ? ` · ${s.host}` : ""}
				</span>
				{s.kind === "peer" && s.baseUrl && (
					<span className="block truncate text-[10px] text-[var(--color-fg-4)]">
						{s.baseUrl}
					</span>
				)}
			</span>
			<span className="shrink-0 text-[10px] text-[var(--color-fg-4)]">
				{STATUS_LABEL[s.status]}
			</span>
			{s.kind === "peer" && (
				<Button
					type="button"
					variant="ghost"
					size="sm"
					onClick={() => removePeer(s.id)}
					aria-label={`Remove peer ${s.label}`}
					title="Remove peer"
					className="min-h-6 shrink-0 px-1 hover:shadow-[inset_0_-2px_0_var(--ds-decision-block)]"
				>
					✕
				</Button>
			)}
		</li>
	);
}

function AddPeerForm({ form }: { form: PeerForm }): React.ReactElement {
	return (
		<form
			onSubmit={form.handleAdd}
			className="space-y-1.5 border-t border-[var(--color-line-1)] p-2.5"
		>
			<p className="text-[10px] font-mono uppercase tracking-wider text-[var(--color-fg-4)]">
				Add peer daemon
			</p>
			<Input
				controlSize="sm"
				type="text"
				value={form.label}
				onChange={(e) => form.setLabel(e.target.value)}
				placeholder="Label (optional)"
				aria-label="Peer label"
				className="w-full text-[11px]"
			/>
			<Input
				controlSize="sm"
				type="text"
				value={form.baseUrl}
				onChange={(e) => form.setBaseUrl(e.target.value)}
				placeholder="https://host:7901"
				aria-label="Peer base URL"
				className="w-full text-[11px]"
			/>
			<Input
				controlSize="sm"
				type="password"
				value={form.token}
				onChange={(e) => form.setToken(e.target.value)}
				placeholder="Token (optional)"
				aria-label="Peer auth token"
				autoComplete="off"
				className="w-full text-[11px]"
			/>
			{form.errors.length > 0 && (
				<ul className="space-y-0.5">
					{form.errors.map((err) => (
						<li
							key={err.field}
							className="text-[10px] text-[var(--ds-text-primary)] underline decoration-[var(--ds-decision-block)] decoration-2 underline-offset-2"
						>
							{err.message}
						</li>
					))}
				</ul>
			)}
			<Button
				type="submit"
				variant="outline"
				size="sm"
				className="w-full font-mono text-[10px] uppercase tracking-wider"
			>
				Add
			</Button>
		</form>
	);
}

function hostsChipTitle(peerCount: number, anyDegraded: boolean): string {
	if (peerCount === 0) return "Hosts — local daemon only";
	return `Hosts — local + ${peerCount} peer${peerCount === 1 ? "" : "s"}${anyDegraded ? " (one or more degraded)" : ""}`;
}

export function LivingHostsPopover({
	sources,
	addPeer,
	removePeer,
	className,
}: LivingHostsPopoverProps): React.ReactElement {
	const [open, setOpen] = useState(false);
	const form = usePeerForm(addPeer);

	const rootRef = useRef<HTMLDivElement>(null);
	const buttonRef = useRef<HTMLButtonElement>(null);
	const dialogId = useId();

	usePopoverDismiss(open, rootRef, buttonRef, setOpen);

	const peerCount = sources.filter((s) => s.kind === "peer").length;
	const anyDegraded = sources.some(
		(s) => s.kind === "peer" && s.status !== "ok",
	);

	return (
		<div ref={rootRef} className={`relative ${className ?? ""}`}>
			<Button
				ref={buttonRef}
				type="button"
				variant="outline"
				size="sm"
				aria-haspopup="dialog"
				aria-expanded={open}
				aria-controls={open ? dialogId : undefined}
				onClick={() => setOpen((o) => !o)}
				title={hostsChipTitle(peerCount, anyDegraded)}
				className="min-w-8 gap-1 font-mono text-[10px] uppercase tracking-wider"
			>
				<span
					aria-hidden="true"
					className={
						anyDegraded
							? "status-dot bg-[var(--ds-decision-ask)]"
							: "status-dot bg-[var(--color-decision-allow)]"
					}
				/>
				<span>hosts</span>
				{peerCount > 0 && (
					<span className="text-[var(--color-fg-4)]">{peerCount + 1}</span>
				)}
			</Button>
			{open && (
				<div
					id={dialogId}
					role="dialog"
					aria-label="Living Graph hosts"
					className="absolute right-0 z-50 mt-1 w-72 overflow-hidden rounded-sm border border-[var(--color-line-1)] bg-[var(--color-surface-1)] shadow-lg"
				>
					<ul className="max-h-56 overflow-y-auto py-1">
						{sources.map((s) => (
							<HostRow key={s.id} source={s} removePeer={removePeer} />
						))}
					</ul>
					<AddPeerForm form={form} />
				</div>
			)}
		</div>
	);
}
