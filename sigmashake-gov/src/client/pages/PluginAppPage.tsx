import { useCallback, useEffect, useState } from "react";
import { setPluginFrame } from "../lib/app-links";
import { appFramePath } from "../lib/nav-sections";
import { pluginFrameAllow } from "./plugin-frame-policy";

interface Place {
	pathname: string;
	search: string;
	hash: string;
}

function placeFor(pathname: string): Place {
	return {
		pathname,
		search: window.location.search,
		hash: window.location.hash,
	};
}

export function PluginAppPage({
	pluginId,
	label,
	pathname,
}: {
	pluginId: string;
	label: string;
	pathname: string;
}) {
	const [place, setPlace] = useState<Place>(() => placeFor(pathname));
	if (place.pathname !== pathname) setPlace(placeFor(pathname));
	useEffect(() => {
		const onPop = () => {
			const { search, hash } = window.location;
			setPlace((prev) =>
				prev.search === search && prev.hash === hash
					? prev
					: { ...prev, search, hash },
			);
		};
		window.addEventListener("popstate", onPop);
		return () => window.removeEventListener("popstate", onPop);
	}, []);
	const src =
		appFramePath(place.pathname, place.search, place.hash) ??
		`/plugins/${pluginId}/`;
	const ref = useCallback(
		(el: HTMLIFrameElement | null) => setPluginFrame(el, pluginId),
		[pluginId],
	);
	return (
		<iframe
			key={src}
			ref={ref}
			title={label}
			src={src}
			allow={pluginFrameAllow(pluginId)}
			className="plugin-app-frame"
		/>
	);
}

export function PluginAppStatus({ state }: { state: "loading" | "error" }) {
	return (
		<div
			className="flex flex-col items-center justify-center py-24 text-[var(--ds-text-secondary)]"
			role={state === "error" ? "alert" : "status"}
			aria-busy={state === "loading" ? "true" : undefined}
		>
			<p className="text-sm">
				{state === "error"
					? "The plugin list did not load."
					: "Loading the plugin..."}
			</p>
			<a href="/" className="mt-4 text-xs underline">
				Back to dashboard
			</a>
		</div>
	);
}
