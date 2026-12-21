export function tokenFetch(
  getToken: () => string | undefined,
  base: typeof fetch = (input, init) => fetch(input, init),
): typeof fetch {
  return ((input: RequestInfo | URL, init?: RequestInit) => {
    const token = getToken();
    if (!token) return base(input, init);
    const headers = new Headers(init?.headers);
    headers.set('X-SigmaShake-Token', token);
    return base(input, {...init, headers});
  }) as typeof fetch;
}
