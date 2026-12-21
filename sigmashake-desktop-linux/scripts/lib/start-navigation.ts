import DesktopBridge, { DesktopView } from "desktopview";
import { bootNavigation } from "./nav-target";

export type PendingPull = (
	request: unknown,
) => Promise<{ url: string }> | undefined;

export function startNavigation(pull: PendingPull | null): void {
	let request: unknown;
	bootNavigation({
		attach: (apply) => {
			const rpc = DesktopView.defineRPC({
				handlers: { requests: {}, messages: { navigate: apply } },
			});
			new DesktopBridge.DesktopView({ rpc });
			request = rpc.request;
		},
		pull:
			pull === null
				? null
				: () =>
						pull(request) ?? Promise.reject(new Error("the pull is missing")),
		assign: (url) => window.location.assign(url),
		href: () => window.location.href,
	});
}
