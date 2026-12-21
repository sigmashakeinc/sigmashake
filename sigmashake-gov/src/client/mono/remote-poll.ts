import {
	fetchRemotePreview,
	isMeshCode,
	PREVIEW_LINES,
	type PreviewReply,
	type RemoteError,
	type RemoteResult,
} from "./remote";
import { after } from "../lib/timers";

export const REMOTE_POLL_MS = 2000;

export const REMOTE_POLL_MAX_ERRORS = 2;

export const REMOTE_POLL_MAX_DELAY_MS = 8000;

export type PollPhase = "checking" | "live" | "error" | "gone";

export interface PollState {
	phase: PollPhase;
	preview: string;
	truncated: boolean;
	latencyMs: number | null;
	error: RemoteError | null;
	consecutive: number;
	stopped: boolean;
	delayMs: number;
}

export const INITIAL_POLL: PollState = {
	phase: "checking",
	preview: "",
	truncated: false,
	latencyMs: null,
	error: null,
	consecutive: 0,
	stopped: false,
	delayMs: REMOTE_POLL_MS,
};

export function isCountedError(code: string): boolean {
	return code === "peer_error" || code === "peer_timeout" || code === "client_unreachable" || isMeshCode(code);
}

export function backoffDelay(errors: number): number {
	return Math.min(REMOTE_POLL_MS * 2 ** Math.max(0, errors), REMOTE_POLL_MAX_DELAY_MS);
}

const ANSI_RE = new RegExp(
	"\\u001B(?:\\[[0-?]*[ -/]*[@-~]|\\][^\\u0007\\u001B]*(?:\\u0007|\\u001B\\\\)|[@-Z\\\\-_]|[()][0-9A-Za-z])",
	"g",
);
const CONTROL_RE = new RegExp("[\\u0000-\\u0008\\u000B-\\u001F\\u007F-\\u009F]", "g");

export function cleanPreview(text: string): string {
	return text.replace(ANSI_RE, "").replace(/\r\n?/g, "\n").replace(CONTROL_RE, "");
}

export function reducePoll(state: PollState, result: RemoteResult<PreviewReply>): PollState {
	if (result.ok) {
		return {
			phase: "live",
			preview: cleanPreview(result.data.preview),
			truncated: result.data.truncated,
			latencyMs: result.data.latencyMs,
			error: null,
			consecutive: 0,
			stopped: false,
			delayMs: REMOTE_POLL_MS,
		};
	}
	const { error } = result;
	if (error.code === "runner_busy") {
		return { ...state, delayMs: backoffDelay(1) };
	}
	if (error.status === 404 || error.code === "unknown_runner") {
		return { ...state, phase: "gone", error, stopped: true };
	}
	if (!isCountedError(error.code)) {
		return { ...state, phase: "error", error, stopped: true };
	}
	const consecutive = state.consecutive + 1;
	const stopped = consecutive >= REMOTE_POLL_MAX_ERRORS;
	return {
		...state,
		phase: "error",
		error,
		consecutive,
		stopped,
		delayMs: backoffDelay(consecutive),
	};
}

export interface PollTimers {
	set: (fn: () => void, ms: number) => unknown;
	clear: (handle: unknown) => void;
}

export interface PollerOptions {
	runner: string;
	sessionId: string;
	onState: (state: PollState) => void;
	fetchImpl?: typeof fetch;
	timers?: PollTimers;
	inView?: boolean;
	tabVisible?: boolean;
}

export interface RemotePoller {
	start: () => void;
	setInView: (inView: boolean) => void;
	setTabVisible: (visible: boolean) => void;
	retry: () => void;
	dispose: () => void;
	getState: () => PollState;
}

const DEFAULT_TIMERS: PollTimers = {
	set: (fn, ms) => after(ms, fn),
	clear: (handle) => {
		if (typeof handle === "function") handle();
	},
};

function hostFetch(): typeof fetch {
	return ((input: Parameters<typeof fetch>[0], init?: Parameters<typeof fetch>[1]) =>
		fetch(input, init)) as typeof fetch;
}

interface PollerCore {
	options: PollerOptions;
	fetchImpl: typeof fetch;
	timers: PollTimers;
	state: PollState;
	inView: boolean;
	tabVisible: boolean;
	disposed: boolean;
	inFlight: boolean;
	timer: unknown;
}

const pollerVisible = (core: PollerCore) => core.inView && core.tabVisible;

function pollerClearTimer(core: PollerCore): void {
	if (core.timer !== null) {
		core.timers.clear(core.timer);
		core.timer = null;
	}
}

const pollerRunnable = (core: PollerCore) =>
	!core.disposed && !core.state.stopped && pollerVisible(core) && !core.inFlight && core.timer === null;

function pollerTick(core: PollerCore): void {
	core.timer = null;
	if (core.disposed || core.state.stopped || !pollerVisible(core) || core.inFlight) return;
	core.inFlight = true;
	void fetchRemotePreview(core.options.runner, core.options.sessionId, PREVIEW_LINES, core.fetchImpl).then(
		(result) => {
			core.inFlight = false;
			if (core.disposed) return;
			core.state = reducePoll(core.state, result);
			core.options.onState(core.state);
			if (pollerRunnable(core)) core.timer = core.timers.set(() => pollerTick(core), core.state.delayMs);
		},
	);
}

function pollerKick(core: PollerCore): void {
	if (pollerRunnable(core)) pollerTick(core);
}

function pollerShow(core: PollerCore): void {
	if (pollerVisible(core)) pollerKick(core);
	else pollerClearTimer(core);
}

export function createRemotePoller(options: PollerOptions): RemotePoller {
	const core: PollerCore = {
		options,
		fetchImpl: options.fetchImpl ?? hostFetch(),
		timers: options.timers ?? DEFAULT_TIMERS,
		state: INITIAL_POLL,
		inView: options.inView ?? true,
		tabVisible: options.tabVisible ?? true,
		disposed: false,
		inFlight: false,
		timer: null,
	};

	return {
		start: () => pollerKick(core),
		setInView(value) {
			core.inView = value;
			pollerShow(core);
		},
		setTabVisible(value) {
			core.tabVisible = value;
			pollerShow(core);
		},
		retry() {
			core.state = {
				...core.state,
				phase: "checking",
				error: null,
				consecutive: 0,
				stopped: false,
				delayMs: REMOTE_POLL_MS,
			};
			options.onState(core.state);
			pollerClearTimer(core);
			pollerKick(core);
		},
		dispose() {
			core.disposed = true;
			pollerClearTimer(core);
		},
		getState: () => core.state,
	};
}
