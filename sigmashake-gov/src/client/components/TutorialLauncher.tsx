import { useCallback, useEffect, useState } from "react";
import { getTutorial } from "../lib/tutorials";
import { TutorialOverlay } from "./Tutorial";
import { Button } from "./ui/button";

const SEEN_PREFIX = "ssg.tutorial.seen.";

function hasSeen(id: string): boolean {
	try {
		return localStorage.getItem(SEEN_PREFIX + id) === "1";
	} catch {
		return true;
	}
}

function markSeen(id: string): void {
	try {
		localStorage.setItem(SEEN_PREFIX + id, "1");
	} catch {
	}
}

interface TutorialLauncherProps {
	pathname: string;
}

export function TutorialLauncher({ pathname }: TutorialLauncherProps) {
	const tutorial = getTutorial(pathname);
	const [open, setOpen] = useState(false);
	const [seen, setSeen] = useState(true);

	useEffect(() => {
		setOpen(false);
		setSeen(tutorial ? hasSeen(tutorial.id) : true);
	}, [tutorial]);

	const launch = useCallback(() => {
		if (!tutorial) return;
		markSeen(tutorial.id);
		setSeen(true);
		setOpen(true);
	}, [tutorial]);

	if (!tutorial) return null;

	return (
		<>
			<Button
				variant="outline"
				size="sm"
				data-tutorial="app-tutorial-btn"
				className="ssg-tut-launch overflow-visible"
				onClick={launch}
				title={`Take the ${tutorial.title} tutorial`}
				aria-label={`Take the ${tutorial.title} tutorial`}
			>
				<svg
					className="shrink-0"
					width="13"
					height="13"
					viewBox="0 0 24 24"
					fill="none"
					stroke="currentColor"
					strokeWidth="1.8"
					strokeLinecap="round"
					strokeLinejoin="round"
					aria-hidden="true"
				>
					<circle cx="12" cy="12" r="10" />
					<path d="M9.09 9a3 3 0 0 1 5.83 1c0 2-3 3-3 3" />
					<line x1="12" y1="17" x2="12.01" y2="17" />
				</svg>
				<span className="hidden sm:inline ss-hide-narrow">Tutorial</span>
				{!seen && <span className="ssg-tut-launch-hint" aria-hidden="true" />}
			</Button>
			{open && (
				<TutorialOverlay tutorial={tutorial} onClose={() => setOpen(false)} />
			)}
		</>
	);
}
