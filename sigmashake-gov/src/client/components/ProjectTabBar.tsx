import {
	type ReactElement,
	useCallback,
	useEffect,
	useLayoutEffect,
	useRef,
	useState,
} from "react";
import { useFetch } from "../hooks/useFetch";
import { useSseEvents } from "../hooks/useSseEvents";
import { ALL_PROJECTS, useActiveProject } from "../hooks/useActiveProject";
import { useHiddenProjects } from "../hooks/useHiddenProjects";
import { cn } from "../lib/utils";
import { Eyebrow } from "./ui/section-header";
import { Tabs, type TabItem } from "./ui/tabs";

const TAB_BASE =
	"min-h-[var(--ss-row-h)] shrink-0 rounded-[var(--ss-radius-sm)] border font-mono text-xs font-semibold " +
	"transition-colors duration-[var(--ds-duration-fast)]";
const TAB_IDLE =
	"border-transparent bg-transparent text-[var(--ds-text-secondary)] hover:text-[var(--ds-text-primary)]";
const TAB_FOCUS =
	"focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--ds-focus-ring)]";
const LIVE_DOT =
	"size-1.5 rounded-full bg-[var(--ds-decision-allow)] animate-pulse motion-reduce:animate-none";

interface ProjectSummary {
	id: string;
	label: string;
	cwd: string | null;
	session_count: number;
	active_count: number;
	last_activity: number;
	clients: string[];
}

interface ProjectsEnvelope {
	projects: ProjectSummary[];
	total_sessions: number;
}

function tabLabel(label: string, count: number, live: boolean) {
	return (
		<>
			{live && <span className={LIVE_DOT} />}
			<span className="max-w-[180px] truncate font-mono text-xs">{label}</span>
			<span className="tabular-nums text-[var(--ds-text-muted)]">{count}</span>
		</>
	);
}

export function overflowEdges(
	scrollLeft: number,
	clientWidth: number,
	scrollWidth: number,
): { start: boolean; end: boolean } {
	return {
		start: scrollLeft > 1,
		end: scrollLeft + clientWidth < scrollWidth - 1,
	};
}

export function scrollDeltaForTab(
	tabLeft: number,
	tabRight: number,
	viewLeft: number,
	viewRight: number,
	pad: number,
): number {
	if (tabLeft < viewLeft) return tabLeft - viewLeft - pad;
	if (tabRight > viewRight) return tabRight - viewRight + pad;
	return 0;
}

const EDGE_PAD = 8;

function scrollSelectedTabIntoView(el: HTMLElement | null): void {
	const tab = el?.querySelector<HTMLElement>('[role="tab"][aria-selected="true"]');
	if (!el || !tab) return;
	const v = el.getBoundingClientRect();
	const t = tab.getBoundingClientRect();
	const delta = scrollDeltaForTab(t.left, t.right, v.left, v.right, EDGE_PAD);
	if (delta !== 0) el.scrollLeft += delta;
}

export function ProjectTabStrip({
	items,
	value,
	onChange,
}: {
	items: ReadonlyArray<TabItem>;
	value: string;
	onChange: (next: string) => void;
}): ReactElement {
	const scrollRef = useRef<HTMLDivElement>(null);
	const [edges, setEdges] = useState({ start: false, end: false });

	const measure = useCallback(() => {
		const el = scrollRef.current;
		if (!el) return;
		const next = overflowEdges(el.scrollLeft, el.clientWidth, el.scrollWidth);
		setEdges((prev) =>
			prev.start === next.start && prev.end === next.end ? prev : next,
		);
	}, []);

	useLayoutEffect(() => {
		scrollSelectedTabIntoView(scrollRef.current);
		measure();
	}, [value, items, measure]);

	useEffect(() => {
		const el = scrollRef.current;
		if (!el || typeof ResizeObserver === "undefined") return;
		const ro = new ResizeObserver(measure);
		ro.observe(el);
		if (el.firstElementChild) ro.observe(el.firstElementChild);
		return () => ro.disconnect();
	}, [measure]);

	return (
		<div
			className="ss-tabstrip"
			data-edge-start={edges.start ? "true" : "false"}
			data-edge-end={edges.end ? "true" : "false"}
		>
			<div ref={scrollRef} className="ss-tabstrip-scroll" onScroll={measure}>
				<Tabs
					aria-label="Projects"
					className="shrink-0"
					items={items}
					value={value}
					onChange={onChange}
				/>
			</div>
		</div>
	);
}

const HIDDEN_BTN_COMMON = [
	TAB_BASE,
	TAB_IDLE,
	"border-[var(--ds-border-subtle)] hover:border-[var(--ds-border-strong)]",
	TAB_FOCUS,
];

