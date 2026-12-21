export type Easing = (t: number) => number;

export interface SpringParams {
	stiffness?: number;
	damping?: number;
	mass?: number;
	velocity?: number;
}

export interface ResolvedSpring {
	fn: Easing;
	duration: number;
}

export const linear: Easing = (t) => t;

const pow = (exp: number): { in: Easing; out: Easing; inOut: Easing } => ({
	in: (t) => t ** exp,
	out: (t) => 1 - (1 - t) ** exp,
	inOut: (t) => (t < 0.5 ? (2 * t) ** exp / 2 : 1 - (-2 * t + 2) ** exp / 2),
});

export const quad = pow(2);
export const cubic = pow(3);
export const quart = pow(4);
export const quint = pow(5);

export const sine = {
	in: (t: number) => 1 - Math.cos((t * Math.PI) / 2),
	out: (t: number) => Math.sin((t * Math.PI) / 2),
	inOut: (t: number) => -(Math.cos(Math.PI * t) - 1) / 2,
};

export const expo = {
	in: (t: number) => (t === 0 ? 0 : 2 ** (10 * t - 10)),
	out: (t: number) => (t === 1 ? 1 : 1 - 2 ** (-10 * t)),
	inOut: (t: number) => {
		if (t === 0) return 0;
		if (t === 1) return 1;
		return t < 0.5 ? 2 ** (20 * t - 10) / 2 : (2 - 2 ** (-20 * t + 10)) / 2;
	},
};

export const circ = {
	in: (t: number) => 1 - Math.sqrt(1 - t ** 2),
	out: (t: number) => Math.sqrt(1 - (t - 1) ** 2),
	inOut: (t: number) =>
		t < 0.5
			? (1 - Math.sqrt(1 - (2 * t) ** 2)) / 2
			: (Math.sqrt(1 - (-2 * t + 2) ** 2) + 1) / 2,
};

export function inBack(overshoot = 1.70158): Easing {
	const s = overshoot;
	return (t) => t * t * ((s + 1) * t - s);
}
export function outBack(overshoot = 1.70158): Easing {
	const s = overshoot;
	return (t) => {
		const u = t - 1;
		return u * u * ((s + 1) * u + s) + 1;
	};
}
export function inOutBack(overshoot = 1.70158): Easing {
	const s = overshoot * 1.525;
	return (t) =>
		t < 0.5
			? ((2 * t) ** 2 * ((s + 1) * 2 * t - s)) / 2
			: ((2 * t - 2) ** 2 * ((s + 1) * (t * 2 - 2) + s) + 2) / 2;
}

export function outElastic(amplitude = 1, period = 0.3): Easing {
	const a = Math.max(amplitude, 1);
	const p = Math.max(period, 0.08);
	const s = (p / (Math.PI * 2)) * Math.asin(1 / a);
	return (t) => {
		if (t === 0) return 0;
		if (t === 1) return 1;
		return a * 2 ** (-10 * t) * Math.sin(((t - s) * (Math.PI * 2)) / p) + 1;
	};
}
export function inElastic(amplitude = 1, period = 0.3): Easing {
	const a = Math.max(amplitude, 1);
	const p = Math.max(period, 0.08);
	const s = (p / (Math.PI * 2)) * Math.asin(1 / a);
	return (t) => {
		if (t === 0) return 0;
		if (t === 1) return 1;
		return -(
			a *
			2 ** (10 * (t - 1)) *
			Math.sin(((t - 1 - s) * (Math.PI * 2)) / p)
		);
	};
}
export function inOutElastic(amplitude = 1, period = 0.45): Easing {
	const a = Math.max(amplitude, 1);
	const p = Math.max(period, 0.08);
	const s = (p / (Math.PI * 2)) * Math.asin(1 / a);
	return (t) => {
		if (t === 0) return 0;
		if (t === 1) return 1;
		const k = t * 2;
		if (k < 1) {
			return (
				-0.5 *
				(a * 2 ** (10 * (k - 1)) * Math.sin(((k - 1 - s) * (Math.PI * 2)) / p))
			);
		}
		return (
			a *
				2 ** (-10 * (k - 1)) *
				Math.sin(((k - 1 - s) * (Math.PI * 2)) / p) *
				0.5 +
			1
		);
	};
}

