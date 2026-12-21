import {
	useCallback,
	useLayoutEffect,
	useRef,
	useState,
	type KeyboardEvent,
	type PointerEvent,
} from "react";
import {
	clampSidebarWidth,
	readSidebarWidth,
	SIDEBAR_DEFAULT,
	SIDEBAR_MAX,
	SIDEBAR_MIN,
	sidebarWidthForKey,
	writeSidebarWidth,
} from "./sidebar-width";

const WIDTH_VAR = "--ss-shell-sidebar-w";

interface Drag {
	startX: number;
	startWidth: number;
	last: number;
}

function appOf(handle: HTMLElement | null): HTMLElement | null {
	return handle?.closest<HTMLElement>(".ss-app") ?? null;
}

function paint(handle: HTMLElement | null, px: number): void {
	appOf(handle)?.style.setProperty(WIDTH_VAR, `${px}px`);
}

export function SidebarResizer() {
	const handle = useRef<HTMLDivElement>(null);
	const drag = useRef<Drag | null>(null);
	const [width, setWidth] = useState(readSidebarWidth);

	useLayoutEffect(() => {
		paint(handle.current, width);
	}, [width]);

	const commit = useCallback((px: number) => {
		const next = clampSidebarWidth(px);
		setWidth(next);
		writeSidebarWidth(next);
	}, []);

	function onPointerDown(e: PointerEvent<HTMLDivElement>): void {
		if (e.button !== 0) return;
		e.preventDefault();
		e.currentTarget.setPointerCapture(e.pointerId);
		drag.current = { startX: e.clientX, startWidth: width, last: width };
		appOf(e.currentTarget)?.setAttribute("data-resizing", "");
	}

	function onPointerMove(e: PointerEvent<HTMLDivElement>): void {
		const state = drag.current;
		if (state === null) return;
		state.last = clampSidebarWidth(state.startWidth + e.clientX - state.startX);
		paint(e.currentTarget, state.last);
	}

	function endDrag(e: PointerEvent<HTMLDivElement>): void {
		const state = drag.current;
		if (state === null) return;
		drag.current = null;
		appOf(e.currentTarget)?.removeAttribute("data-resizing");
		commit(state.last);
	}

	function onKeyDown(e: KeyboardEvent<HTMLDivElement>): void {
		const next = sidebarWidthForKey(e.key, width);
		if (next === null) return;
		e.preventDefault();
		commit(next);
	}

	return (
		<div
			ref={handle}
			className="ss-resizer"
			role="separator"
			aria-orientation="vertical"
			aria-label="Resize the sidebar"
			aria-valuemin={SIDEBAR_MIN}
			aria-valuemax={SIDEBAR_MAX}
			aria-valuenow={width}
			tabIndex={0}
			onPointerDown={onPointerDown}
			onPointerMove={onPointerMove}
			onPointerUp={endDrag}
			onPointerCancel={endDrag}
			onDoubleClick={() => commit(SIDEBAR_DEFAULT)}
			onKeyDown={onKeyDown}
		/>
	);
}
