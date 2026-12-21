import { useEffect, useState, type RefObject } from "react";
import { hasIntersectionObserver } from "./dom-guards";

export function useInViewOnce(
	ref: RefObject<HTMLElement | null>,
	threshold: number,
	rootMargin: string,
): boolean {
	const [inView, setInView] = useState(false);
	useEffect(() => {
		const el = ref.current;
		if (!el) return;
		if (!hasIntersectionObserver()) {
			setInView(true);
			return;
		}
		const observer = new IntersectionObserver(
			(entries) => {
				if (entries[0]?.isIntersecting) setInView(true);
			},
			{ threshold, rootMargin },
		);
		observer.observe(el);
		return () => observer.disconnect();
	}, [ref, threshold, rootMargin]);
	return inView;
}
