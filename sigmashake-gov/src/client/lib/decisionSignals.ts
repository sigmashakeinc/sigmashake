import { useSyncExternalStore } from "react";
import { csrfHeaders } from "./csrf";
import { afterFirstPaneUsable } from "./bootGate";
import { after } from "./timers";

export const DECISIONS_URL = "/api/decisions";
export const POLL_MS = 5_000;
export const FAIL_SOFT_MS = 15_000;
export const STALE_INPUT_MS = 10 * 60_000;
export const WAITING_GRACE_MS = 60_000;

export type DecisionState =
	| "waiting"
	| "deciding"
	| "answered"
	| "paused"
	| "manual";

export interface DecisionEntry {
	state: DecisionState;
	since: number;
	autoAt: number | null;
	by: string;
	kind: string;
}

export interface AcceptSignal {
	available: boolean;
	bySession: Record<string, DecisionEntry>;
}

export interface BrainSignal {
	available: boolean;
	choosing: boolean;
	phase: string | null;
	since: number | null;
}

export const GATE_NAMES = ["build", "test", "push"] as const;
export type GateName = (typeof GATE_NAMES)[number];
export type GateState = "queued" | "running" | "done" | "failed";

export interface GateStage {
	state: GateState;
	since: number;
	ms: number;
	queuePos: number | null;
	label: string | null;
}

export type GateSet = Partial<Record<GateName, GateStage>>;

export interface EngineEntry {
	judgingSince: number;
	needsYou: { reason: string; since: number } | null;
	answeredAt: number;
}

export interface BrainOwnedEntry {
	since: number;
	closeAt: number;
}

export interface DecisionSignals {
	accept: AcceptSignal;
	brain: BrainSignal;
	gates: Readonly<Record<string, GateSet>>;
	gatesStale: boolean;
	gatesAt: number;
	engine: Readonly<Record<string, EngineEntry>>;
	brainOwned: Readonly<Record<string, BrainOwnedEntry>>;
}

export const UNAVAILABLE: DecisionSignals = Object.freeze({
	accept: Object.freeze({ available: false, bySession: Object.freeze({}) }),
	brain: Object.freeze({
		available: false,
		choosing: false,
		phase: null,
		since: null,
	}),
	gates: Object.freeze({}),
	gatesStale: false,
	gatesAt: 0,
	engine: Object.freeze({}),
	brainOwned: Object.freeze({}),
}) as DecisionSignals;

const STATES: ReadonlySet<string> = new Set([
	"waiting",
	"deciding",
	"answered",
	"paused",
	"manual",
]);

function num(v: unknown): number | null {
	return typeof v === "number" && Number.isFinite(v) ? v : null;
}

function isRecord(v: unknown): v is Record<string, unknown> {
	return typeof v === "object" && v !== null;
}

function isStaleInput(
	state: string,
	since: number,
	autoAt: number | null,
	now: number,
): boolean {
	return state === "waiting" && autoAt !== null
		? now - autoAt > WAITING_GRACE_MS
		: now - since > STALE_INPUT_MS;
}

function textOrEmpty(v: unknown): string {
	return typeof v === "string" ? v : "";
}

function parseInput(
	raw: unknown,
	now: number,
): [string, DecisionEntry] | null {
	if (!isRecord(raw)) return null;
	const { sessionId, state, kind, by } = raw;
	const since = num(raw.since);
	if (typeof sessionId !== "string" || sessionId === "") return null;
	if (typeof state !== "string" || !STATES.has(state)) return null;
	if (since === null) return null;
	const autoAt = num(raw.autoAt);
	if (isStaleInput(state, since, autoAt, now)) return null;
	return [
		sessionId,
		{
			state: state as DecisionState,
			since,
			autoAt,
			by: textOrEmpty(by),
			kind: textOrEmpty(kind),
		},
	];
}

function parseAccept(raw: unknown, now: number): AcceptSignal {
	if (!isRecord(raw) || raw.available !== true) {
		return { available: false, bySession: {} };
	}
	const bySession: Record<string, DecisionEntry> = {};
	const inputs = Array.isArray(raw.inputs) ? raw.inputs : [];
	for (const input of inputs) {
		const parsed = parseInput(input, now);
		if (!parsed) continue;
		const [id, entry] = parsed;
		const prev = bySession[id];
		if (!prev || entry.since > prev.since) bySession[id] = entry;
	}
	return { available: true, bySession };
}

