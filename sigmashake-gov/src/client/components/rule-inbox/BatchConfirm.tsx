import { useEffect, useState } from "react";
import { after } from "../../lib/timers";
import { roleLimit, useRoleDisabled } from "../../lib/whoami";
import type { InboxProposal } from "../RuleInboxPopup";
import { Button } from "../ui/button";
import { Sheet } from "../ui/sheet";
import { INSTALL_CAP, chunksByTarget, installConfirmLabel } from "./triage-model";
import { ruleText, sanitize } from "./untrusted-text";

export interface BatchConfirmProps {
	open: boolean;
	mode: "ignore" | "install" | "archive";
	count: number;
	autoCount?: number | null;
	bucketLabel: string | null;
	items: readonly InboxProposal[];
	settleMs: number;
	busy: boolean;
	error: string | null;
	progress?: string | null;
	onConfirm(): void;
	onCancel(): void;
}

const PRE_CLASS =
	"max-h-40 overflow-auto whitespace-pre-wrap break-words rounded-[var(--ss-radius-md)] bg-[var(--ds-bg-subtle)] p-2 font-mono text-xs text-[var(--ds-text-primary)]";

function ruleIdsOf(p: InboxProposal): string[] {
	return [...new Set(p.blocks.map((b) => b.ruleId))];
}

export function installCounts(items: readonly InboxProposal[]): { rules: number; files: number; newFiles: number } {
	const files = new Set(items.map((p) => p.targetRel));
	const fresh = new Set(items.filter((p) => p.newTarget).map((p) => p.targetRel));
	const rules = items.reduce((sum, p) => sum + ruleIdsOf(p).length, 0);
	return { rules, files: files.size, newFiles: fresh.size };
}

function itemLine(p: InboxProposal): string {
	const decisions = p.preview === null ? "" : p.preview.decisions.join(", ");
	const change = p.kind === "add" ? "new" : "replaces";
	return [decisions, change, sanitize(p.targetRel)].filter((part) => part !== "").join(" · ");
}

function InstallItem({ proposal, brief = false }: { proposal: InboxProposal; brief?: boolean }) {
	const ids = sanitize(ruleIdsOf(proposal).join(", "));
	return (
		<li className="space-y-1" data-ri-item={proposal.id}>
			<p className="break-words font-mono text-xs font-medium">{ids}</p>
			<p className="break-all text-xs text-[var(--ds-text-muted)]">{itemLine(proposal)}</p>
			{!brief &&
				proposal.blocks.map((block, index) => (
					<pre
						key={`${block.ruleId}-${index}`}
						tabIndex={0}
						role="group"
						aria-label={`New rule ${sanitize(block.ruleId)}`}
						className={PRE_CLASS}
					>
						{ruleText(block.newText)}
					</pre>
				))}
		</li>
	);
}

function ItemList({ items, install }: { items: readonly InboxProposal[]; install: boolean }) {
	if (items.length === 0) return null;
	return (
		<>
			{!install && (
				<p className="mb-2 break-words text-xs text-[var(--ds-text-primary)]">
					{`${items.length} ${items.length === 1 ? "rule" : "rules"} will be ignored:`}
				</p>
			)}
			<ul className="space-y-3">
				{items.map((p) => (
					<InstallItem key={`${p.id}:${p.sha}`} proposal={p} brief={!install} />
				))}
			</ul>
		</>
	);
}

function useSettled(open: boolean, install: boolean, sig: string, settleMs: number): boolean {
	const [readySig, setReadySig] = useState<string | null>(null);
	useEffect(() => {
		setReadySig(null);
		if (!open || !install || settleMs <= 0) return undefined;
		return after(settleMs, () => setReadySig(sig));
	}, [open, install, sig, settleMs]);
	return !install || settleMs <= 0 || readySig === sig;
}

interface Texts {
	label: string;
	title: string;
	subtitle: string;
}

function installTexts(items: readonly InboxProposal[]): Texts {
	const c = installCounts(items);
	return {
		label: installConfirmLabel(c.rules, c.newFiles, c.files),
		title: "Install selected rules",
		subtitle: "Read each rule. Nothing installs until you confirm. The daemon checks every rule again.",
	};
}

