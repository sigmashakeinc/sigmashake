import { useEffect, useState } from "react";
import type { KeptAnswer } from "../lib/kept-answer";

export function useKeptAnswer<T>(
	store: KeptAnswer<T>,
	key: string,
	fresh: T | null,
	failed: boolean,
): T | null {
	const [startStamp] = useState(() => store.stamp());
	const [earlier] = useState(() => ({ key, data: store.get(key) }));

	useEffect(() => {
		if (fresh !== null) store.keep(key, fresh, startStamp);
	}, [store, key, fresh, startStamp]);

	useEffect(() => {
		if (failed) store.forget();
	}, [store, failed]);

	if (fresh !== null) return fresh;
	if (failed || earlier.key !== key) return null;
	if (store.stamp() !== startStamp) return null;
	return earlier.data;
}
