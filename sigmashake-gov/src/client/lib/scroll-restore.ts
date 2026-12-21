import { useLayoutEffect, useRef } from "react";
import { after } from "./timers";

export const ENTRY_FIELD = "ssgScrollKey";
export const SCROLLER_ID = "ssg-main-content";
export const STORAGE_KEY = "ssg:scroll:v1";
export const MAX_ENTRIES = 60;
export const WAIT_MS = 3000;
export const ARM_TTL_MS = 15000;

export interface ScrollEl {
	scrollTop: number;
}

export interface ScrollEnv {
	win: {
		history: {
			state: unknown;
			replaceState(state: unknown, title: string): void;
		};
		location: { pathname: string; search: string };
		addEventListener(
			type: string,
			listener: (e: Event) => void,
			options?: AddEventListenerOptions | boolean,
		): void;
		removeEventListener(
			type: string,
			listener: (e: Event) => void,
			options?: EventListenerOptions | boolean,
		): void;
	};
	storage: Pick<Storage, "getItem" | "setItem"> | null;
	scroller(): ScrollEl | null;
	watch(onChange: () => void, onExpire: () => void, ms: number): () => void;
	frame(fn: () => void): () => void;
	now(): number;
}

export interface ScrollRestore {
	commit(): void;
	dispose(): void;
}

let keyCounter = 0;

function newKey(): string {
	keyCounter += 1;
	return `${Math.random().toString(36).slice(2, 8)}.${keyCounter}`;
}

interface EntryKey {
	key: string | null;
	fresh: boolean;
}

function entryKey(win: ScrollEnv["win"]): EntryKey {
	const state = win.history.state;
	if (state !== null && (typeof state !== "object" || Array.isArray(state))) {
		return { key: null, fresh: false };
	}
	const old = (state as Record<string, unknown> | null)?.[ENTRY_FIELD];
	if (typeof old === "string") return { key: old, fresh: false };
	const key = newKey();
	win.history.replaceState({ ...(state ?? {}), [ENTRY_FIELD]: key }, "");
	return { key, fresh: true };
}

function readSaved(storage: ScrollEnv["storage"]): Map<string, number> {
	const saved = new Map<string, number>();
	try {
		const raw = storage?.getItem(STORAGE_KEY);
		const list: unknown = raw ? JSON.parse(raw) : [];
		if (!Array.isArray(list)) return saved;
		for (const item of list) {
			if (
				Array.isArray(item) &&
				typeof item[0] === "string" &&
				typeof item[1] === "number" &&
				Number.isFinite(item[1])
			) {
				saved.set(item[0], item[1]);
			}
		}
	} catch {
	}
	return saved;
}

const INPUT_EVENTS = ["wheel", "touchstart", "keydown", "pointerdown"];

interface Armed {
	y: number;
	at: number;
	committed: boolean;
}

class ScrollState {
	private readonly env: ScrollEnv;
	private readonly saved: Map<string, number>;
	private current: string | null;
	private sig: string;
	private lastTop = 0;
	private armed: Armed | null = null;
	private stopWatch: (() => void) | null = null;
	private stopFrame: (() => void) | null = null;
	private moved = false;

	constructor(env: ScrollEnv) {
		this.env = env;
		this.saved = readSaved(env.storage);
		this.current = entryKey(env.win).key;
		this.sig = this.routeSig();
	}

	private routeSig(): string {
		const { location } = this.env.win;
		return location.pathname + location.search;
	}

	private remember(key: string, y: number): void {
		const { saved } = this;
		saved.delete(key);
		saved.set(key, y);
		for (const old of saved.keys()) {
			if (saved.size <= MAX_ENTRIES) break;
			saved.delete(old);
		}
	}

	cancel(): void {
		this.stopWatch?.();
		this.stopWatch = null;
		this.stopFrame?.();
		this.stopFrame = null;
		this.armed = null;
	}

	private waiting(): boolean {
		if (this.armed === null) return false;
		if (this.env.now() - this.armed.at <= ARM_TTL_MS) return true;
		this.cancel();
		return false;
	}

	private save(exact: boolean): void {
		if (this.current === null || this.waiting()) return;
		const el = this.env.scroller();
		if (!el) return;
		if (exact) this.lastTop = el.scrollTop;
		this.remember(this.current, Math.round(this.lastTop));
	}

