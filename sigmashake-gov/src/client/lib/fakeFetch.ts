export type FetchCall = (input: RequestInfo | URL, init?: RequestInit) => Promise<Response>;

export function fakeFetch(fn: FetchCall): typeof fetch {
	return Object.assign(fn, { preconnect: (): void => {} });
}
