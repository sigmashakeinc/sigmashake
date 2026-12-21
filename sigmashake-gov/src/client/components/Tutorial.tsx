import {
	useCallback,
	useEffect,
	useLayoutEffect,
	useRef,
	useState,
} from "react";
import { createPortal } from "react-dom";
import type { Tutorial, TutorialPlacement } from "../lib/tutorials";
import { after } from "../lib/timers";
import { Button } from "./ui/button";

interface Rect {
	top: number;
	left: number;
	width: number;
	height: number;
}

interface Pos {
	top: number;
	left: number;
	side: TutorialPlacement;
}

const CARD_W = 344;
const SPOT_PAD = 8;
const GAP = 16;
const VP_MARGIN = 14;

function readRect(selector: string | undefined): Rect | null {
	if (!selector) return null;
	let el: Element | null = null;
	try {
		el = document.querySelector(selector);
	} catch {
		return null;
	}
	if (!el) return null;
	const r = el.getBoundingClientRect();
	if (r.width < 1 || r.height < 1) return null;
	return { top: r.top, left: r.left, width: r.width, height: r.height };
}

function placeCard(
	rect: Rect | null,
	preferred: TutorialPlacement,
	cardW: number,
	cardH: number,
): Pos {
	const vw = window.innerWidth;
	const vh = window.innerHeight;
	if (!rect || preferred === "center") {
		return {
			top: Math.max(VP_MARGIN, (vh - cardH) / 2),
			left: Math.max(VP_MARGIN, (vw - cardW) / 2),
			side: "center",
		};
	}
	const spot = {
		top: rect.top - SPOT_PAD,
		left: rect.left - SPOT_PAD,
		right: rect.left + rect.width + SPOT_PAD,
		bottom: rect.top + rect.height + SPOT_PAD,
		cx: rect.left + rect.width / 2,
		cy: rect.top + rect.height / 2,
	};
	const fits: Record<string, boolean> = {
		bottom: vh - spot.bottom >= cardH + GAP + VP_MARGIN,
		top: spot.top >= cardH + GAP + VP_MARGIN,
		right: vw - spot.right >= cardW + GAP + VP_MARGIN,
		left: spot.left >= cardW + GAP + VP_MARGIN,
	};
	const order: TutorialPlacement[] =
		preferred === "auto"
			? ["bottom", "top", "right", "left"]
			: [preferred, "bottom", "top", "right", "left"];
	const side = order.find((s) => fits[s]) ?? "bottom";
	let top = 0;
	let left = 0;
	if (side === "bottom") {
		top = spot.bottom + GAP;
		left = spot.cx - cardW / 2;
	} else if (side === "top") {
		top = spot.top - GAP - cardH;
		left = spot.cx - cardW / 2;
	} else if (side === "right") {
		left = spot.right + GAP;
		top = spot.cy - cardH / 2;
	} else {
		left = spot.left - GAP - cardW;
		top = spot.cy - cardH / 2;
	}
	left = Math.min(Math.max(VP_MARGIN, left), vw - cardW - VP_MARGIN);
	top = Math.min(Math.max(VP_MARGIN, top), vh - cardH - VP_MARGIN);
	return { top, left, side };
}

interface TutorialOverlayProps {
	tutorial: Tutorial;
	onClose: () => void;
	onComplete?: () => void;
	onDismiss?: (reason: "close" | "skip" | "escape") => void;
	variantClass?: string;
}

export interface TutorialExitCallbacks {
	onClose: () => void;
	onComplete?: (() => void) | undefined;
	onDismiss?:
		| ((reason: "close" | "skip" | "escape") => void)
		| undefined;
}

export function createTutorialExitHandlers(
	getCallbacks: () => TutorialExitCallbacks,
) {
	let exited = false;
	return {
		complete() {
			if (exited) return;
			exited = true;
			const callbacks = getCallbacks();
			try {
				callbacks.onComplete?.();
			} finally {
				callbacks.onClose();
			}
		},
		dismiss(reason: "close" | "skip" | "escape") {
			if (exited) return;
			exited = true;
			const callbacks = getCallbacks();
			try {
				callbacks.onDismiss?.(reason);
			} finally {
				callbacks.onClose();
			}
		},
	};
}

function queryTarget(sel: string): Element | null {
	try {
		return document.querySelector(sel);
	} catch {
		return null;
	}
}

