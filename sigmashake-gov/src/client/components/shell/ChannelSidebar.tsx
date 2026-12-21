import { useState, type ReactNode } from "react";
import type { NavSection } from "../../lib/nav-sections";
import { visibleAreaIndex, type RailArea } from "./rail-model";
import { activeItem, badgeAriaLabel, isDangerPath, type UnreadByPath } from "./shell-model";
import { SidebarResizer } from "./SidebarResizer";

function ChannelLink({
	path,
	label,
	count,
	current,
}: {
	path: string;
	label: string;
	count: number;
	current: boolean;
}) {
	return (
		<a
			className="ss-channel"
			href={path}
			{...(current ? { "aria-current": "page" as const } : {})}
			{...(count > 0 ? { "data-unread": "" } : {})}
		>
			<span className="ss-channel-glyph" aria-hidden="true">
				#
			</span>
			<span className="ss-channel-name">{label}</span>
			{count > 0 && (
				<span
					className={
						isDangerPath(path) ? "ss-badge ss-badge--danger" : "ss-badge"
					}
					aria-label={badgeAriaLabel(path, count)}
				>
					{count > 99 ? "99+" : count}
				</span>
			)}
		</a>
	);
}

function ChannelGroup({
	group,
	listId,
	open,
	current,
	unread,
	onToggle,
}: {
	group: NavSection;
	listId: string;
	open: boolean;
	current: string | null;
	unread: UnreadByPath;
	onToggle: (title: string) => void;
}) {
	return (
		<div className="ss-section" data-group={group.title}>
			<button
				type="button"
				className="ss-section-header"
				aria-expanded={open}
				aria-controls={listId}
				onClick={() => onToggle(group.title)}
			>
				{group.title}
			</button>
			<ul className="ss-section-list" id={listId}>
				{group.items.map((item) => (
					<li key={item.path}>
						<ChannelLink
							path={item.path}
							label={item.label}
							count={unread[item.path] ?? 0}
							current={item.path === current}
						/>
					</li>
				))}
			</ul>
		</div>
	);
}

function toggled(
	closed: ReadonlySet<string>,
	title: string,
): ReadonlySet<string> {
	const next = new Set(closed);
	if (!next.delete(title)) next.add(title);
	return next;
}

export function ChannelSidebar({
	areas,
	pathname,
	unread,
	controls,
	inertWhenClosed,
	onClose,
	children,
}: {
	areas: readonly RailArea[];
	pathname: string;
	unread: UnreadByPath;
	controls?: ReactNode;
	inertWhenClosed: boolean;
	onClose?: () => void;
	children: ReactNode;
}) {
	const area = areas[visibleAreaIndex(areas, pathname)];
	const current = activeItem(areas, pathname)?.item.path ?? null;
	const [closed, setClosed] = useState<ReadonlySet<string>>(new Set());
	const [controlsOpen, setControlsOpen] = useState(true);

	return (
		<aside
			id="hig-primary-sidebar"
			className="ss-sidebar"
			aria-label="Channels"
			data-tutorial="app-sidebar"
			data-testid="app-sidebar"
			{...(inertWhenClosed ? { inert: true, "aria-hidden": true } : {})}
		>
			<div className="ss-sidebar-header">
				<span>SigmaShake</span>
				{onClose !== undefined && (
					<button
						type="button"
						className="ss-iconbtn"
						aria-label="Close sidebar"
						title="Close sidebar"
						onClick={onClose}
					>
						<svg
							viewBox="0 0 18 18"
							width="18"
							height="18"
							fill="none"
							stroke="currentColor"
							strokeWidth="1.8"
							strokeLinecap="round"
							aria-hidden="true"
						>
							<line x1="4" y1="4" x2="14" y2="14" />
							<line x1="14" y1="4" x2="4" y2="14" />
						</svg>
					</button>
				)}
			</div>
			<div className="ss-sidebar-body hig-sidebar-nav">
				{area?.groups.map((group, index) => (
					<ChannelGroup
						key={group.title}
						group={group}
						listId={`shell-channels-${index}`}
						open={!closed.has(group.title)}
						current={current}
						unread={unread}
						onToggle={(title) => setClosed((prev) => toggled(prev, title))}
					/>
				))}
				{controls !== undefined && (
					<div className="ss-section">
						<button
							type="button"
							className="ss-section-header"
							aria-expanded={controlsOpen}
							aria-controls="shell-controls"
							onClick={() => setControlsOpen((open) => !open)}
						>
							Controls
						</button>
						<div id="shell-controls" hidden={!controlsOpen}>
							{controls}
						</div>
					</div>
				)}
			</div>
			{children}
			{onClose === undefined && <SidebarResizer />}
		</aside>
	);
}
