import {
	type ReactNode,
	useId,
	useRef,
	useState,
	useSyncExternalStore,
} from "react";
import { BrandLogo } from "../../brand/BrandLogo";
import {
	type BrainSignal,
	brainLabel,
	useDecisionSignals,
} from "../../lib/decisionSignals";
import { PRO_NAV_SECTIONS } from "../../lib/nav-sections";
import { SearchBar } from "./SearchBar";
import { useDismiss } from "./useDismiss";

export interface Crumb {
	section: string;
	label: string;
	path: string;
}

export function crumbFor(pathname: string): Crumb | null {
	let best: Crumb | null = null;
	for (const section of PRO_NAV_SECTIONS) {
		for (const item of section.items) {
			const exact = pathname === item.path;
			const inside = item.path !== "/" && pathname.startsWith(`${item.path}/`);
			if (!exact && !inside) continue;
			if (best === null || item.path.length > best.path.length) {
				best = { section: section.title, label: item.label, path: item.path };
			}
		}
	}
	return best;
}

function subscribeLocation(onChange: () => void): () => void {
	if (typeof window === "undefined" || typeof window.addEventListener !== "function") {
		return () => {};
	}
	window.addEventListener("popstate", onChange);
	return () => window.removeEventListener("popstate", onChange);
}

function readPathname(): string {
	if (typeof window === "undefined") return "/";
	return window.location?.pathname ?? "/";
}

function serverPathname(): string {
	return "/";
}

function Breadcrumb() {
	const pathname = useSyncExternalStore(subscribeLocation, readPathname, serverPathname);
	const crumb = crumbFor(pathname);
	if (crumb === null) return null;
	return (
		<nav aria-label="Breadcrumb">
			<ol className="ss-breadcrumb">
				<li className="ss-breadcrumb-item">{crumb.section}</li>
				<li className="ss-breadcrumb-item">
					<a className="ss-breadcrumb-link" href={crumb.path} aria-current="page">
						{crumb.label}
					</a>
				</li>
			</ol>
		</nav>
	);
}

export function BrainChip({ brain }: { brain: BrainSignal }) {
	const label = brainLabel(brain);
	if (label === null) return null;
	return (
		<span
			className="ss-brain-chip"
			role="status"
			aria-live="polite"
			title={label}
			data-testid="brain-chip"
		>
			<span className="ss-brain-spinner" aria-hidden="true" />
			<span className="ss-brain-chip-text">{label}</span>
		</span>
	);
}

export function SearchRow({
	children,
	brain,
}: {
	children?: ReactNode;
	brain?: BrainSignal;
}) {
	const live = useDecisionSignals().brain;
	const [open, setOpen] = useState(false);
	const panelId = useId();
	const rootRef = useRef<HTMLDivElement | null>(null);
	const buttonRef = useRef<HTMLButtonElement | null>(null);

	useDismiss(open, setOpen, rootRef, buttonRef);

	return (
		<div
			ref={rootRef}
			className="ss-searchbar ss-topbar ss-topbar--brand"
			data-testid="app-topbar"
			data-open={open ? "true" : "false"}
		>
			<div className="ss-topbar-start">
				<a
					className="ss-topbar-logo"
					href="/"
					aria-label="SigmaShake home"
					title="SigmaShake dashboard home"
				>
					<BrandLogo size={20} className="ss-topbar-mark" decorative />
				</a>
				<Breadcrumb />
			</div>
			<div className="ss-topbar-search">
				<SearchBar />
			</div>
			<button
				ref={buttonRef}
				type="button"
				className="ss-iconbtn ss-topbar-more"
				aria-label="Status"
				aria-expanded={open}
				aria-controls={panelId}
				title="Status of the daemon, the live stream, and the guards"
				onClick={() => setOpen((o) => !o)}
			>
				<svg className="ss-icon" viewBox="0 0 24 24" aria-hidden="true">
					<circle cx="5" cy="12" r="1.5" />
					<circle cx="12" cy="12" r="1.5" />
					<circle cx="19" cy="12" r="1.5" />
				</svg>
			</button>
			<div
				id={panelId}
				className="ss-topbar-chips"
				role="group"
				aria-label="Status"
			>
				{children}
			</div>
			<div className="ss-topbar-end">
				<BrainChip brain={brain ?? live} />
			</div>
		</div>
	);
}
