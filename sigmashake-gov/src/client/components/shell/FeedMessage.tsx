import type { MouseEvent, ReactNode } from "react";

export interface FeedMessageProps {
	avatar: ReactNode;
	tone?: 1 | 2 | 3 | 4 | undefined;
	name: ReactNode;
	time?: ReactNode;
	dateTime?: string;
	body: ReactNode;
	selected?: boolean;
	onOpen: () => void;
	openLabel: string;
	openText: string;
	children?: ReactNode;
	"data-decision"?: string;
}

function isPlainRowClick(e: MouseEvent<HTMLElement>): boolean {
	const target = e.target;
	if (!(target instanceof Element)) return true;
	return target.closest("button, a, input, select, textarea, summary") === null;
}

export function FeedMessage({
	avatar,
	tone,
	name,
	time,
	dateTime,
	body,
	selected = false,
	onOpen,
	openLabel,
	openText,
	children,
	...rest
}: FeedMessageProps) {
	return (
		<li
			className="ss-msg"
			{...(selected ? { "aria-current": "true" as const } : {})}
			data-decision={rest["data-decision"]}
			onClick={(e) => {
				if (isPlainRowClick(e)) onOpen();
			}}
		>
			<div
				className="ss-msg-avatar"
				aria-hidden="true"
				{...(tone ? { "data-tone": String(tone) } : {})}
			>
				{avatar}
			</div>
			<div className="ss-msg-body">
				<div className="ss-msg-meta">
					<span className="ss-msg-author">{name}</span>
					{time !== undefined && (
						<time className="ss-msg-time" {...(dateTime ? { dateTime } : {})}>
							{time}
						</time>
					)}
				</div>
				<div className="ss-msg-text">{body}</div>
				{children}
				<button
					type="button"
					className="ss-msg-replies"
					aria-label={openLabel}
					aria-expanded={selected}
					onClick={onOpen}
				>
					{openText}
				</button>
			</div>
		</li>
	);
}

const DECISION_AVATAR: Record<string, { glyph: string; tone?: 1 | 2 | 3 | 4 }> = {
	allow: { glyph: "✓", tone: 3 },
	block: { glyph: "✕" },
	ask: { glyph: "?", tone: 4 },
	force: { glyph: "!", tone: 1 },
	log: { glyph: "·", tone: 2 },
};

export function decisionAvatar(decision: string): {
	glyph: string;
	tone?: 1 | 2 | 3 | 4 | undefined;
} {
	return DECISION_AVATAR[decision] ?? { glyph: "·" };
}

export function Feed({
	label,
	children,
	...rest
}: {
	label: string;
	children: ReactNode;
	"data-tutorial"?: string;
}) {
	return (
		<ul
			className="ss-content ssg-feed"
			aria-label={label}
			data-tutorial={rest["data-tutorial"]}
		>
			{children}
		</ul>
	);
}
