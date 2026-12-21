import { isRecord, type LaunchOutcome, type NodeHost } from "./launch";

export const BOARD_KEY = "ssg-mono-board";

export interface BoardNode {
	slug: string;
	sessionId: string | null;
	error: string | null;
	host?: NodeHost;
}

export interface BoardGoal {
	id: string;
	goal: string;
	nodes: BoardNode[];
}

export interface Board {
	goals: BoardGoal[];
}

export type BoardStorage = Pick<Storage, "getItem" | "setItem" | "removeItem">;

export const EMPTY_BOARD: Board = { goals: [] };

function parseHost(value: unknown): NodeHost | undefined {
	if (!isRecord(value)) return undefined;
	const { runner, label, osLabel, mode } = value;
	if (runner !== null && typeof runner !== "string") return undefined;
	if (typeof label !== "string" || typeof osLabel !== "string") return undefined;
	if (mode !== "agent" && mode !== "command") return undefined;
	return { runner, label, osLabel, mode };
}

function parseNode(value: unknown): BoardNode | null {
	if (!isRecord(value) || typeof value["slug"] !== "string") return null;
	const sessionId = value["sessionId"];
	const error = value["error"];
	if (sessionId !== null && typeof sessionId !== "string") return null;
	const host = parseHost(value["host"]);
	return {
		slug: value["slug"],
		sessionId,
		error: typeof error === "string" ? error : null,
		...(host ? { host } : {}),
	};
}

export function parseBoard(text: string | null): Board {
	if (text === null) return EMPTY_BOARD;
	try {
		const raw: unknown = JSON.parse(text);
		if (!isRecord(raw) || !Array.isArray(raw["goals"])) return EMPTY_BOARD;
		const goals: BoardGoal[] = [];
		for (const item of raw["goals"] as unknown[]) {
			if (!isRecord(item)) continue;
			if (typeof item["id"] !== "string" || typeof item["goal"] !== "string") continue;
			if (!Array.isArray(item["nodes"])) continue;
			const nodes = (item["nodes"] as unknown[])
				.map(parseNode)
				.filter((node): node is BoardNode => node !== null);
			goals.push({ id: item["id"], goal: item["goal"], nodes });
		}
		return { goals };
	} catch {
		return EMPTY_BOARD;
	}
}

export function loadBoard(storage: BoardStorage | undefined = safeStorage()): Board {
	try {
		return parseBoard(storage?.getItem(BOARD_KEY) ?? null);
	} catch {
		return EMPTY_BOARD;
	}
}

export function saveBoard(
	board: Board,
	storage: BoardStorage | undefined = safeStorage(),
): void {
	try {
		if (board.goals.length === 0) storage?.removeItem(BOARD_KEY);
		else storage?.setItem(BOARD_KEY, JSON.stringify(board));
	} catch {
	}
}

function safeStorage(): BoardStorage | undefined {
	try {
		return typeof sessionStorage === "undefined" ? undefined : sessionStorage;
	} catch {
		return undefined;
	}
}

export function addGoal(
	board: Board,
	id: string,
	goal: string,
	outcomes: readonly LaunchOutcome[],
): Board {
	const nodes: BoardNode[] = outcomes.map((outcome) => {
		const host = outcome.host ? { host: outcome.host } : {};
		return outcome.ok
			? { slug: outcome.slug, sessionId: outcome.sessionId, error: null, ...host }
			: {
					slug: outcome.slug,
					sessionId: null,
					error: outcome.code ? `${outcome.code}: ${outcome.message}` : outcome.message,
					...host,
				};
	});
	return { goals: [...board.goals, { id, goal, nodes }] };
}

export function runnerOf(node: BoardNode): string | null {
	return node.host?.runner ?? null;
}

export function isRemoteNode(node: BoardNode): boolean {
	return runnerOf(node) !== null && node.sessionId !== null;
}

export function nodeKey(node: BoardNode): string {
	return `${runnerOf(node) ?? "local"}/${node.sessionId ?? ""}`;
}

export function pruneGone(board: Board, gone: ReadonlySet<string>): Board {
	if (gone.size === 0) return board;
	const goals = board.goals
		.map((goal) => ({
			...goal,
			nodes: goal.nodes.filter(
				(node) =>
					node.sessionId === null || runnerOf(node) !== null || !gone.has(node.sessionId),
			),
		}))
		.filter((goal) => goal.nodes.length > 0);
	return { goals };
}

export function sessionIds(board: Board): string[] {
	return board.goals.flatMap((goal) =>
		goal.nodes.flatMap((node) =>
			node.sessionId === null || runnerOf(node) !== null ? [] : [node.sessionId],
		),
	);
}

export const WINDOW_W = 520;
export const WINDOW_H = 340;
export const HUB_W = 220;
export const HUB_H = 96;
const GAP = 24;
const PAD = 24;
const HUB_GAP = 72;

export interface Box {
	x: number;
	y: number;
	w: number;
	h: number;
}

export interface Edge {
	x1: number;
	y1: number;
	x2: number;
	y2: number;
}

export interface GroupLayout {
	width: number;
	height: number;
	hub: Box;
	windows: Box[];
	edges: Edge[];
}

export function layoutGroup(count: number): GroupLayout {
	const cols = count > 1 ? 2 : 1;
	const rows = Math.max(1, Math.ceil(count / cols));
	const height = rows * WINDOW_H + (rows - 1) * GAP + 2 * PAD;
	const gridX = PAD + HUB_W + HUB_GAP;
	const width = gridX + cols * WINDOW_W + (cols - 1) * GAP + PAD;
	const hub: Box = { x: PAD, y: (height - HUB_H) / 2, w: HUB_W, h: HUB_H };
	const windows: Box[] = [];
	for (let i = 0; i < count; i++) {
		windows.push({
			x: gridX + (i % cols) * (WINDOW_W + GAP),
			y: PAD + Math.floor(i / cols) * (WINDOW_H + GAP),
			w: WINDOW_W,
			h: WINDOW_H,
		});
	}
	const edges = windows.map((win) => ({
		x1: hub.x + hub.w,
		y1: hub.y + hub.h / 2,
		x2: win.x,
		y2: win.y + win.h / 2,
	}));
	return { width, height, hub, windows, edges };
}
