import { useEffect, useState } from "react";
import { csrfHeaders } from "../lib/csrf";
import { type ApiResult, fetchApiResult } from "../terminal/apiResult";
import { Alert } from "./ui/alert";

export const JUDGE_DOWN_URL = "/api/terminal/accept";
export const JUDGE_DOWN_POLL_MS = 30_000;
export const JUDGE_DOWN_TEXT_MAX = 200;
const JUDGE_DOWN_TIMEOUT_MS = 10_000;

export interface JudgeDownState {
	since: string;
	lastError: string;
}

function isRecord(value: unknown): value is Record<string, unknown> {
	return typeof value === "object" && value !== null;
}

export function judgeDownFromWire(value: unknown): JudgeDownState | null {
	if (!isRecord(value)) return null;
	const since = value.judgeDownSince;
	if (typeof since !== "string" || Number.isNaN(Date.parse(since))) return null;
	const lastError = value.judgeLastError;
	return { since, lastError: typeof lastError === "string" ? lastError : "" };
}

export function judgeDownFromResult(
	result: ApiResult<unknown>,
): JudgeDownState | null {
	if (result.kind !== "success") return null;
	return judgeDownFromWire(result.data);
}

export async function fetchJudgeDown(): Promise<JudgeDownState | null> {
	const result = await fetchApiResult(
		JUDGE_DOWN_URL,
		{
			headers: { ...csrfHeaders() },
			signal: AbortSignal.timeout(JUDGE_DOWN_TIMEOUT_MS),
		},
		isRecord,
	);
	return judgeDownFromResult(result);
}

export function truncateError(
	text: string,
	max: number = JUDGE_DOWN_TEXT_MAX,
): string {
	if (text.length <= max) return text;
	return `${text.slice(0, max - 1)}…`;
}

export interface PollTimers {
	setInterval: (cb: () => void, ms: number) => unknown;
	clearInterval: (handle: unknown) => void;
}

const REAL_TIMERS: PollTimers = {
	setInterval: (cb, ms) => setInterval(cb, ms),
	clearInterval: (handle) =>
		clearInterval(handle as ReturnType<typeof setInterval>),
};

function pageVisible(): boolean {
	return (
		typeof document === "undefined" || document.visibilityState === "visible"
	);
}

export function startJudgeDownPoll(
	tick: () => void,
	pollMs: number,
	timers: PollTimers = REAL_TIMERS,
): () => void {
	const guarded = (): void => {
		if (pageVisible()) tick();
	};
	const hasDocument = typeof document !== "undefined";
	guarded();
	const handle = timers.setInterval(guarded, pollMs);
	if (hasDocument) document.addEventListener("visibilitychange", guarded);
	return () => {
		timers.clearInterval(handle);
		if (hasDocument) {
			document.removeEventListener("visibilitychange", guarded);
		}
	};
}

export function useJudgeDown(
	pollMs: number = JUDGE_DOWN_POLL_MS,
): JudgeDownState | null {
	const [down, setDown] = useState<JudgeDownState | null>(null);
	useEffect(() => {
		let live = true;
		const tick = () => {
			fetchJudgeDown().then(
				(next) => {
					if (live) setDown(next);
				},
				() => {
					if (live) setDown(null);
				},
			);
		};
		const stop = startJudgeDownPoll(tick, pollMs);
		return () => {
			live = false;
			stop();
		};
	}, [pollMs]);
	return down;
}

export function judgeDownText(down: JudgeDownState): string {
	const when = new Date(down.since).toLocaleString();
	const why = truncateError(down.lastError);
	return `Auto-approve judge is down since ${when}: ${why}`;
}

export function JudgeDownBannerView({ down }: { down: JudgeDownState | null }) {
	if (down === null) return null;
	return (
		<Alert
			tone="warn"
			action={
				<a className="underline" href="/terminal">
					Open SS Terminal
				</a>
			}
		>
			<span>{judgeDownText(down)}</span>
		</Alert>
	);
}

export function JudgeDownBanner() {
	const down = useJudgeDown();
	return <JudgeDownBannerView down={down} />;
}