function ignoreTexts(count: number, bucketLabel: string | null): Texts {
	return {
		label: `Ignore ${count}`,
		title: bucketLabel === null ? "Ignore selected rules" : `Ignore all in ${bucketLabel}`,
		subtitle: "An ignored rule stays hidden until its staged file changes. You can undo right after.",
	};
}

function archiveTexts(count: number, autoCount: number | null): Texts {
	const auto = autoCount === null ? 0 : Math.min(Math.max(0, autoCount), count);
	if (auto > 0) {
		const older = count - auto;
		const parts = [
			...(older > 0 ? [`${older} older ${older === 1 ? "version" : "versions"}`] : []),
			`${auto} automatic ${auto === 1 ? "install" : "installs"}`,
		];
		return {
			label: `Clear ${count}`,
			title: "Clear installed and older",
			subtitle: `Clear ${count} ${count === 1 ? "row" : "rows"}: ${parts.join(" and ")}. Move their staged files to an archive folder. No installed rule changes, and nothing is deleted. You can undo right after.`,
		};
	}
	const rules = `${count} installed and older ${count === 1 ? "rule" : "rules"}`;
	return {
		label: `Clear ${count}`,
		title: "Clear installed and older",
		subtitle: `Move the staged files of ${rules} to an archive folder. No installed rule changes, and nothing is deleted. You can undo right after.`,
	};
}

function actionOff(busy: boolean, ready: boolean, install: boolean, items: number): boolean {
	return busy || !ready || (install && items === 0);
}

function RunNotes({ install, items, progress }: { install: boolean; items: readonly InboxProposal[]; progress?: string | null }) {
	const steps = install && items.length > INSTALL_CAP ? chunksByTarget(items).length : 0;
	return (
		<>
			{progress != null && (
				<p aria-live="polite" className="mb-2 break-words text-sm text-[var(--ds-text-primary)]">
					{progress}
				</p>
			)}
			{steps > 0 && (
				<p className="mb-2 break-words text-sm text-[var(--ds-text-primary)]">
					{`The install runs in ${steps} steps of at most ${INSTALL_CAP} rules. The daemon lists each rule that it refuses after the run.`}
				</p>
			)}
		</>
	);
}

export function BatchConfirm(props: BatchConfirmProps) {
	const { open, mode, count, autoCount = 0, bucketLabel, items, settleMs, busy, error, progress, onConfirm, onCancel } = props;
	const install = mode === "install";
	const sig = items.map((p) => `${p.id}:${p.sha}:${p.planSha}`).join("\n");
	const ready = useSettled(open, install, sig, settleMs);
	const texts = install ? installTexts(items) : mode === "archive" ? archiveTexts(count, autoCount) : ignoreTexts(count, bucketLabel);
	const replaces = items.filter((p) => p.kind === "replace" || p.kind === "mixed").length;
	const off = useRoleDisabled("config_admin", actionOff(busy, ready, install, items.length));
	return (
		<Sheet
			open={open}
			onClose={onCancel}
			title={texts.title}
			subtitle={texts.subtitle}
			footer={
				<>
					<Button type="button" variant="outline" onClick={onCancel} disabled={busy}>
						Cancel
					</Button>
					<Button type="button" variant="primary" onClick={onConfirm} disabled={off} title={roleLimit("config_admin")}>
						{texts.label}
					</Button>
				</>
			}
		>
			{error !== null && (
				<p role="alert" className="mb-2 break-words text-xs text-[var(--ds-text-primary)]">
					{error}
				</p>
			)}
			<RunNotes install={install} items={items} progress={progress} />
			{install && replaces > 0 && (
				<p className="mb-2 break-words text-xs text-[var(--ds-text-primary)]">
					{`${replaces} of these rules ${replaces === 1 ? "replaces" : "replace"} an installed rule. Each keeps the same action or a stricter one, and the same priority or a higher one. ${replaces === 1 ? "The new rule can match something different." : "The new rules can match something different."}`}
				</p>
			)}
			<ItemList items={items} install={install} />
		</Sheet>
	);
}