function HiddenProjectsList({
	hiddenProjects,
	restoreProject,
	restoreAll,
}: {
	hiddenProjects: ProjectSummary[];
	restoreProject: (id: string) => void;
	restoreAll: () => void;
}) {
	return (
		<>
			<span className="h-4 w-px shrink-0 bg-[var(--ds-border-subtle)]" />
			{hiddenProjects.map((p) => (
				<button
					key={p.id}
					type="button"
					onClick={() => restoreProject(p.id)}
					title={`Add “${p.label}” back to the switcher`}
					className={cn(
						"flex cursor-pointer items-center gap-1 border-dashed px-2",
						...HIDDEN_BTN_COMMON,
					)}
				>
					<span aria-hidden>+</span>
					<span className="max-w-[140px] truncate">{p.label}</span>
				</button>
			))}
			{hiddenProjects.length > 1 && (
				<button
					type="button"
					onClick={restoreAll}
					title="Restore all hidden projects to the switcher"
					className={cn(
						"shrink-0 cursor-pointer rounded-[var(--ss-radius-xs)] px-1.5 py-1 font-mono text-xs text-[var(--ds-text-secondary)]",
						"underline-offset-2 transition hover:text-[var(--ds-text-primary)] hover:underline",
						TAB_FOCUS,
					)}
				>
					Restore all
				</button>
			)}
		</>
	);
}

function HiddenProjects({
	hiddenProjects,
	showHidden,
	setShowHidden,
	restoreProject,
	restoreAll,
}: {
	hiddenProjects: ProjectSummary[];
	showHidden: boolean;
	setShowHidden: (update: (v: boolean) => boolean) => void;
	restoreProject: (id: string) => void;
	restoreAll: () => void;
}) {
	return (
		<>
			<button
				type="button"
				onClick={() => setShowHidden((v) => !v)}
				aria-expanded={showHidden}
				title="Projects you've removed from the switcher — add them back"
				className={cn("cursor-pointer border-dashed px-2", ...HIDDEN_BTN_COMMON)}
			>
				{showHidden ? "− hide list" : `+ ${hiddenProjects.length} hidden`}
			</button>
			{showHidden && (
				<HiddenProjectsList
					hiddenProjects={hiddenProjects}
					restoreProject={restoreProject}
					restoreAll={restoreAll}
				/>
			)}
		</>
	);
}

function useProjects() {
	const [tick, setTick] = useState(0);
	const { data } = useFetch<ProjectsEnvelope>("/api/json/projects", [tick]);

	const counters = useSseEvents(["activity-updated", "session-lifecycle"]);
	const activitySignal =
		(counters["activity-updated"] ?? 0) + (counters["session-lifecycle"] ?? 0);
	useEffect(() => {
		if (activitySignal > 0) setTick((t) => t + 1);
	}, [activitySignal]);

	return {
		allProjects: data?.projects ?? [],
		totalSessions: data?.total_sessions ?? 0,
	};
}

function useActiveProjectFallback(
	activeProject: string,
	hidden: ReadonlySet<string>,
	allProjects: ProjectSummary[],
	setActiveProject: (id: string) => void,
) {
	useEffect(() => {
		if (activeProject !== ALL_PROJECTS && hidden.has(activeProject)) {
			setActiveProject(ALL_PROJECTS);
		}
	}, [activeProject, hidden, setActiveProject]);

	useEffect(() => {
		if (
			activeProject !== ALL_PROJECTS &&
			allProjects.length > 0 &&
			!allProjects.some((p) => p.id === activeProject)
		) {
			setActiveProject(ALL_PROJECTS);
		}
	}, [activeProject, allProjects, setActiveProject]);
}

function buildTabItems(
	totalSessions: number,
	visibleProjects: ProjectSummary[],
	hideProject: (id: string) => void,
): Array<TabItem> {
	return [
		{ value: ALL_PROJECTS, label: tabLabel("All projects", totalSessions, false) },
		...visibleProjects.map((p) => ({
			value: p.id,
			label: tabLabel(p.label, p.session_count, p.active_count > 0),
			title: `Switch to project: ${p.label}${p.cwd ? ` (${p.cwd})` : ""}`,
			onClose: () => hideProject(p.id),
			closeLabel: `Remove ${p.label} from the switcher`,
		})),
	];
}

export function ProjectTabBar() {
	const { activeProject, setActiveProject } = useActiveProject();
	const { hidden, hideProject, restoreProject, restoreAll } =
		useHiddenProjects();
	const [showHidden, setShowHidden] = useState(false);
	const { allProjects, totalSessions } = useProjects();

	const visibleProjects = allProjects.filter((p) => !hidden.has(p.id));
	const hiddenProjects = allProjects.filter((p) => hidden.has(p.id));

	useActiveProjectFallback(activeProject, hidden, allProjects, setActiveProject);

	if (visibleProjects.length <= 1 && hiddenProjects.length === 0) return null;

	const tabItems = buildTabItems(totalSessions, visibleProjects, hideProject);

	return (
		<div
			data-tutorial="project-tabs"
			className="relative isolate mt-2 flex min-w-0 max-w-full shrink-0 flex-wrap items-center gap-x-1.5 gap-y-2 overflow-x-clip border-b border-[var(--ds-border-subtle)] bg-[var(--ds-bg-subtle)] px-4 py-2"
		>
			<Eyebrow className="shrink-0 pr-1">Project</Eyebrow>
			<ProjectTabStrip
				items={tabItems}
				value={activeProject}
				onChange={setActiveProject}
			/>

			{hiddenProjects.length > 0 && (
				<HiddenProjects
					hiddenProjects={hiddenProjects}
					showHidden={showHidden}
					setShowHidden={setShowHidden}
					restoreProject={restoreProject}
					restoreAll={restoreAll}
				/>
			)}
		</div>
	);
}
