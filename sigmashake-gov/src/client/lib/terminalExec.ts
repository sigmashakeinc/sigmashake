export interface TerminalExecSuccess {
	ok: true;
	sessionId: string;
	focusEvent: string;
}

export interface TerminalExecFailure {
	ok: false;
	error: string;
}

export type TerminalExecResult = TerminalExecSuccess | TerminalExecFailure;

function isRecord(v: unknown): v is Record<string, unknown> {
	return v !== null && typeof v === "object";
}

export async function runInGovernedTerminal(
	command: string,
	title: string,
	csrfHeaders: Record<string, string>,
): Promise<TerminalExecResult> {
	try {
		const res = await fetch("/api/terminal/exec", {
			method: "POST",
			headers: { "Content-Type": "application/json", ...csrfHeaders },
			body: JSON.stringify({ command, title }),
		});
		const body: unknown = await res.json().catch(() => null);
		if (!res.ok) {
			const error =
				isRecord(body) && typeof body.error === "string"
					? body.error
					: `Failed to start terminal session (HTTP ${String(res.status)})`;
			return { ok: false, error };
		}
		if (!isRecord(body) || typeof body.sessionId !== "string" || !body.sessionId) {
			return { ok: false, error: "Terminal exec response was malformed." };
		}
		return {
			ok: true,
			sessionId: body.sessionId,
			focusEvent: typeof body.focusEvent === "string" ? body.focusEvent : "",
		};
	} catch {
		return { ok: false, error: "Could not reach the ssg daemon on this origin." };
	}
}

export async function populateGovernedTerminal(
	command: string,
	title: string,
	csrfHeaders: Record<string, string>,
): Promise<TerminalExecResult> {
	try {
		const res = await fetch("/api/terminal/exec", {
			method: "POST",
			headers: { "Content-Type": "application/json", ...csrfHeaders },
			body: JSON.stringify({ command, title, draft: true }),
		});
		const body: unknown = await res.json().catch(() => null);
		if (!res.ok) {
			const error =
				isRecord(body) && typeof body.error === "string"
					? body.error
					: `Failed to start terminal session (HTTP ${String(res.status)})`;
			return { ok: false, error };
		}
		if (!isRecord(body) || typeof body.sessionId !== "string" || !body.sessionId) {
			return { ok: false, error: "Terminal exec response was malformed." };
		}
		return {
			ok: true,
			sessionId: body.sessionId,
			focusEvent: typeof body.focusEvent === "string" ? body.focusEvent : "",
		};
	} catch {
		return { ok: false, error: "Could not reach the ssg daemon on this origin." };
	}
}