const BOUNCE_N = 7.5625;
const BOUNCE_D = 2.75;

export const outBounce: Easing = (t) => {
	if (t < 1 / BOUNCE_D) return BOUNCE_N * t * t;
	if (t < 2 / BOUNCE_D) {
		const u = t - 1.5 / BOUNCE_D;
		return BOUNCE_N * u * u + 0.75;
	}
	if (t < 2.5 / BOUNCE_D) {
		const u = t - 2.25 / BOUNCE_D;
		return BOUNCE_N * u * u + 0.9375;
	}
	const u = t - 2.625 / BOUNCE_D;
	return BOUNCE_N * u * u + 0.984375;
};
export const inBounce: Easing = (t) => 1 - outBounce(1 - t);
export const inOutBounce: Easing = (t) =>
	t < 0.5 ? (1 - outBounce(1 - 2 * t)) / 2 : (1 + outBounce(2 * t - 1)) / 2;

export function steps(count: number): Easing {
	const n = Math.max(1, Math.floor(count));
	return (t) => {
		if (t >= 1) return 1;
		if (t <= 0) return 0;
		return Math.floor(t * n) / n;
	};
}

function bezierPoly(a: number, b: number, c: number, t: number): number {
	return ((a * t + b) * t + c) * t;
}

function bezierDeriv(a: number, b: number, c: number, t: number): number {
	return (3 * a * t + 2 * b) * t + c;
}

function newtonSolveX(
	x: number,
	ax: number,
	bx: number,
	cx: number,
): number | null {
	let t = x;
	for (let i = 0; i < 8; i++) {
		const xEst = bezierPoly(ax, bx, cx, t) - x;
		if (Math.abs(xEst) < 1e-5) return t;
		const d = bezierDeriv(ax, bx, cx, t);
		if (Math.abs(d) < 1e-6) return null;
		t -= xEst / d;
	}
	return null;
}

function bisectSolveX(x: number, ax: number, bx: number, cx: number): number {
	let lo = 0;
	let hi = 1;
	let t = x;
	while (lo < hi) {
		const x2v = bezierPoly(ax, bx, cx, t);
		if (Math.abs(x2v - x) < 1e-5) return t;
		if (x > x2v) lo = t;
		else hi = t;
		t = (lo + hi) / 2;
	}
	return t;
}

export function cubicBezier(
	x1: number,
	y1: number,
	x2: number,
	y2: number,
): Easing {
	const cx = 3 * x1;
	const bx = 3 * (x2 - x1) - cx;
	const ax = 1 - cx - bx;
	const cy = 3 * y1;
	const by = 3 * (y2 - y1) - cy;
	const ay = 1 - cy - by;

	const solveX = (x: number): number =>
		newtonSolveX(x, ax, bx, cx) ?? bisectSolveX(x, ax, bx, cx);

	return (t) => {
		if (t <= 0) return 0;
		if (t >= 1) return 1;
		return bezierPoly(ay, by, cy, solveX(t));
	};
}

type SpringSolver = (t: number) => number;

function underDampedSolver(
	omegaN: number,
	zeta: number,
	v0: number,
): SpringSolver {
	const omegaD = omegaN * Math.sqrt(1 - zeta * zeta);
	const a = 1;
	const b = (zeta * omegaN + -v0) / omegaD;
	return (t) => {
		const env = Math.exp(-zeta * omegaN * t);
		const osc = a * Math.cos(omegaD * t) + b * Math.sin(omegaD * t);
		return 1 - env * osc;
	};
}

function criticalSolver(omegaN: number, v0: number): SpringSolver {
	const a = 1;
	const b = omegaN + -v0;
	return (t) => 1 - Math.exp(-omegaN * t) * (a + b * t);
}

