import { monoFont } from "../../lib/canvas-font";
import { decisionHue, type GraphTheme } from "./graph-theme";

export function makeRng(seed: number): () => number {
	let a = seed | 0;
	return () => {
		a = (a + 0x6d2b79f5) | 0;
		let t = a;
		t = Math.imul(t ^ (t >>> 15), t | 1);
		t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
		return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
	};
}

const CLIENT_GLYPHS: Readonly<Record<string, string>> = {
	"claude-code": "C",
	"claude-code-ide": "C",
	cursor: ">",
	copilot: "H",
	codex: "X",
	pi: "P",
	antigravity: "A",
};

export function clientGlyph(client: string): string {
	return CLIENT_GLYPHS[client.toLowerCase()] ?? ".";
}

export function sessionHue(session: string): number {
	let h = 0;
	for (let i = 0; i < session.length; i++) {
		h = (Math.imul(h, 31) + session.charCodeAt(i)) | 0;
	}
	return (h >>> 0) % 360;
}

const HALO_ALPHA = 0.1;

export function drawClusterHalos(
	ctx: CanvasRenderingContext2D,
	centroids: Map<string, { x: number; y: number; n: number }>,
): void {
	ctx.save();
	ctx.globalAlpha = HALO_ALPHA;
	for (const [session, centroid] of centroids) {
		const { x, y, n } = centroid;
		const r = 50 + Math.min(n, 12) * 7;
		ctx.fillStyle = `hsl(${sessionHue(session)},80%,55%)`;
		ctx.beginPath();
		ctx.arc(x, y, r, 0, Math.PI * 2);
		ctx.fill();
	}
	ctx.restore();
}

export function drawDecisionPulse(
	ctx: CanvasRenderingContext2D,
	x: number,
	y: number,
	t: number,
	color: string,
	maxR: number,
	maxAlpha: number,
): void {
	const r = 8 + maxR * t;
	const alpha = Math.max(0, 1 - t) * maxAlpha;
	if (alpha <= 0) return;
	ctx.save();
	ctx.globalAlpha = alpha;
	ctx.fillStyle = color;
	ctx.beginPath();
	ctx.arc(x, y, r, 0, Math.PI * 2);
	ctx.fill();
	ctx.restore();
}

const _textWidthCache = new Map<string, number>();
const TEXT_CACHE_MAX = 256;
function cachedMeasure(ctx: CanvasRenderingContext2D, text: string): number {
	const key = `${ctx.font}|${text}`;
	const cached = _textWidthCache.get(key);
	if (cached !== undefined) return cached;
	const w = ctx.measureText(text).width;
	if (_textWidthCache.size >= TEXT_CACHE_MAX) {
		const first = _textWidthCache.keys().next().value;
		if (first !== undefined) _textWidthCache.delete(first);
	}
	_textWidthCache.set(key, w);
	return w;
}

export function drawSessionLabel(
	ctx: CanvasRenderingContext2D,
	x: number,
	y: number,
	session: string,
	recentTool: string,
	nodeCount: number,
	recentDecision: string,
	theme: GraphTheme,
): void {
	const clientName = (session.split(":")[0] ?? session).slice(0, 18);
	const glyph = clientGlyph(clientName);

	ctx.save();
	ctx.textAlign = "center";

	const line1 = `[${glyph}] ${clientName}`;
	const tool = recentTool.length > 14 ? recentTool.slice(0, 14) : recentTool;
	const line2 = `${tool} · ${nodeCount}`;

	ctx.font = monoFont(10, "bold");
	const w1 = cachedMeasure(ctx, line1);
	ctx.font = monoFont(9);
	const w2 = cachedMeasure(ctx, line2);
	const boxW = Math.max(w1, w2) + 10;
	const boxH = 28;

	ctx.fillStyle = theme.surface;
	ctx.fillRect(x - boxW / 2, y - 2, boxW, boxH);
	ctx.strokeStyle = theme.line;
	ctx.lineWidth = 1;
	ctx.strokeRect(x - boxW / 2 + 0.5, y - 1.5, boxW - 1, boxH - 1);
	ctx.fillStyle = decisionHue(theme, recentDecision);
	ctx.fillRect(x - boxW / 2, y - 2, 3, boxH);

	ctx.fillStyle = theme.fg;
	ctx.font = monoFont(10, "bold");
	ctx.fillText(line1, x, y + 10);

	ctx.fillStyle = theme.fgDim;
	ctx.font = monoFont(9);
	ctx.fillText(line2, x, y + 21);

	ctx.restore();
}