function parseBrain(raw: unknown): BrainSignal {
	if (!isRecord(raw) || raw.available !== true) return UNAVAILABLE.brain;
	return {
		available: true,
		choosing: raw.choosing === true,
		phase: typeof raw.phase === "string" ? raw.phase : null,
		since: num(raw.since),
	};
}

const GATE_STATES: ReadonlySet<string> = new Set(["queued", "running", "done", "failed"]);

const MAX_AHEAD_MS = 86_400_000;
const MAX_RUN_MS = 366 * 86_400_000;

function safeKey(k: string): boolean {
	return k !== "" && k !== "__proto__";
}

function epoch(v: unknown, now: number): number | null {
	const n = num(v);
	return n !== null && n > 0 && n <= now + MAX_AHEAD_MS ? n : null;
}

function timeOrZero(v: unknown, now: number): number {
	return epoch(v, now) ?? 0;
}

function runMs(v: unknown): number | null {
	const n = num(v);
	return n !== null && n <= MAX_RUN_MS ? Math.max(0, n) : null;
}

function isGateState(v: unknown): v is GateState {
	return typeof v === "string" && GATE_STATES.has(v);
}

function stageTimes(
	state: GateState,
	raw: Record<string, unknown>,
	now: number,
): { since: number; ms: number } | null {
	const since = epoch(raw.since, now);
	if (state === "queued" || state === "running") {
		return since === null ? null : { since, ms: 0 };
	}
	const ms = runMs(raw.ms);
	return ms === null ? null : { since: since ?? 0, ms };
}

function stageExtras(raw: Record<string, unknown>): { queuePos: number | null; label: string | null } {
	const pos = num(raw.queuePos);
	const { label } = raw;
	return {
		queuePos: pos !== null && Number.isInteger(pos) && pos >= 1 ? pos : null,
		label: typeof label === "string" && label !== "" ? label : null,
	};
}

function parseStage(raw: unknown, now: number): GateStage | null {
	if (!isRecord(raw) || !isGateState(raw.state)) return null;
	const times = stageTimes(raw.state, raw, now);
	return times === null ? null : { state: raw.state, ...times, ...stageExtras(raw) };
}

function parseById<T>(
	raw: unknown,
	parse: (value: Record<string, unknown>) => T | null,
): Record<string, T> {
	const out: Record<string, T> = {};
	if (!isRecord(raw)) return out;
	for (const [id, value] of Object.entries(raw)) {
		if (!safeKey(id) || !isRecord(value)) continue;
		const parsed = parse(value);
		if (parsed !== null) out[id] = parsed;
	}
	return out;
}

function parseGates(raw: unknown, now: number): Record<string, GateSet> {
	return parseById(raw, (value) => {
		const set: GateSet = {};
		for (const name of GATE_NAMES) {
			const stage = parseStage(value[name], now);
			if (stage) set[name] = stage;
		}
		return Object.keys(set).length > 0 ? set : null;
	});
}

function parseNeedsYou(raw: unknown, now: number): EngineEntry["needsYou"] {
	if (!isRecord(raw)) return null;
	const since = epoch(raw.since, now);
	if (since === null) return null;
	return { reason: typeof raw.reason === "string" ? raw.reason : "", since };
}

function parseEngine(raw: unknown, now: number): Record<string, EngineEntry> {
	return parseById(raw, (value) => {
		const entry: EngineEntry = {
			judgingSince: timeOrZero(value.judgingSince, now),
			needsYou: parseNeedsYou(value.needsYou, now),
			answeredAt: timeOrZero(value.answeredAt, now),
		};
		const idle = entry.judgingSince === 0 && entry.needsYou === null && entry.answeredAt === 0;
		return idle ? null : entry;
	});
}

function parseBrainOwned(raw: unknown, now: number): Record<string, BrainOwnedEntry> {
	return parseById(raw, (value) => {
		const since = epoch(value.since, now);
		return since === null ? null : { since, closeAt: timeOrZero(value.closeAt, now) };
	});
}

