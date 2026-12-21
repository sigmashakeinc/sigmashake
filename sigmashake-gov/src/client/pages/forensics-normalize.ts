export interface ForensicsRemoteIP {
	ip: string;
	port: number;
	firstSeen: number;
	lastSeen: number;
}

export interface ForensicsDomain {
	name: string;
	unverified: true;
}

export interface ForensicsFile {
	path: string;
	change: "modified" | "created" | "deleted";
	hash: string;
	at: number;
}

export interface ForensicsProcess {
	pid: number;
	startTime: number;
	ppid: number;
	name: string;
	cmdLabel: string;
	cpuPct: number;
	rssBytes: number;
	remoteIPs: ForensicsRemoteIP[];
	domains?: ForensicsDomain[];
	files: ForensicsFile[];
}

export interface ForensicsFileChange {
	pid: number;
	startTime: number;
	path: string;
	change: "modified" | "created" | "deleted";
	hash: string;
	at: number;
}

export interface ForensicsPayload {
	at: number;
	rdnsEnabled: boolean;
	processes: ForensicsProcess[];
	fileChanges: ForensicsFileChange[];
	netCandidateConns?: number;
	netResolvedConns?: number;
	netCorrelationDegraded?: boolean;
	netCorrelationNote?: string;
}

export type RawForensicsProcess = Omit<
	ForensicsProcess,
	"remoteIPs" | "files" | "domains"
> & {
	remoteIPs: ForensicsRemoteIP[] | null | undefined;
	files: ForensicsFile[] | null | undefined;
	domains?: ForensicsDomain[] | null;
};

export type RawForensicsPayload = Omit<
	ForensicsPayload,
	"processes" | "fileChanges"
> & {
	processes: RawForensicsProcess[] | null | undefined;
	fileChanges: ForensicsFileChange[] | null | undefined;
};

function normalizeProcess(p: RawForensicsProcess): ForensicsProcess {
	const { domains, ...rest } = p;
	return {
		...rest,
		remoteIPs: p.remoteIPs ?? [],
		files: p.files ?? [],
		...(domains != null ? { domains } : {}),
	};
}

export function normalizeForensicsPayload(
	raw: RawForensicsPayload,
): ForensicsPayload {
	return {
		...raw,
		processes: (raw.processes ?? []).map(normalizeProcess),
		fileChanges: raw.fileChanges ?? [],
	};
}