export function formatUptimeMs(ms: number): string {
	if (!Number.isFinite(ms) || ms < 0) ms = 0;
	if (ms < 60_000) {
		return `${(ms / 1000).toFixed(3)}s`;
	}
	if (ms < 3_600_000) {
		const m = Math.floor(ms / 60_000);
		const s = (ms % 60_000) / 1000;
		return `${m}:${s.toFixed(3).padStart(6, "0")}`;
	}
	const h = Math.floor(ms / 3_600_000);
	const remM = Math.floor((ms % 3_600_000) / 60_000);
	const remS = ((ms % 60_000) / 1000).toFixed(1).padStart(4, "0");
	return `${h}:${String(remM).padStart(2, "0")}:${remS}`;
}

export function drawSessionUptime(
	ctx: CanvasRenderingContext2D,
	x: number,
	y: number,
	elapsedMs: number,
	theme: GraphTheme,
): void {
	ctx.save();
	ctx.textAlign = "center";
	ctx.font = monoFont(10, "bold");
	ctx.fillStyle = theme.fgDim;
	ctx.fillText("uptime", x, y);
	ctx.font = monoFont(13, "bold");
	ctx.fillStyle = theme.fg;
	ctx.fillText(formatUptimeMs(elapsedMs), x, y + 13);
	ctx.restore();
}

export function drawCanvasUptime(
	ctx: CanvasRenderingContext2D,
	rightX: number,
	topY: number,
	elapsedMs: number,
	theme: GraphTheme,
): void {
	ctx.save();
	ctx.textAlign = "right";
	ctx.font = monoFont(10, "bold");
	ctx.fillStyle = theme.fgDim;
	ctx.fillText("LIVE", rightX, topY);
	ctx.font = monoFont(16, "bold");
	ctx.fillStyle = theme.fg;
	ctx.fillText(formatUptimeMs(elapsedMs), rightX, topY + 16);
	ctx.restore();
}

export function drawEdgeArrow(
	ctx: CanvasRenderingContext2D,
	x1: number,
	y1: number,
	x2: number,
	y2: number,
	color: string,
	alpha: number,
): void {
	const dx = x2 - x1;
	const dy = y2 - y1;
	const len = Math.sqrt(dx * dx + dy * dy);
	if (len < 24) return;
	const angle = Math.atan2(dy, dx);
	const nodeR = 9;
	const arrowLen = 6;
	const arrowW = 3.5;
	const tx = x2 - Math.cos(angle) * nodeR;
	const ty = y2 - Math.sin(angle) * nodeR;
	ctx.save();
	ctx.globalAlpha = alpha * 0.85;
	ctx.fillStyle = color;
	ctx.translate(tx, ty);
	ctx.rotate(angle);
	ctx.beginPath();
	ctx.moveTo(0, 0);
	ctx.lineTo(-arrowLen, -arrowW);
	ctx.lineTo(-arrowLen, arrowW);
	ctx.closePath();
	ctx.fill();
	ctx.restore();
}

const TOOL_GLYPHS: Readonly<Record<string, string>> = {
	Read: "▣",
	Write: "✎",
	Edit: "✎",
	MultiEdit: "✎",
	NotebookEdit: "✎",
	NotebookRead: "▣",
	Glob: "✦",
	Grep: "✦",
	LS: "⊞",
	Find: "✦",
	ToolSearch: "⊕",
	Bash: "$",
	Skill: "◈",
	WebFetch: "⌬",
	WebSearch: "⌬",
	Agent: "◇",
	Task: "⌘",
	TaskCreate: "⌘",
	TaskUpdate: "⌘",
	TaskList: "⌘",
	TaskGet: "⌘",
	TaskOutput: "⌘",
	TaskStop: "⌘",
	TodoWrite: "✓",
	TodoRead: "✓",
	AskUserQuestion: "?",
	EnterPlanMode: "◐",
	ExitPlanMode: "◑",
	EnterWorktree: "⎇",
	ExitWorktree: "⎇",
	PushNotification: "⏰",
	ScheduleWakeup: "⏰",
	CronCreate: "⏰",
	CronList: "⏰",
	CronDelete: "⏰",
	RemoteTrigger: "↗",
	Monitor: "◉",
};

export function toolGlyph(tool: string): string {
	if (!tool) return "·";
	const lastSep = tool.lastIndexOf("__");
	const base = lastSep >= 0 ? tool.slice(lastSep + 2) : tool;
	return TOOL_GLYPHS[base] ?? TOOL_GLYPHS[tool] ?? "·";
}
