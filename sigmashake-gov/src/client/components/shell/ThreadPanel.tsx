import {
	createContext,
	useCallback,
	useContext,
	useEffect,
	useRef,
	useState,
	type ReactNode,
} from "react";
import { createPortal } from "react-dom";

export interface PanelRegistration {
	title: string;
	close: () => void;
	wide: boolean;
}

interface ShellPanelApi {
	bodyEl: HTMLElement | null;
	register: (registration: PanelRegistration | null) => void;
}

const NO_PANEL: ShellPanelApi = { bodyEl: null, register: () => {} };

export const ShellPanelContext = createContext<ShellPanelApi>(NO_PANEL);

export function useShellPanel(): {
	registration: PanelRegistration | null;
	bodyRef: (el: HTMLElement | null) => void;
	api: ShellPanelApi;
} {
	const [registration, setRegistration] = useState<PanelRegistration | null>(
		null,
	);
	const [bodyEl, setBodyEl] = useState<HTMLElement | null>(null);
	const register = useCallback(
		(next: PanelRegistration | null) => setRegistration(next),
		[],
	);
	return {
		registration,
		bodyRef: setBodyEl,
		api: { bodyEl, register },
	};
}

export function ThreadPortal({
	open,
	title,
	onClose,
	wide = false,
	children,
}: {
	open: boolean;
	title: string;
	onClose: () => void;
	wide?: boolean;
	children: ReactNode;
}) {
	const { bodyEl, register } = useContext(ShellPanelContext);
	const closeRef = useRef(onClose);
	closeRef.current = onClose;
	useEffect(() => {
		if (!open) return;
		register({ title, close: () => closeRef.current(), wide });
		return () => register(null);
	}, [open, title, wide, register]);
	if (!open || bodyEl === null) return null;
	return createPortal(children, bodyEl);
}

export function ThreadPanel({
	registration,
	bodyRef,
}: {
	registration: PanelRegistration | null;
	bodyRef: (el: HTMLElement | null) => void;
}) {
	const open = registration !== null;
	const panelRef = useRef<HTMLElement | null>(null);
	useEffect(() => {
		if (!open) return;
		const previous = document.activeElement;
		panelRef.current?.focus({ preventScroll: true });
		return () => {
			if (previous instanceof HTMLElement && previous.isConnected) {
				previous.focus({ preventScroll: true });
			}
		};
	}, [open]);
	return (
		<aside
			ref={panelRef}
			tabIndex={-1}
			className="ss-detail"
			aria-label={registration?.title ?? "Thread"}
			data-testid="thread-panel"
			{...(open ? { "data-open": "" } : {})}
		>
			<div className="ss-detail-header">
				<span>{registration?.title ?? ""}</span>
				<button
					type="button"
					className="ss-iconbtn"
					aria-label="Close panel"
					title="Close panel (Esc)"
					onClick={() => registration?.close()}
				>
					<span aria-hidden="true">×</span>
				</button>
			</div>
			<div className="ss-detail-body" ref={bodyRef} />
		</aside>
	);
}
