import { useCallback, useEffect, useState } from "react";
import { csrfHeaders } from "../lib/csrf";
import { useCan } from "../lib/whoami";
import { useFetch } from "./useFetch";

export interface RuleWriteProtectionState {
	enforced: boolean;
}

const CHANGED_EVENT = "ssg:rule-write-protection-changed";

async function describeFailure(res: Response): Promise<string> {
	try {
		const body: unknown = await res.json();
		if (typeof body === "object" && body !== null) {
			const message = (body as Record<string, unknown>)["error"];
			if (typeof message === "string" && message.length > 0) return message;
		}
	} catch {
	}
	return `Request failed (HTTP ${res.status})`;
}

export function useRuleWriteProtection() {
	const { data, loading, refetch } = useFetch<RuleWriteProtectionState>(
		"/api/json/rule-write-enforcement",
	);
	const [saving, setSaving] = useState(false);
	const [error, setError] = useState<string | null>(null);
	const locked = !useCan("config_admin");

	useEffect(() => {
		const onChange = () => refetch();
		window.addEventListener(CHANGED_EVENT, onChange);
		return () => window.removeEventListener(CHANGED_EVENT, onChange);
	}, [refetch]);

	const setEnforced = useCallback(async (next: boolean) => {
		setSaving(true);
		setError(null);
		try {
			const res = await fetch("/api/json/rule-write-enforcement", {
				method: "POST",
				headers: { "Content-Type": "application/json", ...csrfHeaders() },
				body: JSON.stringify({ enforced: next }),
			});
			if (!res.ok) setError(await describeFailure(res));
		} catch (e) {
			setError(e instanceof Error ? e.message : String(e));
		} finally {
			window.dispatchEvent(new Event(CHANGED_EVENT));
			setSaving(false);
		}
	}, []);

	return {
		enforced: data?.enforced ?? true,
		loaded: data !== null,
		loading,
		saving,
		locked,
		error,
		setEnforced,
		refetch,
	};
}
