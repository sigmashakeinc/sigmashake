import {
	useCallback,
	useEffect,
	useMemo,
	useRef,
	useState,
	type Dispatch,
	type HTMLAttributes,
	type RefObject,
	type SetStateAction,
} from "react";
import { shouldReduceMotion } from "../../lib/anima";
import { hasIntersectionObserver } from "./lib/dom-guards";

let scrambleStyleInjected = false;
function ensureScrambleStyleInjected(): void {
	if (scrambleStyleInjected || typeof document === "undefined") return;
	scrambleStyleInjected = true;
	const style = document.createElement("style");
	style.setAttribute("data-decrypted-text-scramble", "");
	style.textContent =
		".decrypted-text-scramble span::before { content: attr(data-char); }";
	document.head.appendChild(style);
}

interface DecryptedTextProps extends HTMLAttributes<HTMLSpanElement> {
	text: string;
	speed?: number;
	maxIterations?: number;
	sequential?: boolean;
	revealDirection?: "start" | "end" | "center";
	useOriginalCharsOnly?: boolean;
	characters?: string;
	className?: string;
	encryptedClassName?: string;
	parentClassName?: string;
	animateOn?: "view" | "hover" | "inViewHover" | "click";
	clickMode?: "once" | "toggle";
}

type Direction = "forward" | "reverse";

function scrambleText(
	originalText: string,
	currentRevealed: Set<number>,
	availableChars: string[],
): string {
	return originalText
		.split("")
		.map((char, i) => {
			if (char === " ") return " ";
			if (currentRevealed.has(i)) return originalText[i];
			return availableChars[Math.floor(Math.random() * availableChars.length)];
		})
		.join("");
}

function centerOrder(len: number): number[] {
	const order: number[] = [];
	const middle = Math.floor(len / 2);
	let offset = 0;
	while (order.length < len) {
		const idx =
			offset % 2 === 0 ? middle + offset / 2 : middle - Math.ceil(offset / 2);
		if (idx >= 0 && idx < len) order.push(idx);
		offset++;
	}
	return order.slice(0, len);
}

function rangeOrder(len: number, reverse: boolean): number[] {
	const order: number[] = [];
	for (let i = 0; i < len; i++) order.push(reverse ? len - 1 - i : i);
	return order;
}

function revealOrder(
	len: number,
	revealDirection: DecryptedTextProps["revealDirection"],
): number[] {
	if (len <= 0) return [];
	if (revealDirection === "start") return rangeOrder(len, false);
	if (revealDirection === "end") return rangeOrder(len, true);
	return centerOrder(len);
}

function allIndices(len: number): Set<number> {
	const s = new Set<number>();
	for (let i = 0; i < len; i++) s.add(i);
	return s;
}

function dropRandomIndices(set: Set<number>, count: number): Set<number> {
	const arr = Array.from(set);
	for (let i = 0; i < count && arr.length > 0; i++) {
		const idx = Math.floor(Math.random() * arr.length);
		arr.splice(idx, 1);
	}
	return new Set(arr);
}

function centerNextIndex(textLength: number, revealedSet: Set<number>): number {
	const middle = Math.floor(textLength / 2);
	const offset = Math.floor(revealedSet.size / 2);
	const nextIndex =
		revealedSet.size % 2 === 0 ? middle + offset : middle - offset - 1;

	if (
		nextIndex >= 0 &&
		nextIndex < textLength &&
		!revealedSet.has(nextIndex)
	) {
		return nextIndex;
	}
	for (let i = 0; i < textLength; i++) {
		if (!revealedSet.has(i)) return i;
	}
	return 0;
}

function nextRevealIndex(
	revealDirection: DecryptedTextProps["revealDirection"],
	textLength: number,
	revealedSet: Set<number>,
): number {
	switch (revealDirection) {
		case "end":
			return textLength - 1 - revealedSet.size;
		case "center":
			return centerNextIndex(textLength, revealedSet);
		default:
			return revealedSet.size;
	}
}

function clickAction(
	clickMode: DecryptedTextProps["clickMode"],
	isDecrypted: boolean,
): "decrypt" | "reverse" | null {
	if (clickMode === "once") return isDecrypted ? null : "decrypt";
	if (clickMode === "toggle") return isDecrypted ? "reverse" : "decrypt";
	return null;
}

