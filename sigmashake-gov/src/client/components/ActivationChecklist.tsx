import { useState } from "react";
import type {
	ActivationChecklistState,
	ActivationMilestone,
	ActivationMilestoneId,
} from "../hooks/useActivationChecklist";
import { after } from "../lib/timers";
import { Button } from "./ui/button";

function CopyButton({ text, label }: { text: string; label: string }) {
	const [copied, setCopied] = useState(false);
	return (
		<Button
			type="button"
			variant="secondary"
			size="sm"
			onClick={() => {
				void navigator.clipboard.writeText(text);
				setCopied(true);
				after(1500, () => setCopied(false));
			}}
			aria-label={copied ? `Copied ${label} to clipboard` : `Copy ${label}`}
			title={copied ? "Copied to clipboard!" : `Copy: ${text}`}
		>
			{copied ? "Copied ✓" : "Copy"}
		</Button>
	);
}

interface NextStep {
	text: string;
	command: string;
	href: string;
	linkLabel: string;
}

const NEXT_STEPS: Record<ActivationMilestoneId, NextStep> = {
	"install-pack": {
		text: "Pick any guardrail on the Guardrails page — one click installs it.",
		command: "ssg hub pull safe-writes",
		href: "/guardrails",
		linkLabel: "Open Guardrails",
	},
	"deny-decision": {
		text: 'Install "Stop AI from erasing files", then ask your AI agent to recursively delete a scratch folder — SSG blocks it outright, before it ever reaches your shell.',
		command: "ssg hub pull no-destructive-fs",
		href: "/guardrails",
		linkLabel: "Open Guardrails",
	},
	"ask-decision": {
		text: 'Install "Protect your files from accidents", then ask your AI agent to add a dependency to package.json — SSG pauses and waits for your approval first.',
		command: "ssg hub pull safe-writes",
		href: "/guardrails",
		linkLabel: "Open Guardrails",
	},
	"force-decision": {
		text: "None of the starter packs force by default. Add this rule under .sigmashake/rules/, then ask your AI agent to run grep -r somewhere it can reach — SSG redirects it to rg instead of blocking or asking.",
		command:
			'rule prefer_ripgrep_over_grep {\n  IF command REGEX "\\bgrep\\s+-r\\b"\n  FORCE execution\n  MESSAGE "Use rg (ripgrep) instead of grep -r."\n}',
		href: "/rules",
		linkLabel: "Open Rules",
	},
};

const EVIDENCE_HREF: Record<ActivationMilestoneId, string> = {
	"install-pack": "/guardrails",
	"deny-decision": "/audit?decision=block",
	"ask-decision": "/audit?decision=ask",
	"force-decision": "/audit?decision=force",
};

function milestoneMarkStyle(done: boolean) {
	if (!done) {
		return {
			background: "var(--ds-bg-subtle)",
			color: "var(--ds-text-muted)",
			border: "1px solid var(--ds-border-subtle)",
		};
	}
	return {
		background:
			"color-mix(in oklab, var(--ds-decision-allow) 20%, transparent)",
		color: "var(--ds-decision-allow)",
		border:
			"1px solid color-mix(in oklab, var(--ds-decision-allow) 40%, transparent)",
	};
}

function milestoneLabelStyle(done: boolean) {
	return {
		color: done ? "var(--ds-text-secondary)" : "var(--ds-text-primary)",
		textDecoration: done ? "line-through" : "none",
	};
}

const COMMAND_CLASS_MULTILINE =
	"text-[11px] font-mono px-2 py-1.5 rounded-sm bg-[var(--ds-bg-subtle)] text-[var(--ds-text-primary)] whitespace-pre overflow-x-auto max-w-full";
const COMMAND_CLASS_SINGLE =
	"text-[11px] font-mono px-1.5 py-1 rounded-sm bg-[var(--ds-bg-subtle)] text-[var(--ds-text-primary)] whitespace-pre";

