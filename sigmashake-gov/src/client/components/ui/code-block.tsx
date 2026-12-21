import type * as React from "react";
import { cn } from "../../lib/utils";

interface CodeBlockProps extends React.HTMLAttributes<HTMLPreElement> {
	children: React.ReactNode;
}

export function CodeBlock({ className, children, ...props }: CodeBlockProps) {
	return (
		<pre
			className={cn(
				"bg-[var(--ds-bg-subtle)] text-[var(--ds-text-secondary)]",
				"rounded-[var(--ss-radius-md)] p-3 text-xs leading-4 font-mono",
				"overflow-auto whitespace-pre-wrap break-all",
				className,
			)}
			{...props}
		>
			{children}
		</pre>
	);
}
