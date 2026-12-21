import { useCallback, useEffect, useState } from "react";
import { csrfHeaders } from "../lib/csrf";
import { useFetch } from "./useFetch";

export interface SelfProtectionState {
	present: boolean;
	enabled: boolean;
	ruleCount: number;
	ids?: string[];
}

const CHANGED_EVENT = "ssg:self-protection-changed";

export function useSelfProtection() {
	const { data, loading, refetch } = useFetch<SelfProtectionState>(
		"/api/json/self-protection",
	);
	const [saving, setSaving] = useState(false);

	useEffect(() => {
		const onChange = () => refetch();
		window.addEventListener(CHANGED_EVENT, onChange);
		return () => window.removeEventListener(CHANGED_EVENT, onChange);
	}, [refetch]);

	const setEnabled = useCallback(async (next: boolean) => {
		setSaving(true);
		try {
			await fetch("/api/json/self-protection", {
				method: "POST",
				headers: { "Content-Type": "application/json", ...csrfHeaders() },
				body: JSON.stringify({ enabled: next }),
			});
			window.dispatchEvent(new Event(CHANGED_EVENT));
		} finally {
			setSaving(false);
		}
	}, []);

	return {
		enabled: data?.enabled ?? false,
		present: data?.present ?? false,
		ruleCount: data?.ruleCount ?? 0,
		loading,
		saving,
		setEnabled,
		refetch,
	};
}
