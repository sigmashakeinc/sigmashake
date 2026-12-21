import { Alert } from "../components/ui/alert";
import { Badge } from "../components/ui/badge";
import { Card, CardContent, CardHeader } from "../components/ui/card";
import { Button } from "../components/ui/button";
import { EmptyState } from "../components/ui/empty-state";
import { Eyebrow, SectionHeader } from "../components/ui/section-header";
import { ClickSpark, CountUp, Noise } from "../components/bits";
import { useFetch } from "../hooks/useFetch";

interface ChangelogSection {
	title?: string;
	body?: string | string[];
	items?: string[];
}

interface ChangelogEntry {
	version?: string;
	date?: string;
	title?: string;
	body?: string | string[];
	sections?: ChangelogSection[];
}

interface ChangelogResponse {
	entries?: ChangelogEntry[];
}

function formatDate(value?: string): string {
	if (!value) return "Undated";
	const dateOnly = /^(\d{4})-(\d{2})-(\d{2})$/.exec(value);
	const date = dateOnly
		? new Date(Number(dateOnly[1]), Number(dateOnly[2]) - 1, Number(dateOnly[3]))
		: new Date(value);
	if (Number.isNaN(date.getTime())) return value;
	return new Intl.DateTimeFormat(undefined, {
		year: "numeric",
		month: "short",
		day: "numeric",
	}).format(date);
}

function bodyLines(body?: string | string[]): string[] {
	if (Array.isArray(body)) return body.filter(Boolean);
	if (typeof body !== "string") return [];
	return body
		.split(/\n+/)
		.map((line) => line.trim())
		.filter(Boolean);
}

function sortEntries(entries: ChangelogEntry[]): ChangelogEntry[] {
	return [...entries].sort((a, b) => {
		const left = a.date ? Date.parse(a.date) : Number.NEGATIVE_INFINITY;
		const right = b.date ? Date.parse(b.date) : Number.NEGATIVE_INFINITY;
		if (Number.isNaN(left) && Number.isNaN(right)) return 0;
		if (Number.isNaN(left)) return 1;
		if (Number.isNaN(right)) return -1;
		return right - left;
	});
}

function LineList({ lines }: { lines: string[] }) {
	if (lines.length === 0) return null;
	return (
		<div className="flex flex-col gap-2 text-[12px] leading-6 text-[var(--color-fg-2)]">
			{lines.map((line, lineIndex) => (
				<p key={lineIndex}>{line}</p>
			))}
		</div>
	);
}

function ItemList({ items }: { items?: string[] | undefined }) {
	if (!items?.length) return null;
	return (
		<ul className="list-disc space-y-1 pl-5 text-[12px] leading-6 text-[var(--color-fg-2)]">
			{items.map((item, itemIndex) => (
				<li key={itemIndex}>{item}</li>
			))}
		</ul>
	);
}

function SectionBlock({ section }: { section: ChangelogSection }) {
	return (
		<section className="flex flex-col gap-2">
			{section.title ? (
				<Eyebrow as="h2">{section.title}</Eyebrow>
			) : null}
			<LineList lines={bodyLines(section.body)} />
			<ItemList items={section.items} />
		</section>
	);
}

function SectionList({ sections }: { sections?: ChangelogSection[] | undefined }) {
	if (!sections?.length) return null;
	return (
		<div className="flex flex-col gap-4">
			{sections.map((section, sectionIndex) => (
				<SectionBlock
					key={`${section.title ?? "section"}-${sectionIndex}`}
					section={section}
				/>
			))}
		</div>
	);
}

function EntryHeader({ entry, index }: { entry: ChangelogEntry; index: number }) {
	return (
		<CardHeader>
			<div className="flex flex-col gap-2 sm:flex-row sm:items-start sm:justify-between">
				<div className="min-w-0">
					<div className="flex flex-wrap items-center gap-2">
						<span className="text-[13px] font-semibold text-[var(--color-fg-0)]">
							{entry.title || entry.version || "Release"}
						</span>
						{index === 0 ? (
							<Badge variant="outline">Latest</Badge>
						) : null}
					</div>
					<div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-[var(--color-fg-3)]">
						{entry.version ? (
							<span className="font-mono text-[var(--color-fg-2)]">
								{entry.version}
							</span>
						) : null}
						<span>{formatDate(entry.date)}</span>
					</div>
				</div>
			</div>
		</CardHeader>
	);
}

function EntryCard({ entry, index }: { entry: ChangelogEntry; index: number }) {
	return (
		<Card>
			<EntryHeader entry={entry} index={index} />
			<CardContent className="flex flex-col gap-4">
				<LineList lines={bodyLines(entry.body)} />
				<SectionList sections={entry.sections} />
			</CardContent>
		</Card>
	);
}

function EntryList({ entries }: { entries: ChangelogEntry[] }) {
	if (entries.length === 0) {
		return (
			<div className="relative overflow-hidden rounded-[var(--ss-radius-xl)]">
				<Noise patternAlpha={6} />
				<EmptyState title="No changelog entries yet." />
			</div>
		);
	}
	return (
		<div className="flex flex-col gap-4">
			{entries.map((entry, index) => (
				<EntryCard
					key={`${entry.version ?? "entry"}-${entry.date ?? index}`}
					entry={entry}
					index={index}
				/>
			))}
		</div>
	);
}

function ChangelogToolbar({ count, refetch }: { count: number; refetch: () => void }) {
	return (
		<div className="flex flex-col gap-2 sm:flex-row sm:items-end sm:justify-between">
			<div>
				<SectionHeader level={1} title="Changelog" />
				<p className="mt-1 max-w-2xl text-sm leading-snug text-[var(--ds-text-secondary)]">
					Recent dashboard and runtime changes, ordered by release date.
				</p>
			</div>
			<div className="flex items-center gap-2">
				<span className="text-[11px] text-[var(--color-fg-3)] tabular-nums">
					<CountUp to={count} duration={0.5} />{" "}
					{count === 1 ? "entry" : "entries"}
				</span>
				<span className="inline-block">
					<ClickSpark sparkColor="var(--color-brand)">
						<Button variant="secondary" onClick={refetch}>
							Refresh
						</Button>
					</ClickSpark>
				</span>
			</div>
		</div>
	);
}

export function ChangelogPage() {
	const { data, loading, error, refetch } =
		useFetch<ChangelogResponse>("/api/json/changelog");

	const entries = sortEntries(data?.entries ?? []);

	if (loading && !data) {
		return (
			<div
				role="status"
				aria-busy="true"
				className="p-6 text-[var(--color-fg-3)]"
			>
				Loading changelog…
			</div>
		);
	}

	if (error && !data) {
		return (
			<div className="flex flex-col gap-3 p-6">
				<Alert tone="critical">Failed to load changelog: {error}</Alert>
				<div>
					<span className="inline-block">
						<ClickSpark sparkColor="var(--color-brand)">
							<Button variant="secondary" onClick={refetch}>
								Retry
							</Button>
						</ClickSpark>
					</span>
				</div>
			</div>
		);
	}

	return (
		<div className="flex flex-col gap-4 p-4 sm:p-6">
			<ChangelogToolbar count={entries.length} refetch={refetch} />

			{error && data ? (
				<Alert tone="warn">
					Showing cached results. Latest refresh failed: {error}
				</Alert>
			) : null}

			<EntryList entries={entries} />
		</div>
	);
}
