import { useRef, useState, type KeyboardEvent } from "react";
import { RailGlyph } from "./rail-glyphs";
import { activeAreaIndex, type RailArea } from "./rail-model";
import {
	nextRovingIndex,
	sectionHasDanger,
	sectionUnread,
	type UnreadByPath,
} from "./shell-model";
import { useRailTipDismiss } from "./useRailTipDismiss";

interface RailItemProps {
	area: RailArea;
	index: number;
	current: boolean;
	count: number;
	danger: boolean;
	target: string;
	tabStop: number;
	itemRefs: React.MutableRefObject<Array<HTMLAnchorElement | null>>;
	setRoving: (index: number) => void;
}

function RailItem({
	area,
	index,
	current,
	count,
	danger,
	target,
	tabStop,
	itemRefs,
	setRoving,
}: RailItemProps) {
	const label = count > 0 ? `${area.title}, ${count} unread` : area.title;
	return (
		<a
			ref={(el) => {
				itemRefs.current[index] = el;
			}}
			className="ss-rail-item"
			href={target}
			data-tip={area.title}
			aria-label={label}
			tabIndex={index === tabStop ? 0 : -1}
			data-rail-id={area.id}
			{...(current ? { "aria-current": "page" as const } : {})}
			{...(count > 0 ? { "data-unread": "" } : {})}
			onFocus={() => setRoving(index)}
		>
			<span className="ss-rail-pill" aria-hidden="true" />
			<span className="ss-rail-icon" aria-hidden="true">
				<RailGlyph glyph={area.glyph} />
			</span>
			{count > 0 && (
				<span
					className={danger ? "ss-badge ss-badge--danger" : "ss-badge"}
					aria-hidden="true"
				>
					{count > 99 ? "99+" : count}
				</span>
			)}
			<span className="ss-rail-label" aria-hidden="true">
				{area.title}
			</span>
		</a>
	);
}

export function Rail({
	areas,
	pathname,
	unread,
}: {
	areas: readonly RailArea[];
	pathname: string;
	unread: UnreadByPath;
}) {
	const activeIdx = activeAreaIndex(areas, pathname);
	const [roving, setRoving] = useState<number | null>(null);
	const itemRefs = useRef<Array<HTMLAnchorElement | null>>([]);
	useRailTipDismiss();
	const tabStop = Math.min(
		roving ?? Math.max(activeIdx, 0),
		Math.max(areas.length - 1, 0),
	);

	function onKeyDown(e: KeyboardEvent<HTMLElement>) {
		if (e.altKey || e.ctrlKey || e.metaKey) return;
		const next = nextRovingIndex(e.key, tabStop, areas.length);
		if (next === null) return;
		e.preventDefault();
		setRoving(next);
		itemRefs.current[next]?.focus();
	}

	return (
		<nav
			className="ss-rail"
			aria-label="Areas"
			data-testid="shell-rail"
			onKeyDown={onKeyDown}
		>
			{areas.map((area, index) => {
				const count = sectionUnread(area, unread);
				const current = index === activeIdx;
				return (
					<RailItem
						key={area.id}
						area={area}
						index={index}
						current={current}
						count={count}
						danger={count > 0 && sectionHasDanger(area, unread)}
						target={area.id === "home" || !current ? area.href : pathname}
						tabStop={tabStop}
						itemRefs={itemRefs}
						setRoving={setRoving}
					/>
				);
			})}
		</nav>
	);
}
