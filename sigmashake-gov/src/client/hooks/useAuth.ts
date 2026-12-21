import { useCallback, useEffect } from "react";
import { csrfHeaders } from "../lib/csrf";
import { LOGOUT_UNREACHABLE, logoutFailureText } from "../lib/logout-failure";
import { noteSessionIdentity } from "../lib/session-data";
import { useCan } from "../lib/whoami";
import { clearHomeCache } from "../pages/terminalHome/cache";
import { useFetch } from "./useFetch";
import { useSseEvents } from "./useSseEvents";

export interface AuthStatus {
	authenticated: boolean;
	status: string;
	email: string | null;
	auth_method: string | null;
	detail?: string | null;
}

export interface UseAuth {
	status: AuthStatus | null;
	loading: boolean;
	error: string | null;
	signedIn: boolean;
	email: string | null;
	locked: boolean;
	signOut: () => Promise<string | null>;
	refetch: () => void;
}

export function emitAuthChanged(): void {
	try {
		window.dispatchEvent(new CustomEvent("auth-changed"));
	} catch {
	}
}

export function useAuth(): UseAuth {
	const sse = useSseEvents(["auth-changed"]);
	const { data, loading, error, refetch } = useFetch<AuthStatus>("/api/auth/status", [
		sse["auth-changed"],
	]);

	useEffect(() => {
		if (data) noteSessionIdentity(data.authenticated, data.email);
	}, [data]);

	useEffect(() => {
		const handler = () => refetch();
		window.addEventListener("auth-changed", handler);
		return () => window.removeEventListener("auth-changed", handler);
	}, [refetch]);

	const canAdmin = useCan("config_admin");

	const signOut = useCallback(async (): Promise<string | null> => {
		let failure: string | null = null;
		try {
			const res = await fetch("/api/auth/logout", {
				method: "POST",
				headers: { "Content-Type": "application/json", ...csrfHeaders() },
			});
			if (!res.ok) failure = await logoutFailureText(res);
		} catch {
			failure = LOGOUT_UNREACHABLE;
		}
		if (failure !== null) return failure;
		clearHomeCache();
		refetch();
		emitAuthChanged();
		return null;
	}, [refetch]);

	return {
		status: data,
		loading,
		error,
		signedIn: data?.authenticated ?? false,
		email: data?.email ?? null,
		locked: !canAdmin,
		signOut,
		refetch,
	};
}