function modeEventProps(
	animateOn: DecryptedTextProps["animateOn"],
	handlers: {
		onMouseEnter: () => void;
		onMouseLeave: () => void;
		onClick: () => void;
	},
) {
	if (animateOn === "hover" || animateOn === "inViewHover") {
		return {
			onMouseEnter: handlers.onMouseEnter,
			onMouseLeave: handlers.onMouseLeave,
		};
	}
	return animateOn === "click" ? { onClick: handlers.onClick } : {};
}

interface TickCtx {
	text: string;
	sequential: boolean;
	direction: Direction;
	maxIterations: number;
	revealDirection: DecryptedTextProps["revealDirection"];
	shuffleText: (originalText: string, revealed: Set<number>) => string;
	fillAllIndices: () => Set<number>;
	removeRandomIndices: (set: Set<number>, count: number) => Set<number>;
	orderRef: { current: number[] };
	pointerRef: { current: number };
	intervalRef: { current: ReturnType<typeof setInterval> | null };
	iteration: { current: number };
	setDisplayText: (t: string) => void;
	setIsAnimating: (b: boolean) => void;
	setIsDecrypted: (b: boolean) => void;
}

function endAnimation(ctx: TickCtx, decrypted: boolean): void {
	clearInterval(ctx.intervalRef.current ?? undefined);
	ctx.setIsAnimating(false);
	ctx.setIsDecrypted(decrypted);
}

function tickSequentialForward(prev: Set<number>, ctx: TickCtx): Set<number> {
	if (prev.size < ctx.text.length) {
		const nextIndex = nextRevealIndex(
			ctx.revealDirection,
			ctx.text.length,
			prev,
		);
		const newRevealed = new Set(prev);
		newRevealed.add(nextIndex);
		ctx.setDisplayText(ctx.shuffleText(ctx.text, newRevealed));
		return newRevealed;
	}
	endAnimation(ctx, true);
	return prev;
}

function tickSequentialReverse(prev: Set<number>, ctx: TickCtx): Set<number> {
	if (ctx.pointerRef.current < ctx.orderRef.current.length) {
		const idxToRemove = ctx.orderRef.current[ctx.pointerRef.current++];
		const newRevealed = new Set(prev);
		if (idxToRemove !== undefined) newRevealed.delete(idxToRemove);
		ctx.setDisplayText(ctx.shuffleText(ctx.text, newRevealed));
		if (newRevealed.size === 0) endAnimation(ctx, false);
		return newRevealed;
	}
	endAnimation(ctx, false);
	return prev;
}

function tickPlainForward(prev: Set<number>, ctx: TickCtx): Set<number> {
	ctx.setDisplayText(ctx.shuffleText(ctx.text, prev));
	ctx.iteration.current++;
	if (ctx.iteration.current >= ctx.maxIterations) {
		clearInterval(ctx.intervalRef.current ?? undefined);
		ctx.setIsAnimating(false);
		ctx.setDisplayText(ctx.text);
		ctx.setIsDecrypted(true);
	}
	return prev;
}

function tickPlainReverse(prev: Set<number>, ctx: TickCtx): Set<number> {
	const currentSet = prev.size === 0 ? ctx.fillAllIndices() : prev;
	const removeCount = Math.max(
		1,
		Math.ceil(ctx.text.length / Math.max(1, ctx.maxIterations)),
	);
	const nextSet = ctx.removeRandomIndices(currentSet, removeCount);
	ctx.setDisplayText(ctx.shuffleText(ctx.text, nextSet));
	ctx.iteration.current++;
	if (nextSet.size === 0 || ctx.iteration.current >= ctx.maxIterations) {
		endAnimation(ctx, false);
		ctx.setDisplayText(ctx.shuffleText(ctx.text, new Set()));
		return new Set();
	}
	return nextSet;
}

function tickRevealed(prev: Set<number>, ctx: TickCtx): Set<number> {
	const forward = ctx.direction === "forward";
	if (ctx.sequential) {
		return forward
			? tickSequentialForward(prev, ctx)
			: tickSequentialReverse(prev, ctx);
	}
	return forward ? tickPlainForward(prev, ctx) : tickPlainReverse(prev, ctx);
}