export function parseDecisions(
	raw: unknown,
	now: number,
): DecisionSignals | null {
	if (!isRecord(raw)) return null;
	return {
		accept: parseAccept(raw.accept, now),
		brain: parseBrain(raw.brain),
		gates: parseGates(raw.gates, now),
		gatesStale: raw.gatesStale === true,
		gatesAt: timeOrZero(raw.gatesAt, now),
		engine: parseEngine(raw.engine, now),
		brainOwned: parseBrainOwned(raw.brainOwned, now),
	};
}

export function formatCountdown(ms: number): string {
	const total = Math.max(0, Math.ceil(ms / 1000));
	const m = Math.floor(total / 60);
	const s = total % 60;
	return `${m}:${s < 10 ? "0" : ""}${s}`;
}

function wholeSeconds(ms: number): number {
	return Number.isFinite(ms) ? Math.max(0, Math.floor(ms / 1000)) : 0;
}

export function formatElapsed(ms: number): string {
	const total = wholeSeconds(ms);
	if (total < 60) return `${total}s`;
	if (total < 3600) {
		const m = Math.floor(total / 60);
		const s = total % 60;
		return s === 0 ? `${m}m` : `${m}m${s}s`;
	}
	const h = Math.floor(total / 3600);
	const m = Math.floor((total % 3600) / 60);
	return m === 0 ? `${h}h` : `${h}h${m}m`;
}

export function spokenElapsed(ms: number): string {
	const total = wholeSeconds(ms);
	if (total < 60) return `${total} s`;
	if (total < 3600) {
		const m = Math.floor(total / 60);
		const s = total % 60;
		return s === 0 ? `${m} min` : `${m} min ${s} s`;
	}
	const h = Math.floor(total / 3600);
	const m = Math.floor((total % 3600) / 60);
	return m === 0 ? `${h} h` : `${h} h ${m} min`;
}

export function decisionLabel(
	entry: Pick<DecisionEntry, "state" | "autoAt">,
	now: number,
): string | null {
	switch (entry.state) {
		case "deciding":
			return "Accept: deciding…";
		case "waiting":
			return entry.autoAt === null
				? null
				: `Auto-answer in ${formatCountdown(entry.autoAt - now)}`;
		case "answered":
			return "Answered";
		case "paused":
			return "Accept paused";
		default:
			return null;
	}
}

export function brainLabel(
	brain: Pick<BrainSignal, "available" | "choosing">,
): string | null {
	return brain.available && brain.choosing
		? "Brain: choosing next goal"
		: null;
}

export interface PollerDeps {
	fetchDecisions: () => Promise<unknown>;
	now: () => number;
	setTimer: (fn: () => void, ms: number) => unknown;
	clearTimer: (handle: unknown) => void;
	isVisible: () => boolean;
	onVisibility: (fn: () => void) => () => void;
	gate?: (release: () => void) => () => void;
}

export interface DecisionPoller {
	subscribe: (fn: () => void) => () => void;
	getSnapshot: () => DecisionSignals;
}

interface PollerCore {
	deps: PollerDeps;
	subs: Set<() => void>;
	snapshot: DecisionSignals;
	lastGoodAt: number | null;
	timer: unknown;
	inflight: boolean;
	run: number;
	unlisten: (() => void) | null;
	cancelGate: (() => void) | null;
	onVisibility: () => void;
}

function publishSignals(core: PollerCore, next: DecisionSignals): void {
	if (next === core.snapshot) return;
	core.snapshot = next;
	for (const fn of [...core.subs]) fn();
}

function pollFailed(core: PollerCore): void {
	const stale =
		core.lastGoodAt === null || core.deps.now() - core.lastGoodAt > FAIL_SOFT_MS;
	if (stale) publishSignals(core, UNAVAILABLE);
}

function schedulePoll(core: PollerCore, thisRun: number): void {
	if (thisRun !== core.run || !core.deps.isVisible()) return;
	core.timer = core.deps.setTimer(() => {
		core.timer = null;
		pollTick(core);
	}, POLL_MS);
}

function handlePollAnswer(core: PollerCore, thisRun: number, raw: unknown): void {
	if (thisRun !== core.run) return;
	const parsed = parseDecisions(raw, core.deps.now());
	if (parsed) {
		core.lastGoodAt = core.deps.now();
		publishSignals(core, parsed);
	} else {
		pollFailed(core);
	}
}

