import {
	LOOKS,
	avatarMarkup,
	lookFor,
} from "../../../../../../shared/sigmabots/looks";

export { LOOKS, lookFor };

const AVATAR_VIEWBOX = "-64 -64 128 128";
const CACHE_MAX = 64;

export type SigmabotPose = {
	swayDeg: number;
	scaleX: number;
	scaleY: number;
	hipY: number;
	tiltSkew: number;
};

export type SigmabotSprite = {
	img: HTMLImageElement;
	ready: boolean;
	lookIndex: number;
	sizePx: number;
	px: number;
};

const _cache = new Map<string, SigmabotSprite>();

const _readyByLook = new Map<number, SigmabotSprite[]>();
const READY_PER_LOOK = 8;

function putBounded(key: string, value: SigmabotSprite): void {
	if (_cache.size >= CACHE_MAX) {
		const oldest = _cache.keys().next().value;
		if (oldest !== undefined) _cache.delete(oldest);
	}
	_cache.set(key, value);
}

export function lookIndexForAgent(id: string): number {
	const n = LOOKS.length;
	if (n <= 0) return 0;
	let h = 0x811c9dc5;
	for (let i = 0; i < id.length; i++) {
		h ^= id.charCodeAt(i);
		h = Math.imul(h, 0x01000193);
	}
	return (h >>> 0) % n;
}

export function agentPose(
	lookIndex: number,
	nowMs: number,
	reducedMotion: boolean,
): SigmabotPose {
	if (reducedMotion) {
		return {swayDeg: 0, scaleX: 1, scaleY: 1, hipY: 0, tiltSkew: 0};
	}
	const t = nowMs * 0.001 + lookIndex * 1.73;
	const breath = Math.sin(t * 2.15);
	return {
		swayDeg: Math.sin(t * 1.05) * 4.5,
		scaleX: 1 + breath * 0.045,
		scaleY: 1 - breath * 0.045,
		hipY: breath * 1.2,
		tiltSkew: Math.sin(t * 0.67 + lookIndex) * 0.08,
	};
}

export function avatarSvgForLook(lookIndex: number): string {
	const inner = avatarMarkup(lookIndex);
	return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="${AVATAR_VIEWBOX}" width="128" height="128">${inner}</svg>`;
}

export function getSigmabotSprite(
	lookIndex: number,
	sizePx: number,
	dpr: number,
): SigmabotSprite | null {
	if (typeof Image === "undefined") return null;
	const n = LOOKS.length;
	if (n <= 0) return null;
	const idx = ((lookIndex % n) + n) % n;
	const size = Math.max(10, Math.round(sizePx));
	const scale = Math.max(1, Math.min(3, dpr));
	const key = `${idx}|${size}|${scale}`;
	const hit = _cache.get(key);
	if (hit) return hit;

	const img = new Image();
	const px = Math.max(1, Math.round(size * scale));
	const entry: SigmabotSprite = {
		img,
		ready: false,
		lookIndex: idx,
		sizePx: size,
		px,
	};
	img.onload = () => {
		entry.ready = true;
		let list = _readyByLook.get(idx);
		if (!list) {
			list = [];
			_readyByLook.set(idx, list);
		}
		list.push(entry);
		if (list.length > READY_PER_LOOK) list.shift();
	};
	img.onerror = () => {
		_cache.delete(key);
	};
	const svg = avatarSvgForLook(idx).replace(
		'width="128" height="128"',
		`width="${px}" height="${px}"`,
	);
	img.src = `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`;
	putBounded(key, entry);
	return entry;
}

function isBetterFallback(
	c: SigmabotSprite,
	best: SigmabotSprite,
	wantPx: number,
): boolean {
	const cSharp = c.px >= wantPx;
	const bSharp = best.px >= wantPx;
	if (cSharp && bSharp) return c.px < best.px;
	if (cSharp !== bSharp) return cSharp;
	return c.px > best.px;
}

export function readySigmabotSprite(
	lookIndex: number,
	sizePx: number,
	dpr: number,
): SigmabotSprite | null {
	const want = getSigmabotSprite(lookIndex, sizePx, dpr);
	if (!want || want.ready) return want;
	const list = _readyByLook.get(want.lookIndex);
	if (!list || list.length === 0) return null;
	let best: SigmabotSprite | null = null;
	for (let i = 0; i < list.length; i++) {
		const c = list[i]!;
		if (!best || isBetterFallback(c, best, want.px)) best = c;
	}
	return best;
}

export function drawSigmabotSprite(
	ctx: CanvasRenderingContext2D,
	sprite: SigmabotSprite,
	cx: number,
	cy: number,
	sizePx: number,
	lookIndex: number,
	nowMs: number,
	reducedMotion: boolean,
): boolean {
	if (!sprite.ready) return false;
	const pose = agentPose(lookIndex, nowMs, reducedMotion);
	ctx.translate(cx, cy);
	ctx.rotate((pose.swayDeg * Math.PI) / 180);
	ctx.transform(1, 0, pose.tiltSkew, 1, 0, 0);
	ctx.scale(pose.scaleX, pose.scaleY);
	const hip = pose.hipY * (sizePx / 128);
	ctx.drawImage(sprite.img, -sizePx / 2, -sizePx / 2 + hip, sizePx, sizePx);
	return true;
}

export function clearSigmabotSpriteCaches(): void {
	_cache.clear();
}

export function sigmabotSpriteCacheSize(): number {
	return _cache.size;
}