const DEFAULT_PROPS = {
	speed: 50,
	maxIterations: 10,
	sequential: false,
	revealDirection: "start",
	useOriginalCharsOnly: false,
	characters: "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz!@#$%^&*()_+",
	className: "",
	parentClassName: "",
	encryptedClassName: "",
	animateOn: "hover",
	clickMode: "once",
} as const;

type DefaultKey = keyof typeof DEFAULT_PROPS;
type DefaultedProps = DecryptedTextProps &
	Required<Pick<DecryptedTextProps, DefaultKey>>;

function applyDefaults(raw: DecryptedTextProps): DefaultedProps {
	const filled: Partial<DecryptedTextProps> = {};
	for (const key of Object.keys(DEFAULT_PROPS) as DefaultKey[]) {
		if (raw[key] === undefined) Object.assign(filled, { [key]: DEFAULT_PROPS[key] });
	}
	return { ...raw, ...filled } as DefaultedProps;
}

type IntervalOpts = Omit<TickCtx, "iteration"> & {
	isAnimating: boolean;
	speed: number;
	setRevealedIndices: Dispatch<SetStateAction<Set<number>>>;
};

function useRevealInterval(o: IntervalOpts) {
	const { isAnimating, speed, setRevealedIndices, ...rest } = o;
	const { text, maxIterations, sequential, revealDirection } = rest;
	const { shuffleText, direction, fillAllIndices, removeRandomIndices } = rest;
	useEffect(() => {
		if (!isAnimating) return;
		const ctx: TickCtx = { ...rest, iteration: { current: 0 } };
		ctx.intervalRef.current = setInterval(() => {
			setRevealedIndices((prevRevealed) => tickRevealed(prevRevealed, ctx));
		}, speed);
		return () => clearInterval(ctx.intervalRef.current ?? undefined);
	}, [
		isAnimating,
		text,
		speed,
		maxIterations,
		sequential,
		revealDirection,
		shuffleText,
		direction,
		fillAllIndices,
		removeRandomIndices,
	]);
}

interface TriggerOpts {
	reducedMotion: boolean;
	sequential: boolean;
	text: string;
	computeOrder: (len: number) => number[];
	fillAllIndices: () => Set<number>;
	shuffleText: (originalText: string, revealed: Set<number>) => string;
	orderRef: { current: number[] };
	pointerRef: { current: number };
	setRevealedIndices: (s: Set<number>) => void;
	setDisplayText: (t: string) => void;
	setIsDecrypted: (b: boolean) => void;
	setDirection: (d: Direction) => void;
	setIsAnimating: (b: boolean) => void;
}

function useScrambleTriggers(o: TriggerOpts) {
	const { reducedMotion, sequential, text, computeOrder } = o;
	const { fillAllIndices, shuffleText, orderRef, pointerRef } = o;
	const { setRevealedIndices, setDisplayText, setIsDecrypted } = o;
	const { setDirection, setIsAnimating } = o;

	const encryptInstantly = useCallback(() => {
		const emptySet = new Set<number>();
		setRevealedIndices(emptySet);
		setDisplayText(shuffleText(text, emptySet));
		setIsDecrypted(false);
	}, [text, shuffleText]);

	const triggerDecrypt = useCallback(() => {
		if (reducedMotion) return;
		if (sequential) {
			orderRef.current = computeOrder(text.length);
			pointerRef.current = 0;
		}
		setRevealedIndices(new Set());
		setDirection("forward");
		setIsAnimating(true);
	}, [sequential, computeOrder, text.length]);

	const triggerReverse = useCallback(() => {
		if (reducedMotion) return;
		if (sequential) {
			orderRef.current = computeOrder(text.length).slice().reverse();
			pointerRef.current = 0;
		}
		setRevealedIndices(fillAllIndices());
		setDisplayText(shuffleText(text, fillAllIndices()));
		setDirection("reverse");
		setIsAnimating(true);
	}, [sequential, computeOrder, fillAllIndices, shuffleText, text]);

	return { encryptInstantly, triggerDecrypt, triggerReverse };
}

