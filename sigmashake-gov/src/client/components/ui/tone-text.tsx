import type { ReactNode } from "react";
import { toneTextStyle } from "./tone";

export function ToneText({
	color,
	className,
	children,
}: {
	color: string;
	className?: string;
	children: ReactNode;
}) {
	return (
		<span className={className} style={toneTextStyle(color)}>
			{children}
		</span>
	);
}
