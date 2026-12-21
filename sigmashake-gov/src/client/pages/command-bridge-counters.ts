export interface Stats {
	allow: number;
	block: number;
	force: number;
	ask: number;
	log: number;
	shadow: number;
	pending: number;
}

export interface LiveCounters {
	allow: number;
	block: number;
	ask: number;
	log: number;
	force: number;
	shadow: number;
	total: number;
}

const DECISION_KEYS = ["allow", "block", "ask", "log", "force", "shadow"] as const;

function dbCounters(stats: Stats | null): LiveCounters {
	const c: LiveCounters = {
		allow: 0,
		block: 0,
		ask: 0,
		log: 0,
		force: 0,
		shadow: 0,
		total: 0,
	};
	for (const key of DECISION_KEYS) c[key] = stats?.[key] ?? 0;
	c.total = DECISION_KEYS.reduce((sum, key) => sum + c[key], 0);
	return c;
}

export function computeLiveCounters(
	stats: Stats | null,
	burst: { counters: LiveCounters } | null,
): LiveCounters {
	const db = dbCounters(stats);

	const burstTotal = burst?.counters.total ?? 0;
	if (burst && burstTotal > 0 && burstTotal >= db.total) {
		return { ...burst.counters };
	}
	return db;
}

export function countersHydrated(
	stats: Stats | null,
	burst: { counters: LiveCounters } | null,
): boolean {
	if (stats !== null) return true;
	return (burst?.counters.total ?? 0) > 0;
}

export interface SetupStatusDbSlice {
	audit_rows?: number;
	audit_max_rows?: number;
}

export function auditLogAtCap(db: SetupStatusDbSlice | null | undefined): boolean {
	const rows = db?.audit_rows;
	const maxRows = db?.audit_max_rows;
	return (
		typeof rows === "number" &&
		typeof maxRows === "number" &&
		maxRows > 0 &&
		rows >= maxRows
	);
}