function MilestoneHeader({ milestone }: { milestone: ActivationMilestone }) {
	return (
		<div className="flex items-center gap-2.5">
			<span
				aria-hidden="true"
				className="flex h-5 w-5 shrink-0 items-center justify-center rounded-full text-[11px] font-semibold"
				style={milestoneMarkStyle(milestone.done)}
			>
				{milestone.done ? "✓" : ""}
			</span>
			<span
				className="text-[13px] font-medium"
				style={milestoneLabelStyle(milestone.done)}
			>
				{milestone.label}
			</span>
			<span className="sr-only">
				{milestone.done ? "— done" : "— not yet done"}
			</span>
			{milestone.done && (
				<a
					href={EVIDENCE_HREF[milestone.id]}
					className="ml-auto shrink-0 text-[11px] text-[var(--color-brand-text)] hover:underline"
					aria-label={`View ${milestone.label} evidence`}
				>
					View →
				</a>
			)}
		</div>
	);
}

function MilestoneNextStep({ milestone }: { milestone: ActivationMilestone }) {
	const step = NEXT_STEPS[milestone.id];
	const multiline = step.command.includes("\n");
	return (
		<div className="ml-[30px] flex flex-col gap-1.5">
			<p className="text-[12px] text-[var(--ds-text-secondary)] leading-snug">
				{step.text}
			</p>
			<div
				className={
					multiline
						? "flex flex-col gap-1.5 items-start"
						: "flex flex-wrap items-center gap-2"
				}
			>
				<pre
					className={multiline ? COMMAND_CLASS_MULTILINE : COMMAND_CLASS_SINGLE}
				>
					{step.command}
				</pre>
				<div className="flex items-center gap-2">
					<CopyButton text={step.command} label={`${milestone.label} command`} />
					<a
						href={step.href}
						className="text-[11.5px] font-medium text-[var(--color-brand-text)] hover:underline"
					>
						{step.linkLabel} →
					</a>
				</div>
			</div>
		</div>
	);
}

function MilestoneRow({ milestone }: { milestone: ActivationMilestone }) {
	return (
		<li
			data-testid={`activation-milestone-${milestone.id}`}
			data-done={milestone.done}
			className="flex flex-col gap-1.5 py-2.5 border-b border-[var(--ds-border-subtle)] last:border-b-0"
		>
			<MilestoneHeader milestone={milestone} />
			{!milestone.done && <MilestoneNextStep milestone={milestone} />}
		</li>
	);
}

export function ActivationChecklist({
	state,
}: {
	state: ActivationChecklistState;
}) {
	const { milestones, allDone, loading, dismissed, dismiss } = state;

	if (dismissed || loading) return null;

	const doneCount = milestones.filter((m) => m.done).length;

	return (
		<section
			id="activation-checklist"
			data-testid="activation-checklist"
			aria-label="Getting started checklist"
			className="sigma-glass rounded-sm border border-[var(--ds-border-subtle)] p-4"
		>
			<div className="flex items-start justify-between gap-3">
				<div className="min-w-0">
					<h2 className="text-[13px] font-semibold text-[var(--ds-text-primary)]">
						{allDone ? "You've seen SigmaShake work" : "Get your first win"}
					</h2>
					<p className="text-[12px] text-[var(--ds-text-secondary)] mt-0.5">
						{allDone
							? "A rule pack installed, and a real DENY, ASK, and FORCE decision — all confirmed live from your own activity."
							: `${doneCount} of ${milestones.length} — install a rule pack, then see it really block, ask, and force a live tool call.`}
					</p>
				</div>
				<button
					type="button"
					data-testid="activation-checklist-dismiss"
					onClick={dismiss}
					className="shrink-0 text-[var(--ds-text-muted)] hover:text-[var(--ds-text-primary)] text-[16px] leading-none cursor-pointer"
					aria-label="Dismiss the getting-started checklist"
					title="Dismiss — this won't show again."
				>
					×
				</button>
			</div>
			<ul className="mt-3" aria-label="Activation milestones">
				{milestones.map((m) => (
					<MilestoneRow key={m.id} milestone={m} />
				))}
			</ul>
		</section>
	);
}
