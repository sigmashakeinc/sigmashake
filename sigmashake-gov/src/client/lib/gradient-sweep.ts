import type { CSSProperties } from "react";
import { inkIfRed } from "./red-tone";

export type SweepDirection = "horizontal" | "vertical" | "diagonal";

interface Geometry {
	angle: string;
	size: string;
	animation: string;
}

const GEOMETRY: Record<SweepDirection, Geometry> = {
	horizontal: { angle: "to right", size: "300% 100%", animation: "bits-gradient-text-sweep-x" },
	vertical: { angle: "to bottom", size: "100% 300%", animation: "bits-gradient-text-sweep-y" },
	diagonal: { angle: "to bottom right", size: "300% 300%", animation: "bits-gradient-text-sweep-x" },
};

export function loopStops(colors: readonly string[]): string {
	return [...colors, colors[0]].join(", ");
}

export function glyphStops(colors: readonly string[]): string {
	return loopStops(colors.map((c) => inkIfRed(c)));
}

export interface SweepOptions {
	direction: SweepDirection;
	speed: number;
	yoyo: boolean;
	paused: boolean;
}

export function sweepStyle(stops: string, o: SweepOptions): CSSProperties {
	const g = GEOMETRY[o.direction];
	return {
		backgroundImage: `linear-gradient(${g.angle}, ${stops})`,
		backgroundSize: g.size,
		backgroundRepeat: "repeat",
		animationName: g.animation,
		animationDuration: `${o.speed}s`,
		animationTimingFunction: "linear",
		animationIterationCount: "infinite",
		animationDirection: o.yoyo ? "alternate" : "normal",
		animationPlayState: o.paused ? "paused" : "running",
	};
}