interface HoverOpts {
	reducedMotion: boolean;
	isAnimating: boolean;
	text: string;
	intervalRef: { current: ReturnType<typeof setInterval> | null };
	setRevealedIndices: (s: Set<number>) => void;
	setDisplayText: (t: string) => void;
	setIsDecrypted: (b: boolean) => void;
	setDirection: (d: Direction) => void;
	setIsAnimating: (b: boolean) => void;
}

function useHoverHandlers(o: HoverOpts) {
	const { reducedMotion, isAnimating, text, intervalRef } = o;
	const { setRevealedIndices, setDisplayText, setIsDecrypted } = o;
	const { setDirection, setIsAnimating } = o;

	const triggerHoverDecrypt = useCallback(() => {
		if (reducedMotion || isAnimating) return;
		setRevealedIndices(new Set());
		setIsDecrypted(false);
		setDisplayText(text);
		setDirection("forward");
		setIsAnimating(true);
	}, [isAnimating, text]);

	const resetToPlainText = useCallback(() => {
		clearInterval(intervalRef.current ?? undefined);
		setIsAnimating(false);
		setRevealedIndices(new Set());
		setDisplayText(text);
		setIsDecrypted(true);
		setDirection("forward");
	}, [text]);

	return { triggerHoverDecrypt, resetToPlainText };
}

interface ViewTriggerOpts {
	reducedMotion: boolean;
	animateOn: DecryptedTextProps["animateOn"];
	hasAnimated: boolean;
	triggerDecrypt: () => void;
	containerRef: RefObject<HTMLSpanElement | null>;
	setHasAnimated: (b: boolean) => void;
}

function canObserve(
	reducedMotion: boolean,
	animateOn: DecryptedTextProps["animateOn"],
): boolean {
	if (reducedMotion) return false;
	if (animateOn !== "view" && animateOn !== "inViewHover") return false;
	return hasIntersectionObserver();
}

function observeElement(
	el: Element | null,
	callback: (entries: IntersectionObserverEntry[]) => void,
): () => void {
	const observer = new IntersectionObserver(callback, {
		root: null,
		rootMargin: "0px",
		threshold: 0.1,
	});
	if (el) observer.observe(el);
	return () => {
		if (el) observer.unobserve(el);
	};
}

function useViewTrigger(o: ViewTriggerOpts) {
	const { reducedMotion, animateOn, hasAnimated, triggerDecrypt } = o;
	const { containerRef, setHasAnimated } = o;
	useEffect(() => {
		if (!canObserve(reducedMotion, animateOn)) return;
		return observeElement(containerRef.current, (entries) => {
			for (const entry of entries) {
				if (entry.isIntersecting && !hasAnimated) {
					triggerDecrypt();
					setHasAnimated(true);
				}
			}
		});
	}, [animateOn, hasAnimated, triggerDecrypt]);
}

interface ModeResetOpts {
	animateOn: DecryptedTextProps["animateOn"];
	text: string;
	reducedMotion: boolean;
	encryptInstantly: () => void;
	setDisplayText: (t: string) => void;
	setIsDecrypted: (b: boolean) => void;
	setRevealedIndices: (s: Set<number>) => void;
	setDirection: (d: Direction) => void;
}

function useModeReset(o: ModeResetOpts) {
	const { animateOn, text, reducedMotion, encryptInstantly } = o;
	const { setDisplayText, setIsDecrypted, setRevealedIndices } = o;
	const { setDirection } = o;
	useEffect(() => {
		if (animateOn === "click" && !reducedMotion) {
			encryptInstantly();
		} else {
			setDisplayText(text);
			setIsDecrypted(true);
		}
		setRevealedIndices(new Set());
		setDirection("forward");
		// eslint-disable-next-line react-hooks/exhaustive-deps
	}, [animateOn, text, reducedMotion]);
}

