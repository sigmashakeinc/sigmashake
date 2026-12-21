import { useEffect, useMemo, useSyncExternalStore } from "react";
import {
	sseStoreCounterSlice,
	sseStoreRegister,
	sseStoreSubscribe,
} from "./sseStore";

type CounterMap = Record<string, number>;

export function useSseEvents(events: string[]): CounterMap {
	const key = events.join("\u0000");
	// eslint-disable-next-line react-hooks/exhaustive-deps
	const names = useMemo(() => events.slice(), [key]);

	const getSlice = useMemo(() => () => sseStoreCounterSlice(names), [names]);
	const slice = useSyncExternalStore(sseStoreSubscribe, getSlice, getSlice);

	useEffect(() => sseStoreRegister(names), [names]);

	return useMemo(() => {
		const out: CounterMap = {};
		const values = slice.split(",");
		for (let i = 0; i < names.length; i++) {
			out[names[i] as string] = Number(values[i] ?? 0);
		}
		return out;
	}, [names, slice]);
}
