import type { ReactNode } from "react";

export function Topbar({
	title,
	topic,
	navOpen,
	navToggleLabel,
	onToggleNav,
	start,
	end,
}: {
	title: string;
	topic?: string | undefined;
	navOpen: boolean;
	navToggleLabel: string;
	onToggleNav: () => void;
	start?: ReactNode;
	end?: ReactNode;
}) {
	return (
		<header className="ss-header">
			<button
				type="button"
				id="hig-sidebar-toggle-btn"
				className="ss-iconbtn ss-drawer-toggle"
				aria-label={navToggleLabel}
				title={navToggleLabel}
				aria-expanded={navOpen}
				aria-controls="hig-primary-sidebar"
				onClick={onToggleNav}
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
					<line x1="2" y1="5" x2="16" y2="5" />
					<line x1="2" y1="9" x2="16" y2="9" />
					<line x1="2" y1="13" x2="16" y2="13" />
				</svg>
			</button>
			<h1 className="ss-header-title">{title}</h1>
			{topic ? (
				<p className="ss-header-topic">{topic}</p>
			) : (
				<span className="ssg-topbar-fill" />
			)}
			{start}
			{end}
		</header>
	);
}