export default function DecryptedText(rawProps: DecryptedTextProps) {
	const {
		text,
		speed,
		maxIterations,
		sequential,
		revealDirection,
		useOriginalCharsOnly,
		characters,
		className,
		parentClassName,
		encryptedClassName,
		animateOn,
		clickMode,
		...props
	} = applyDefaults(rawProps);
	const reducedMotion = useRef(shouldReduceMotion()).current;
	useEffect(ensureScrambleStyleInjected, []);
	const [displayText, setDisplayText] = useState<string>(text);
	const [isAnimating, setIsAnimating] = useState<boolean>(false);
	const [revealedIndices, setRevealedIndices] = useState<Set<number>>(
		new Set(),
	);
	const [hasAnimated, setHasAnimated] = useState<boolean>(false);
	const [isDecrypted, setIsDecrypted] = useState<boolean>(
		reducedMotion || animateOn !== "click",
	);
	const [direction, setDirection] = useState<Direction>("forward");

	const containerRef = useRef<HTMLSpanElement>(null);
	const orderRef = useRef<number[]>([]);
	const pointerRef = useRef<number>(0);
	const intervalRef = useRef<ReturnType<typeof setInterval> | null>(null);

	const availableChars = useMemo<string[]>(() => {
		return useOriginalCharsOnly
			? Array.from(new Set(text.split(""))).filter((char) => char !== " ")
			: characters.split("");
	}, [useOriginalCharsOnly, text, characters]);

	const shuffleText = useCallback(
		(originalText: string, currentRevealed: Set<number>) =>
			scrambleText(originalText, currentRevealed, availableChars),
		[availableChars],
	);

	const computeOrder = useCallback(
		(len: number): number[] => revealOrder(len, revealDirection),
		[revealDirection],
	);

	const fillAllIndices = useCallback(
		(): Set<number> => allIndices(text.length),
		[text],
	);

	const removeRandomIndices = useCallback(
		(set: Set<number>, count: number): Set<number> =>
			dropRandomIndices(set, count),
		[],
	);

	const { encryptInstantly, triggerDecrypt, triggerReverse } =
		useScrambleTriggers({
			reducedMotion,
			sequential,
			text,
			computeOrder,
			fillAllIndices,
			shuffleText,
			orderRef,
			pointerRef,
			setRevealedIndices,
			setDisplayText,
			setIsDecrypted,
			setDirection,
			setIsAnimating,
		});

	useRevealInterval({
		isAnimating,
		speed,
		setRevealedIndices,
		text,
		sequential,
		direction,
		maxIterations,
		revealDirection,
		shuffleText,
		fillAllIndices,
		removeRandomIndices,
		orderRef,
		pointerRef,
		intervalRef,
		setDisplayText,
		setIsAnimating,
		setIsDecrypted,
	});

	const handleClick = () => {
		if (reducedMotion || animateOn !== "click") return;
		const action = clickAction(clickMode, isDecrypted);
		if (action === "reverse") {
			triggerReverse();
		} else if (action === "decrypt") {
			setDirection("forward");
			triggerDecrypt();
		}
	};

	const { triggerHoverDecrypt, resetToPlainText } = useHoverHandlers({
		reducedMotion,
		isAnimating,
		text,
		intervalRef,
		setRevealedIndices,
		setDisplayText,
		setIsDecrypted,
		setDirection,
		setIsAnimating,
	});

	useViewTrigger({
		reducedMotion,
		animateOn,
		hasAnimated,
		triggerDecrypt,
		containerRef,
		setHasAnimated,
	});

	useModeReset({
		animateOn,
		text,
		reducedMotion,
		encryptInstantly,
		setDisplayText,
		setIsDecrypted,
		setRevealedIndices,
		setDirection,
	});

	const eventProps = modeEventProps(animateOn, {
		onMouseEnter: triggerHoverDecrypt,
		onMouseLeave: resetToPlainText,
		onClick: handleClick,
	});

	const settled = isDecrypted && !isAnimating;

	return (
		<span
			ref={containerRef}
			className={`relative inline-block whitespace-pre-wrap ${parentClassName}`}
			{...eventProps}
			{...props}
		>
			<span
				className={settled ? className : undefined}
				style={settled ? undefined : { color: "transparent" }}
			>
				{text}
			</span>
			{!settled && (
				<span
					aria-hidden="true"
					className="decrypted-text-scramble absolute inset-0"
				>
					{displayText.split("").map((char, index) => (
						<span
							key={index}
							data-char={char}
							className={
								revealedIndices.has(index) ? className : encryptedClassName
							}
						/>
					))}
				</span>
			)}
		</span>
	);
}
