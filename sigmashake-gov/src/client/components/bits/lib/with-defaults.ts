export function withDefaults<P extends object, D extends Partial<P>>(
	props: P,
	defaults: D,
): P & Required<Pick<P, keyof D & keyof P>> {
	const have = new Map(Object.entries(props));
	const filled: Record<string, unknown> = {};
	for (const [key, value] of Object.entries(defaults)) {
		if (have.get(key) === undefined) filled[key] = value;
	}
	return { ...props, ...filled } as P & Required<Pick<P, keyof D & keyof P>>;
}
