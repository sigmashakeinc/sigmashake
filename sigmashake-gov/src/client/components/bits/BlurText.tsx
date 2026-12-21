import { useMemo, useRef, type CSSProperties } from "react";
import { useInViewOnce } from "./lib/use-in-view";

interface BlurSnapshot {
	filter?: string;
	opacity?: number;
	y?: number;
}

interface BlurTextProps {
	text?: string;
	delay?: number;
	className?: string;
	animateBy?: "words" | "letters";
	direction?: "top" | "bottom";
	threshold?: number;
	rootMargin?: string;
	animationFrom?: BlurSnapshot;
	animationTo?: BlurSnapshot;
	easing?: string;
	onAnimationComplete?: () => void;
	stepDuration?: number;
}

function defaultFrom(direction: "top" | "bottom"): Required<BlurSnapshot> {
	return {
		filter: "blur(10px)",
		opacity: 0,
		y: direction === "top" ? -50 : 50,
	};
}

const DEFAULT_TO: Required<BlurSnapshot> = {
	filter: "blur(0px)",
	opacity: 1,
	y: 0,
};

const BASE_SEGMENT_STYLE: CSSProperties = {
	display: "inline-block",
	willChange: "transform, filter, opacity",
};

interface SegmentTiming {
	index: number;
	delay: number;
	stepDuration: number;
	easing: string;
}

function segmentStyle(
	inView: boolean,
	from: Required<BlurSnapshot>,
	to: Required<BlurSnapshot>,
	t: SegmentTiming,
): CSSProperties {
	if (!inView) {
		return {
			filter: from.filter,
			opacity: from.opacity,
			transform: `translateY(${from.y}px)`,
			...BASE_SEGMENT_STYLE,
		};
	}
	return {
		filter: to.filter,
		opacity: to.opacity,
		transform: "translateY(0px)",
		transitionProperty: "filter, opacity, transform",
		transitionDuration: `${t.stepDuration}s`,
		transitionTimingFunction: t.easing,
		transitionDelay: `${(t.index * t.delay) / 1000}s`,
		...BASE_SEGMENT_STYLE,
	};
}

export default function BlurText({
	text = "",
	delay = 200,
	className = "",
	animateBy = "words",
	direction = "top",
	threshold = 0.1,
	rootMargin = "0px",
	animationFrom,
	animationTo,
	easing = "cubic-bezier(0.22, 1, 0.36, 1)",
	onAnimationComplete,
	stepDuration = 0.35,
}: BlurTextProps) {
	const elements = useMemo(
		() => (animateBy === "words" ? text.split(" ") : text.split("")),
		[text, animateBy],
	);
	const ref = useRef<HTMLParagraphElement>(null);
	const completedRef = useRef(false);
	const inView = useInViewOnce(ref, threshold, rootMargin);

	const from = { ...defaultFrom(direction), ...animationFrom };
	const to = { ...DEFAULT_TO, ...animationTo };

	const handleTransitionEnd = () => {
		if (completedRef.current) return;
		completedRef.current = true;
		onAnimationComplete?.();
	};

	return (
		<p ref={ref} className={`blur-text ${className} flex flex-wrap`}>
			{elements.map((segment, index) => {
				const isLast = index === elements.length - 1;
				const style = segmentStyle(inView, from, to, {
					index,
					delay,
					stepDuration,
					easing,
				});
				return (
					<span
						key={index}
						style={style}
						onTransitionEnd={isLast ? handleTransitionEnd : undefined}
					>
						{segment === " " ? "\u00a0" : segment}
						{animateBy === "words" && index < elements.length - 1 && "\u00a0"}
					</span>
				);
			})}
		</p>
	);
}
