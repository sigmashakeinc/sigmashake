export type ClassDictionary = { [key: string]: unknown };
export type ClassValue =
	| string
	| number
	| bigint
	| null
	| boolean
	| undefined
	| ClassValue[]
	| ClassDictionary;

function collect(value: ClassValue, out: string[]): void {
	if (!value) return;
	const kind = typeof value;
	if (kind === "string" || kind === "number" || kind === "bigint") {
		out.push(String(value));
		return;
	}
	if (Array.isArray(value)) {
		for (const item of value) collect(item, out);
		return;
	}
	if (kind === "object") {
		for (const [key, truthy] of Object.entries(value as ClassDictionary)) {
			if (truthy) out.push(key);
		}
	}
}

export function cx(...inputs: ClassValue[]): string {
	const out: string[] = [];
	for (const input of inputs) collect(input, out);
	return out.join(" ");
}
