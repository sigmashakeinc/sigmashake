import type { CSSProperties } from "react";

interface ReportThisLinkProps {
	from?: string;
	error?: string;
	className?: string;
	style?: CSSProperties;
}

export function ReportThisLink({
	from,
	error,
	className,
	style,
}: ReportThisLinkProps) {
	const params = new URLSearchParams();
	if (from) params.set("from", from);
	if (error) params.set("error", error.slice(0, 300));
	const href = `/support?${params.toString()}`;
	return (
		<a
			href={href}
			onClick={(e) => {
				e.preventDefault();
				history.pushState(null, "", href);
				window.dispatchEvent(new PopStateEvent("popstate"));
			}}
			className={
				className ??
				"text-[12px] text-[var(--ds-link)] hover:underline font-mono"
			}
			style={style}
		>
			Report this →
		</a>
	);
}
