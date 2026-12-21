import { setStreamingHint } from "./liveThrottle";
import { after } from "./timers";

export const STREAM_STATE_URL = "/api/json/stream-state";
export const STREAM_STATE_POLL_MS = 15_000;
export const STREAM_STATE_TIMEOUT_MS = 3000;

export function parseStreamState(body: unknown): boolean | null {
	if (typeof body !== "object" || body === null) return null;
	const v = (body as { streaming?: unknown }).streaming;
	return typeof v === "boolean" ? v : null;
}

export interface StreamStatePollDeps {
	readonly fetchFn?: typeof fetch;
	readonly setHint?: (on: boolean) => void;
	readonly isHidden?: () => boolean;
	readonly setTimer?: (fn: () => void, ms: number) => unknown;
	readonly clearTimer?: (handle: unknown) => void;
	readonly onVisibility?: (fn: () => void) => () => void;
}

function isTerminalStatus(status: number): boolean {
	return status === 401 || status === 403 || status === 404;
}

interface PollEnv {
	readonly fetchFn: (input: string, init?: RequestInit) => Promise<Response>;
	readonly setHint: (on: boolean) => void;
	readonly isHidden: () => boolean;
	readonly setTimer: (fn: () => void, ms: number) => unknown;
	readonly clearTimer: (handle: unknown) => void;
	readonly onVisibility: (fn: () => void) => () => void;
}

interface PollState {
	timer: unknown;
	inFlight: boolean;
	stopped: boolean;
}

function defaultOnVisibility(fn: () => void): () => void {
	if (typeof document === "undefined") return () => undefined;
	document.addEventListener("visibilitychange", fn);
	return () => document.removeEventListener("visibilitychange", fn);
}

function resolvePollEnv(deps: StreamStatePollDeps): PollEnv {
	return {
		fetchFn: deps.fetchFn ?? ((input, init) => fetch(input, init)),
		setHint: deps.setHint ?? setStreamingHint,
		isHidden:
			deps.isHidden ??
			(() => typeof document !== "undefined" && document.hidden === true),
		setTimer: deps.setTimer ?? ((fn, ms) => after(ms, fn)),
		clearTimer: deps.clearTimer ?? ((h) => (h as () => void)()),
		onVisibility: deps.onVisibility ?? defaultOnVisibility,
	};
}

function clearPollTimer(env: PollEnv, st: PollState): void {
	if (st.timer !== null) env.clearTimer(st.timer);
	st.timer = null;
}

function schedulePoll(env: PollEnv, st: PollState): void {
	clearPollTimer(env, st);
	if (st.stopped || env.isHidden()) return;
	st.timer = env.setTimer(() => {
		st.timer = null;
		void pollOnce(env, st);
	}, STREAM_STATE_POLL_MS);
}

interface FetchOutcome {
	readonly next: boolean | null;
	readonly terminal: boolean;
}

async function fetchStreamState(env: PollEnv): Promise<FetchOutcome> {
	try {
		const res = await env.fetchFn(STREAM_STATE_URL, {
			credentials: "same-origin",
			headers: { Accept: "application/json" },
			signal: AbortSignal.timeout(STREAM_STATE_TIMEOUT_MS),
		});
		if (res.ok)
			return { next: parseStreamState(await res.json()), terminal: false };
		return { next: null, terminal: isTerminalStatus(res.status) };
	} catch {
		return { next: null, terminal: false };
	}
}

async function pollOnce(env: PollEnv, st: PollState): Promise<void> {
	if (st.stopped || st.inFlight || env.isHidden()) return;
	st.inFlight = true;
	let outcome: FetchOutcome;
	try {
		outcome = await fetchStreamState(env);
	} finally {
		st.inFlight = false;
	}
	if (outcome.terminal) st.stopped = true;
	if (st.stopped) {
		env.setHint(false);
		clearPollTimer(env, st);
		return;
	}
	env.setHint(outcome.next === true);
	schedulePoll(env, st);
}

export function startStreamStatePoll(
	deps: StreamStatePollDeps = {},
): () => void {
	const env = resolvePollEnv(deps);
	const st: PollState = { timer: null, inFlight: false, stopped: false };
	const offVisibility = env.onVisibility(() => {
		if (st.stopped) return;
		if (env.isHidden()) clearPollTimer(env, st);
		else if (!st.inFlight) void pollOnce(env, st);
	});
	void pollOnce(env, st);
	return () => {
		st.stopped = true;
		clearPollTimer(env, st);
		offVisibility();
	};
}