function pollTick(core: PollerCore): void {
	if (core.inflight || core.subs.size === 0 || !core.deps.isVisible()) return;
	core.inflight = true;
	const thisRun = core.run;
	core.deps
		.fetchDecisions()
		.then(
			(raw) => handlePollAnswer(core, thisRun, raw),
			() => {
				if (thisRun === core.run) pollFailed(core);
			},
		)
		.finally(() => {
			if (thisRun !== core.run) return;
			core.inflight = false;
			schedulePoll(core, thisRun);
		});
}

function handleVisibility(core: PollerCore): void {
	if (core.subs.size === 0) return;
	if (core.deps.isVisible()) {
		if (core.timer === null) pollTick(core);
	} else if (core.timer !== null) {
		core.deps.clearTimer(core.timer);
		core.timer = null;
	}
}

function startPolling(core: PollerCore): void {
	core.run++;
	core.inflight = false;
	core.unlisten = core.deps.onVisibility(core.onVisibility);
	const { gate } = core.deps;
	if (gate === undefined) {
		pollTick(core);
		return;
	}
	const run = core.run;
	core.cancelGate = gate(() => {
		core.cancelGate = null;
		if (run === core.run) pollTick(core);
	});
}

function stopPolling(core: PollerCore): void {
	core.cancelGate?.();
	core.cancelGate = null;
	core.run++;
	core.inflight = false;
	if (core.timer !== null) core.deps.clearTimer(core.timer);
	core.timer = null;
	core.unlisten?.();
	core.unlisten = null;
	core.lastGoodAt = null;
	core.snapshot = UNAVAILABLE;
}

export function createDecisionPoller(deps: PollerDeps): DecisionPoller {
	const core: PollerCore = {
		deps,
		subs: new Set<() => void>(),
		snapshot: UNAVAILABLE,
		lastGoodAt: null,
		timer: null,
		inflight: false,
		run: 0,
		unlisten: null,
		cancelGate: null,
		onVisibility: () => handleVisibility(core),
	};

	return {
		subscribe(fn) {
			core.subs.add(fn);
			if (core.subs.size === 1) startPolling(core);
			return () => {
				if (!core.subs.delete(fn)) return;
				if (core.subs.size === 0) stopPolling(core);
			};
		},
		getSnapshot: () => core.snapshot,
	};
}

export async function fetchDecisionsAuthed(
	fetchImpl: typeof fetch = fetch,
): Promise<unknown> {
	const res = await fetchImpl(DECISIONS_URL, {
		headers: { ...csrfHeaders() },
		signal: new AbortController().signal,
	});
	if (!res.ok) throw new Error(`HTTP ${res.status}`);
	return res.json();
}

export function gateInTerminalOnly(
	inTerminal: boolean,
	gate: (release: () => void) => () => void,
	release: () => void,
): () => void {
	if (!inTerminal) {
		release();
		return () => {};
	}
	return gate(release);
}

function inTerminalPlugin(): boolean {
	return (
		typeof window !== "undefined" &&
		typeof window.__TERMINAL_TOKEN__ === "string" &&
		window.__TERMINAL_TOKEN__.length > 0
	);
}

const poller = createDecisionPoller({
	gate: (release) => gateInTerminalOnly(inTerminalPlugin(), afterFirstPaneUsable, release),
	fetchDecisions: () => fetchDecisionsAuthed(),
	now: () => Date.now(),
	setTimer: (fn, ms) => after(ms, fn),
	clearTimer: (h) => {
		if (typeof h === "function") (h as () => void)();
	},
	isVisible: () =>
		typeof document === "undefined" || document.visibilityState === "visible",
	onVisibility: (fn) => {
		if (typeof document === "undefined") return () => {};
		document.addEventListener("visibilitychange", fn);
		return () => document.removeEventListener("visibilitychange", fn);
	},
});

function serverSnapshot(): DecisionSignals {
	return UNAVAILABLE;
}

export function useDecisionSignals(): DecisionSignals {
	return useSyncExternalStore(
		poller.subscribe,
		poller.getSnapshot,
		serverSnapshot,
	);
}
