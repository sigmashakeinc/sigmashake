import { type ClassValue, cx } from "./cx";

type VariantGroup = Record<string, ClassValue>;
export type VariantShape = Record<string, VariantGroup>;

export interface CvaConfig<V extends VariantShape> {
	variants?: V;
	defaultVariants?: { [K in keyof V]?: keyof V[K] };
}

type VariantSelection<V extends VariantShape> = {
	[K in keyof V]?: keyof V[K] | null | undefined;
};

export type CvaProps<V extends VariantShape> = VariantSelection<V> & {
	class?: ClassValue;
	className?: ClassValue;
};

export type VariantProps<T> = T extends (props?: infer P) => string
	? Omit<NonNullable<P>, "class" | "className">
	: never;

function variantClasses(
	variants: VariantShape,
	defaultVariants: Record<string, unknown>,
	selections: Record<string, unknown>,
): ClassValue[] {
	const parts: ClassValue[] = [];
	for (const [group, choices] of Object.entries(variants)) {
		const chosen = selections[group] ?? defaultVariants[group];
		if (typeof chosen !== "string") continue;
		parts.push(choices[chosen]);
	}
	return parts;
}

export function cva<V extends VariantShape = VariantShape>(
	base: ClassValue,
	config?: CvaConfig<V>,
): (props?: CvaProps<V>) => string {
	return (props?: CvaProps<V>): string => {
		const parts: ClassValue[] = [base];
		const variants = config?.variants;
		if (variants) {
			const defaults: Record<string, unknown> = config?.defaultVariants ?? {};
			const selections: Record<string, unknown> = props ?? {};
			parts.push(...variantClasses(variants, defaults, selections));
		}
		parts.push(props?.class, props?.className);
		return cx(...parts);
	};
}