function useSpotlightRect(step: Tutorial["steps"][number] | undefined): Rect | null {
	const [rect, setRect] = useState<Rect | null>(null);

	useEffect(() => {
		const sel = step?.target;
		setRect(readRect(sel));
		if (!sel) return;
		const el = queryTarget(sel);
		if (!el) return;
		el.scrollIntoView({
			block: "center",
			inline: "nearest",
			behavior: "smooth",
		});
		return after(380, () => setRect(readRect(sel)));
	}, [step]);

	useEffect(() => {
		const sel = step?.target;
		if (!sel) return;
		let raf = 0;
		const sync = () => {
			cancelAnimationFrame(raf);
			raf = requestAnimationFrame(() => setRect(readRect(sel)));
		};
		window.addEventListener("scroll", sync, true);
		window.addEventListener("resize", sync);
		return () => {
			cancelAnimationFrame(raf);
			window.removeEventListener("scroll", sync, true);
			window.removeEventListener("resize", sync);
		};
	}, [step]);

	return rect;
}

function useCardPosition(
	cardRef: React.RefObject<HTMLDivElement | null>,
	rect: Rect | null,
	step: Tutorial["steps"][number] | undefined,
): Pos {
	const [pos, setPos] = useState<Pos>({
		top: -9999,
		left: -9999,
		side: "center",
	});
	useLayoutEffect(() => {
		const card = cardRef.current;
		const cardW = card?.offsetWidth ?? CARD_W;
		const cardH = card?.offsetHeight ?? 220;
		setPos(placeCard(rect, step?.placement ?? "auto", cardW, cardH));
	}, [rect, step]);
	return pos;
}

function useTutorialKeys(
	exitHandlers: ReturnType<typeof createTutorialExitHandlers>,
	goNext: () => void,
	goPrev: () => void,
) {
	useEffect(() => {
		const onKey = (e: KeyboardEvent) => {
			if (e.key === "Escape") {
				e.preventDefault();
				exitHandlers.dismiss("escape");
			} else if (e.key === "ArrowRight") {
				e.preventDefault();
				goNext();
			} else if (e.key === "ArrowLeft") {
				e.preventDefault();
				goPrev();
			}
		};
		window.addEventListener("keydown", onKey);
		return () => window.removeEventListener("keydown", onKey);
	}, [goNext, goPrev, exitHandlers]);
}

function CloseGlyph() {
	return (
		<svg
			width="13"
			height="13"
			viewBox="0 0 24 24"
			fill="none"
			stroke="currentColor"
			strokeWidth="2.4"
			strokeLinecap="round"
			aria-hidden="true"
		>
			<line x1="6" y1="6" x2="18" y2="18" />
			<line x1="18" y1="6" x2="6" y2="18" />
		</svg>
	);
}

function SparkGlyph() {
	return (
		<svg
			width="13"
			height="13"
			viewBox="0 0 24 24"
			fill="none"
			stroke="currentColor"
			strokeWidth="1.9"
			strokeLinecap="round"
			strokeLinejoin="round"
			aria-hidden="true"
		>
			<path d="M12 3l2.5 5.5L20 11l-5.5 2.5L12 19l-2.5-5.5L4 11l5.5-2.5z" />
		</svg>
	);
}

function StepDots({
	steps,
	stepIndex,
	onPick,
}: {
	steps: Tutorial["steps"];
	stepIndex: number;
	onPick: (i: number) => void;
}) {
	return (
		<div className="ssg-tut-dots" role="tablist" aria-label="Tutorial steps">
			{steps.map((s, i) => (
				<button
					key={s.title}
					type="button"
					role="tab"
					aria-selected={i === stepIndex}
					aria-label={`Step ${i + 1}: ${s.title}`}
					title={`Go to step ${i + 1}: ${s.title}`}
					className={`ssg-tut-dot${i === stepIndex ? " ssg-tut-dot--on" : ""}${
						i < stepIndex ? " ssg-tut-dot--done" : ""
					}`}
					onClick={() => onPick(i)}
				/>
			))}
		</div>
	);
}

interface ActionsProps {
	isFirst: boolean;
	isLast: boolean;
	primaryRef: React.RefObject<HTMLButtonElement | null>;
	onSkip: () => void;
	onPrev: () => void;
	onNext: () => void;
}

