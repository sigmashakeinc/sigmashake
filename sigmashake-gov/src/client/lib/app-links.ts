import { parseAppsPath, pluginHrefToAppHref } from "./nav-sections";

export function spaRouteForHref(href: string): string | null {
	if (!href || href.startsWith("http") || href.startsWith("//")) return null;
	if (href === "/workspace" || href.startsWith("/workspace/")) return null;
	const mapped = pluginHrefToAppHref(href);
	return mapped.startsWith("/plugins/") ? null : mapped;
}

let pluginFrameWindow: unknown = null;
let pluginFrameId: string | null = null;

export function setPluginFrame(
	frame: { contentWindow?: unknown } | null,
	pluginId: string | null = null,
): void {
	pluginFrameWindow = frame?.contentWindow ?? null;
	pluginFrameId = frame ? pluginId : null;
}

export type PluginFrameAction =
	| { kind: "navigate"; route: string }
	| { kind: "assign"; href: string }
	| { kind: "location"; url: string }
	| { kind: "history"; delta: -1 | 1 };

function isSameOriginPath(href: string): boolean {
	return href.startsWith("/") && !href.startsWith("//") && !href.includes("\\");
}

function isFromPluginFrame(
	event: { origin: string; source: unknown },
	ownOrigin: string,
	frame: unknown,
): boolean {
	if (frame === null || frame === undefined || event.source !== frame) return false;
	return event.origin === "null" || event.origin === ownOrigin;
}

function actionForHref(
	type: unknown,
	href: string,
	activePluginId: string | null,
): PluginFrameAction | null {
	if (type === "ss:navigate") {
		const route = spaRouteForHref(href);
		return route === null ? { kind: "assign", href } : { kind: "navigate", route };
	}
	if (type === "ss:location") {
		const url = pluginHrefToAppHref(href);
		const app = parseAppsPath(url.split(/[?#]/u)[0] ?? "");
		return app !== null && app.id === activePluginId ? { kind: "location", url } : null;
	}
	return null;
}

function messageObject(data: unknown): object | null {
	return typeof data === "object" && data !== null ? data : null;
}

function historyAction(delta: unknown): PluginFrameAction | null {
	return delta === -1 || delta === 1 ? { kind: "history", delta } : null;
}

export function parsePluginFrameMessage(
	event: { origin: string; data: unknown; source: unknown },
	ownOrigin: string,
	frame: unknown,
	activePluginId: string | null = null,
): PluginFrameAction | null {
	if (!isFromPluginFrame(event, ownOrigin, frame)) return null;
	const data = messageObject(event.data);
	if (data === null) return null;
	const { type, href, delta } = data as {
		type?: unknown;
		href?: unknown;
		delta?: unknown;
	};
	if (type === "ss:history") return historyAction(delta);
	if (typeof href !== "string" || !isSameOriginPath(href)) return null;
	return actionForHref(type, href, activePluginId);
}

function isForeignClick(e: MouseEvent): boolean {
	if (e.defaultPrevented || e.button !== 0) return true;
	return e.metaKey || e.ctrlKey || e.shiftKey || e.altKey;
}

function routableAnchor(e: MouseEvent): Element | null {
	if (isForeignClick(e)) return null;
	const origin = e.target;
	if (!(origin instanceof Element)) return null;
	const anchor = origin.closest("a");
	if (!anchor) return null;
	if (anchor.hasAttribute("download")) return null;
	const anchorTarget = anchor.getAttribute("target");
	if (anchorTarget && anchorTarget !== "_self") return null;
	return anchor;
}

function runFrameAction(
	action: PluginFrameAction,
	navigate: (path: string) => void,
): void {
	if (action.kind === "history") history.go(action.delta);
	else if (action.kind === "assign") window.location.assign(action.href);
	else if (action.kind === "location") history.replaceState(history.state, "", action.url);
	else navigate(action.route);
}

export function installLinkRouting(
	navigate: (path: string) => void,
): () => void {
	const onClick = (e: MouseEvent) => {
		const anchor = routableAnchor(e);
		if (anchor === null) return;
		const route = spaRouteForHref(anchor.getAttribute("href") ?? "");
		if (route === null) return;
		e.preventDefault();
		navigate(route);
	};
	const onMessage = (e: MessageEvent) => {
		const action = parsePluginFrameMessage(
			e,
			window.location.origin,
			pluginFrameWindow,
			pluginFrameId,
		);
		if (action === null) return;
		runFrameAction(action, navigate);
	};
	document.addEventListener("click", onClick);
	window.addEventListener("message", onMessage);
	return () => {
		document.removeEventListener("click", onClick);
		window.removeEventListener("message", onMessage);
	};
}
