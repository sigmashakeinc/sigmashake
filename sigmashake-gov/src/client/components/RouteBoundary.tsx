import { Component } from "react";
import type { ReactNode } from "react";
import { hardReload } from "../lib/hard-reload";
import { StaleBundleError } from "../lib/load-chunk";

interface RouteBoundaryProps {
	children: ReactNode;
	resetKey?: string;
}

interface RouteBoundaryState {
	error: Error | null;
	resetKey: string | undefined;
}

interface RouteErrorViewProps {
	error: Error;
	onReload: () => void;
}

export function RouteErrorView({ error, onReload }: RouteErrorViewProps) {
	const stale = error instanceof StaleBundleError;
	return (
		<div
			role={stale ? "status" : "alert"}
			className="flex flex-col items-center justify-center gap-3 py-24 text-sm text-[var(--ds-text-secondary)]"
		>
			<p>
				{stale
					? "A new version is ready. Your terminal stays connected until you reload."
					: "This page could not load. The dashboard may have been updated."}
			</p>
			<button type="button" className="underline" onClick={onReload}>
				Reload
			</button>
		</div>
	);
}

export class RouteBoundary extends Component<
	RouteBoundaryProps,
	RouteBoundaryState
> {
	state: RouteBoundaryState = { error: null, resetKey: this.props.resetKey };

	static getDerivedStateFromError(error: Error): Partial<RouteBoundaryState> {
		return { error };
	}

	static getDerivedStateFromProps(
		props: RouteBoundaryProps,
		state: RouteBoundaryState,
	): Partial<RouteBoundaryState> | null {
		if (props.resetKey !== state.resetKey) {
			return { error: null, resetKey: props.resetKey };
		}
		return null;
	}

	componentDidCatch(error: Error): void {
		// eslint-disable-next-line no-console
		(error instanceof StaleBundleError ? console.warn : console.error)(
			"[route] page failed to load:",
			error,
		);
	}

	render(): ReactNode {
		if (this.state.error === null) return this.props.children;
		return (
			<RouteErrorView
				error={this.state.error}
				onReload={() => void hardReload()}
			/>
		);
	}
}