function TutorialActions({
	isFirst,
	isLast,
	primaryRef,
	onSkip,
	onPrev,
	onNext,
}: ActionsProps) {
	return (
		<div className="ssg-tut-actions">
			{!isLast && (
				<Button
					type="button"
					variant="ghost"
					size="sm"
					onClick={onSkip}
					title="Skip the rest of this tutorial"
				>
					Skip tour
				</Button>
			)}
			<span className="ssg-tut-actions-spacer" />
			<Button
				type="button"
				variant="secondary"
				size="sm"
				onClick={onPrev}
				disabled={isFirst}
				title="Go to the previous step"
			>
				Back
			</Button>
			<Button
				ref={primaryRef}
				type="button"
				variant="primary"
				size="sm"
				onClick={onNext}
				title={isLast ? "Finish the tutorial" : "Go to the next step"}
			>
				{isLast ? "Finish" : "Next"}
			</Button>
		</div>
	);
}

function useExitHandlers(callbacks: TutorialExitCallbacks) {
	const callbacksRef = useRef<TutorialExitCallbacks>(callbacks);
	callbacksRef.current = callbacks;
	const exitHandlersRef = useRef<ReturnType<
		typeof createTutorialExitHandlers
	> | null>(null);
	if (exitHandlersRef.current === null) {
		exitHandlersRef.current = createTutorialExitHandlers(
			() => callbacksRef.current,
		);
	}
	return exitHandlersRef.current;
}

export function TutorialOverlay({
	tutorial,
	onClose,
	onComplete,
	onDismiss,
	variantClass,
}: TutorialOverlayProps) {
	const [stepIndex, setStepIndex] = useState(0);
	const cardRef = useRef<HTMLDivElement>(null);
	const primaryRef = useRef<HTMLButtonElement>(null);
	const exitHandlers = useExitHandlers({ onClose, onComplete, onDismiss });

	const total = tutorial.steps.length;
	const step = tutorial.steps[stepIndex];
	const isLast = stepIndex >= total - 1;
	const isFirst = stepIndex === 0;

	const goNext = useCallback(() => {
		if (stepIndex >= tutorial.steps.length - 1) {
			exitHandlers.complete();
		} else {
			setStepIndex((i) => i + 1);
		}
	}, [stepIndex, tutorial.steps.length, exitHandlers]);

	const goPrev = useCallback(() => {
		setStepIndex((i) => Math.max(0, i - 1));
	}, []);

	const rect = useSpotlightRect(step);
	const pos = useCardPosition(cardRef, rect, step);
	useTutorialKeys(exitHandlers, goNext, goPrev);

	useEffect(() => {
		primaryRef.current?.focus({ preventScroll: true });
	}, [stepIndex]);

	if (!step) return null;

	const hasSpot = rect !== null;

	const overlay = (
		<div className="ssg-tut-root" role="presentation">
			<div
				className={`ssg-tut-catcher${hasSpot ? "" : " ssg-tut-catcher--dim"}`}
			/>
			{hasSpot && rect && (
				<div
					className="ssg-tut-spot"
					aria-hidden="true"
					style={{
						top: rect.top - SPOT_PAD,
						left: rect.left - SPOT_PAD,
						width: rect.width + SPOT_PAD * 2,
						height: rect.height + SPOT_PAD * 2,
					}}
				/>
			)}
			<div
				key={stepIndex}
				ref={cardRef}
				className={`ssg-tut-card ssg-tut-card--${pos.side}${
					variantClass ? ` ${variantClass}` : ""
				}`}
				style={{ top: pos.top, left: pos.left }}
				role="dialog"
				aria-modal="true"
				aria-label={`${tutorial.title} tutorial`}
			>
				<button
					type="button"
					className="ssg-tut-close"
					onClick={() => exitHandlers.dismiss("close")}
					aria-label="Close tutorial"
					title="Close tutorial"
				>
					<CloseGlyph />
				</button>

				<div className="ssg-tut-eyebrow">
					<SparkGlyph />
					<span>Tutorial · {tutorial.title}</span>
				</div>

				<div className="ssg-tut-counter">
					Step {stepIndex + 1} of {total}
				</div>
				<h2 className="ssg-tut-title">{step.title}</h2>
				<p className="ssg-tut-body">{step.body}</p>

				<StepDots
					steps={tutorial.steps}
					stepIndex={stepIndex}
					onPick={setStepIndex}
				/>

				<TutorialActions
					isFirst={isFirst}
					isLast={isLast}
					primaryRef={primaryRef}
					onSkip={() => exitHandlers.dismiss("skip")}
					onPrev={goPrev}
					onNext={goNext}
				/>
			</div>
		</div>
	);

	return createPortal(overlay, document.body);
}
