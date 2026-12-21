import { localTimeNote } from "./anomalyModel";

const LEVELS: ReadonlyArray<{ name: string; text: string }> = [
	{ name: "Watch", text: "Worth a glance. You do not need to act unless it repeats." },
	{ name: "Look into it", text: "Check the cause today." },
	{ name: "Act now", text: "Check the cause now." },
];

export function HowToRead() {
	return (
		<details
			data-role="how-to-read"
			className="rounded-[var(--ss-radius-md)] border border-[var(--ds-border-subtle)] bg-[var(--ds-bg-surface)] px-3 py-2 text-[12px] text-[var(--ds-text-secondary)]"
		>
			<summary className="cursor-pointer font-medium text-[var(--ds-text-primary)]">
				How to read this page
			</summary>
			<div className="flex flex-col gap-2 pt-2">
				<p className="m-0">{localTimeNote(Date.now())}</p>
				<p className="m-0">
					Each signal is compared with its own recent normal. Normal is a weighted average of recent
					time buckets, so it follows slow changes. A chart marks a point when the value is far from
					that normal.
				</p>
				<p className="m-0">
					A signal needs 12 samples before it is scored. Until then it is Still learning, and it has
					no finding.
				</p>
				<p className="m-0">Each finding has a level. The level tells you how soon to look.</p>
				<dl className="m-0 flex flex-col gap-1">
					{LEVELS.map((l) => (
						<div key={l.name} className="flex flex-wrap gap-x-2">
							<dt className="font-semibold text-[var(--ds-text-primary)]">{l.name}</dt>
							<dd className="m-0">{l.text}</dd>
						</div>
					))}
				</dl>
				<p className="m-0">
					A finding is a reason to check. It is not proof of an attack. Most findings have a
					harmless cause. Each card lists likely causes and what to check.
				</p>
			</div>
		</details>
	);
}
