import { useCallback, useEffect, useRef, useState } from "react";
import { after } from "../lib/timers";

const STORAGE_KEY = "ssg.sfx.enabled";

function readEnabled(): boolean {
	if (typeof window === "undefined") return false;
	try {
		return window.localStorage.getItem(STORAGE_KEY) === "true";
	} catch {
		return false;
	}
}

function writeEnabled(value: boolean): void {
	if (typeof window === "undefined") return;
	try {
		window.localStorage.setItem(STORAGE_KEY, String(value));
	} catch {
	}
}

function beep(
	ctx: AudioContext,
	dest: AudioNode,
	freqStart: number,
	freqEnd: number,
	durationMs: number,
	gain: number,
	type: OscillatorType = "sine",
): void {
	try {
		const osc = ctx.createOscillator();
		const g = ctx.createGain();
		const dur = durationMs / 1000;
		osc.type = type;
		osc.frequency.setValueAtTime(freqStart, ctx.currentTime);
		osc.frequency.exponentialRampToValueAtTime(
			Math.max(1, freqEnd),
			ctx.currentTime + dur,
		);
		g.gain.setValueAtTime(gain, ctx.currentTime);
		g.gain.exponentialRampToValueAtTime(0.001, ctx.currentTime + dur);
		osc.connect(g);
		g.connect(dest);
		osc.start(ctx.currentTime);
		osc.stop(ctx.currentTime + dur + 0.02);
	} catch {
	}
}

export type SfxType = "block" | "force" | "milestone" | "record";

export interface StreamSfx {
	enabled: boolean;
	toggle(): void;
	play(type: SfxType): void;
}

function playSfxTones(
	ctx: AudioContext,
	master: GainNode,
	type: SfxType,
): void {
	switch (type) {
		case "block":
			beep(ctx, master, 110, 55, 150, 0.08);
			break;
		case "force":
			beep(ctx, master, 80, 40, 200, 0.1);
			beep(ctx, master, 160, 80, 200, 0.05, "square");
			break;
		case "milestone": {
			beep(ctx, master, 660, 880, 100, 0.06);
			const delayCtx = ctx;
			const delayMaster = master;
			after(115, () => {
				if (delayCtx.state !== "suspended")
					beep(delayCtx, delayMaster, 880, 1320, 100, 0.05);
			});
			break;
		}
		case "record":
			beep(ctx, master, 880, 1320, 350, 0.07);
			break;
	}
}

interface SfxRefs {
	ctxRef: { current: AudioContext | null };
	masterRef: { current: GainNode | null };
}

function ensureAudioGraph(refs: SfxRefs): void {
	if (refs.ctxRef.current) return;
	try {
		const ctx = new AudioContext();
		const master = ctx.createGain();
		master.gain.value = 0.8;
		master.connect(ctx.destination);
		refs.ctxRef.current = ctx;
		refs.masterRef.current = master;
	} catch {
	}
}

function applySfxToggle(prev: boolean, refs: SfxRefs): boolean {
	const next = !prev;
	writeEnabled(next);
	if (next) {
		ensureAudioGraph(refs);
		refs.ctxRef.current?.resume().catch(() => {});
	} else {
		refs.ctxRef.current?.suspend().catch(() => {});
	}
	return next;
}

function syncAudioToVisibility(
	ctx: AudioContext | null,
	enabled: boolean,
): void {
	if (!ctx) return;
	if (document.hidden) {
		ctx.suspend().catch(() => {});
	} else if (enabled) {
		ctx.resume().catch(() => {});
	}
}

export function useStreamSfx(): StreamSfx {
	const [enabled, setEnabled] = useState(readEnabled);
	const ctxRef = useRef<AudioContext | null>(null);
	const masterRef = useRef<GainNode | null>(null);

	useEffect(() => {
		const onVisibility = () => syncAudioToVisibility(ctxRef.current, enabled);
		document.addEventListener("visibilitychange", onVisibility);
		return () => document.removeEventListener("visibilitychange", onVisibility);
	}, [enabled]);

	const toggle = useCallback(() => {
		setEnabled((prev) => applySfxToggle(prev, { ctxRef, masterRef }));
	}, []);

	const play = useCallback(
		(type: SfxType) => {
			if (!enabled) return;
			const ctx = ctxRef.current;
			const master = masterRef.current;
			if (!ctx || !master || ctx.state === "suspended") return;
			playSfxTones(ctx, master, type);
		},
		[enabled],
	);

	return { enabled, toggle, play };
}