	private apply(): void {
		const a = this.armed;
		const el = this.env.scroller();
		if (!a || !el || this.moved) {
			this.cancel();
			return;
		}
		if (a.y === 0 && this.lastTop === 0) {
			this.cancel();
			return;
		}
		el.scrollTop = a.y;
		if (Math.abs(el.scrollTop - a.y) <= 1) {
			this.cancel();
			return;
		}
		this.stopWatch ??= this.env.watch(
			() => this.apply(),
			() => this.cancel(),
			WAIT_MS,
		);
	}

	private armInPlace(entry: EntryKey & { key: string }): void {
		const known = entry.fresh ? undefined : this.saved.get(entry.key);
		if (known === undefined) return;
		this.armed = { y: known, at: this.env.now(), committed: true };
		this.moved = false;
		this.apply();
	}

	private armForCommit(entry: EntryKey & { key: string }): void {
		const y = entry.fresh ? 0 : this.saved.get(entry.key);
		if (y === undefined) return;
		this.armed = { y, at: this.env.now(), committed: false };
	}

	onPopState(): void {
		this.save(false);
		const entry = entryKey(this.env.win);
		this.current = entry.key;
		const next = this.routeSig();
		const routeChanged = next !== this.sig;
		this.sig = next;
		this.cancel();
		if (entry.key === null) return;
		const known = { ...entry, key: entry.key };
		if (routeChanged) this.armForCommit(known);
		else this.armInPlace(known);
	}

	onScroll(e: Event): void {
		const el = this.env.scroller();
		const target: unknown = e.target;
		if (el && target === el) this.lastTop = el.scrollTop;
	}

	onInput(): void {
		if (this.armed?.committed) this.moved = true;
	}

	onPageHide(): void {
		this.save(true);
		try {
			this.env.storage?.setItem(STORAGE_KEY, JSON.stringify([...this.saved]));
		} catch {
		}
	}

	commit(): void {
		const a = this.armed;
		if (!a) return;
		if (this.env.now() - a.at > ARM_TTL_MS) {
			this.cancel();
			return;
		}
		a.committed = true;
		this.moved = false;
		this.stopFrame?.();
		this.stopFrame = this.env.frame(() => {
			this.stopFrame = null;
			this.apply();
		});
	}
}

const INERT: ScrollRestore = { commit() {}, dispose() {} };

export function installScrollRestore(env: ScrollEnv): ScrollRestore {
	const { win } = env;
	if (typeof win.history?.replaceState !== "function") return INERT;
	const state = new ScrollState(env);
	const onPopState = () => state.onPopState();
	const onPageHide = () => state.onPageHide();
	const onScroll = (e: Event) => state.onScroll(e);
	const onInput = () => state.onInput();
	win.addEventListener("popstate", onPopState);
	win.addEventListener("pagehide", onPageHide);
	win.addEventListener("scroll", onScroll, { capture: true, passive: true });
	for (const type of INPUT_EVENTS) {
		win.addEventListener(type, onInput, { capture: true, passive: true });
	}
	return {
		commit: () => state.commit(),
		dispose() {
			state.cancel();
			win.removeEventListener("popstate", onPopState);
			win.removeEventListener("pagehide", onPageHide);
			win.removeEventListener("scroll", onScroll, { capture: true });
			for (const type of INPUT_EVENTS) {
				win.removeEventListener(type, onInput, { capture: true });
			}
		},
	};
}

function browserEnv(): ScrollEnv {
	const scroller = () => document.getElementById(SCROLLER_ID);
	let storage: ScrollEnv["storage"] = null;
	try {
		storage = window.sessionStorage;
	} catch {
	}
	return {
		win: window,
		storage,
		scroller,
		watch(onChange, onExpire, ms) {
			const el = scroller();
			const observer = el ? new MutationObserver(onChange) : null;
			if (el) observer?.observe(el, { childList: true, subtree: true });
			const cancelTimer = after(ms, onExpire);
			return () => {
				observer?.disconnect();
				cancelTimer();
			};
		},
		frame(fn) {
			const id = requestAnimationFrame(fn);
			return () => cancelAnimationFrame(id);
		},
		now: () => performance.now(),
	};
}

export function useScrollRestore(pathname: string, search: string): void {
	const active = useRef<ScrollRestore | null>(null);
	useLayoutEffect(() => {
		active.current = installScrollRestore(browserEnv());
		return () => {
			active.current?.dispose();
			active.current = null;
		};
	}, []);
	useLayoutEffect(() => {
		active.current?.commit();
	}, [pathname, search]);
}
