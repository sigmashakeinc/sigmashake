import type { ReactElement, ReactNode, Ref } from "react";

export interface CollapsibleSectionHeaderProps {
	readonly title: string;
	readonly summary: ReactNode;
	readonly collapsed: boolean;
	readonly bodyId: string;
	readonly expandLabel: string;
	readonly collapseLabel: string;
	readonly onToggle: () => void;
	readonly classPrefix?: string;
	readonly toggleRef?: Ref<HTMLButtonElement>;
	readonly summaryTogglesOnClick?: boolean;
}

function names(base: string, prefix: string | undefined): string {
	return prefix === undefined ? `cs-${base}` : `cs-${base} ${prefix}-${base}`;
}

export function CollapsibleSectionHeader({
	title,
	summary,
	collapsed,
	bodyId,
	expandLabel,
	collapseLabel,
	onToggle,
	classPrefix,
	toggleRef,
	summaryTogglesOnClick,
}: CollapsibleSectionHeaderProps): ReactElement {
	return (
		<div className={names("header", classPrefix)}>
			<span className={names("title", classPrefix)}>{title}</span>
			{summaryTogglesOnClick === true ? (
				<span className={`${names("summary", classPrefix)} cs-summary-hit`} onClick={onToggle}>
					{summary}
				</span>
			) : (
				<span className={names("summary", classPrefix)}>{summary}</span>
			)}
			<button
				ref={toggleRef}
				type="button"
				className={names("collapse", classPrefix)}
				aria-expanded={!collapsed}
				{...(collapsed ? {} : { "aria-controls": bodyId })}
				aria-label={collapsed ? expandLabel : collapseLabel}
				onClick={onToggle}
			>
				<span aria-hidden="true">{collapsed ? "▾" : "▴"}</span>
			</button>
		</div>
	);
}
