import { Component } from "react";
import type { ErrorInfo, ReactNode } from "react";

interface TerminalErrorBoundaryProps {
  children: ReactNode;
}

interface TerminalErrorBoundaryState {
  error: Error | null;
}

export class TerminalErrorBoundary extends Component<
  TerminalErrorBoundaryProps,
  TerminalErrorBoundaryState
> {
  state: TerminalErrorBoundaryState = { error: null };

  static getDerivedStateFromError(error: Error): TerminalErrorBoundaryState {
    return { error };
  }

  componentDidCatch(error: Error, info: ErrorInfo): void {
    // eslint-disable-next-line no-console
    console.error("[GHOSTMUX] terminal crashed:", error, info.componentStack);
  }

  render(): ReactNode {
    const { error } = this.state;
    if (error) {
      return (
        <div className="ghostmux-error-fallback" role="alert">
          <strong className="ghostmux-error-fallback-title">
            The terminal hit an error and was paused.
          </strong>
          <span className="ghostmux-error-fallback-body">
            Reload the page to restart it. The rest of the dashboard is
            unaffected.
          </span>
        </div>
      );
    }
    return this.props.children;
  }
}