function overDampedSolver(
	omegaN: number,
	zeta: number,
	v0: number,
): SpringSolver {
	const disc = Math.sqrt(zeta * zeta - 1);
	const r1 = -omegaN * (zeta - disc);
	const r2 = -omegaN * (zeta + disc);
	const a = (r2 - -v0) / (r2 - r1);
	const b = 1 - a;
	return (t) => 1 - (a * Math.exp(r1 * t) + b * Math.exp(r2 * t));
}

function findSpringDuration(solve: SpringSolver): number {
	const step = 16;
	const cap = 4000;
	let duration = 400;
	for (let ms = step; ms <= cap; ms += step) {
		const y = solve(ms / 1000);
		if (Math.abs(1 - y) < 5e-3) {
			const yPrev = solve((ms - step) / 1000);
			if (Math.abs(1 - yPrev) < 5e-3) {
				duration = ms;
				break;
			}
		}
		duration = ms;
	}
	return duration;
}

export function spring(params: SpringParams = {}): ResolvedSpring {
	const stiffness = Math.max(1, params.stiffness ?? 100);
	const damping = Math.max(0, params.damping ?? 10);
	const mass = Math.max(0.01, params.mass ?? 1);
	const v0 = params.velocity ?? 0;

	const omegaN = Math.sqrt(stiffness / mass);
	const zeta = damping / (2 * Math.sqrt(stiffness * mass));

	let solve: SpringSolver;
	if (zeta < 1) solve = underDampedSolver(omegaN, zeta, v0);
	else if (zeta === 1) solve = criticalSolver(omegaN, v0);
	else solve = overDampedSolver(omegaN, zeta, v0);

	const duration = findSpringDuration(solve);

	const total = duration / 1000;
	return {
		duration,
		fn: (t) => solve(Math.max(0, Math.min(1, t)) * total),
	};
}

const NAMED: Record<string, Easing> = {
	linear,
	inQuad: quad.in,
	outQuad: quad.out,
	inOutQuad: quad.inOut,
	inCubic: cubic.in,
	outCubic: cubic.out,
	inOutCubic: cubic.inOut,
	inQuart: quart.in,
	outQuart: quart.out,
	inOutQuart: quart.inOut,
	inQuint: quint.in,
	outQuint: quint.out,
	inOutQuint: quint.inOut,
	inSine: sine.in,
	outSine: sine.out,
	inOutSine: sine.inOut,
	inExpo: expo.in,
	outExpo: expo.out,
	inOutExpo: expo.inOut,
	inCirc: circ.in,
	outCirc: circ.out,
	inOutCirc: circ.inOut,
	inBack: inBack(),
	outBack: outBack(),
	inOutBack: inOutBack(),
	inElastic: inElastic(),
	outElastic: outElastic(),
	inOutElastic: inOutElastic(),
	inBounce,
	outBounce,
	inOutBounce,
};

const PARAMETRIC: ReadonlyMap<string, (args: number[]) => Easing> = new Map<
	string,
	(args: number[]) => Easing
>([
	["outElastic", (args) => outElastic(args[0], args[1])],
	["inElastic", (args) => inElastic(args[0], args[1])],
	["inOutElastic", (args) => inOutElastic(args[0], args[1])],
	["outBack", (args) => outBack(args[0])],
	["inBack", (args) => inBack(args[0])],
	["inOutBack", (args) => inOutBack(args[0])],
	["steps", (args) => steps(args[0] ?? 4)],
	[
		"cubicBezier",
		(args) =>
			args.length >= 4
				? cubicBezier(args[0]!, args[1]!, args[2]!, args[3]!)
				: NAMED.outCubic!,
	],
]);

export function resolveEasing(ease: Easing | string | undefined): Easing {
	if (typeof ease === "function") return ease;
	if (ease === undefined) return NAMED.outCubic!;
	const named = NAMED[ease];
	if (named) return named;
	const paramMatch = ease.match(/^(\w+)\(([^)]*)\)$/);
	if (paramMatch) {
		const args = (paramMatch[2] ?? "")
			.split(",")
			.map((s) => parseFloat(s.trim()))
			.filter((n) => !Number.isNaN(n));
		const build = PARAMETRIC.get(paramMatch[1]!);
		if (build) return build(args);
	}
	return NAMED.outCubic!;
}
