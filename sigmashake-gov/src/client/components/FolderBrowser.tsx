import { toneTextStyle } from "./ui/tone";
import { useCallback, useEffect, useRef, useState } from "react";
import { Sheet } from "./ui/sheet";
import { Button } from "./ui/button";
import { ListGroup, ListRowButton } from "./ui/card";
import { csrfHeaders } from "../lib/csrf";
import { after } from "../lib/timers";
import { readJsonAny } from "../lib/utils";

export interface FolderBrowserEntry {
	name: string;
	path: string;
	dir: boolean;
}

interface BrowseDirOk {
	ok: true;
	path: string;
	parent: string;
	home: string;
	entries: FolderBrowserEntry[];
	truncated: boolean;
}

interface BrowseDirErr {
	ok: false;
	reason: string;
	error: string;
}

type BrowseDirResponse = BrowseDirOk | BrowseDirErr;

export interface FolderBrowserProps {
	open: boolean;
	title?: string;
	initialPath?: string;
	onSelect(path: string): void;
	onClose(): void;
}

function reasonMessage(data: BrowseDirErr): string {
	switch (data.reason) {
		case "forbidden":
			return "Permission denied.";
		case "not_found":
			return "That path doesn't exist.";
		case "not_dir":
			return "That path is not a directory.";
		case "invalid_path":
			return "Enter an absolute path.";
		default:
			return data.error || "Could not list that directory.";
	}
}

function DirGlyph() {
	return (
		<svg
			viewBox="0 0 16 16"
			width="14"
			height="14"
			fill="none"
			stroke="currentColor"
			strokeWidth="1.3"
			strokeLinecap="round"
			strokeLinejoin="round"
			aria-hidden="true"
			style={{ flex: "0 0 auto", color: "var(--ds-text-muted)" }}
		>
			<path d="M1.5 3.5h4l1.2 1.6h7.3v7.4a1 1 0 0 1-1 1h-10.5a1 1 0 0 1-1-1v-9z" />
		</svg>
	);
}

export async function requestBrowse(
	target: string,
	showHidden: boolean,
): Promise<BrowseDirResponse> {
	const qs = new URLSearchParams();
	if (target) qs.set("path", target);
	qs.set("files", "0");
	qs.set("hidden", showHidden ? "1" : "0");
	const res = await fetch(`/api/json/browse-dir?${qs.toString()}`, {
		headers: { ...csrfHeaders() },
	});
	return readJsonAny<BrowseDirResponse>(res);
}

function PathForm({
	pathInput,
	setPathInput,
	pathInputRef,
	loading,
	canGoUp,
	onSubmit,
	onUp,
}: {
	pathInput: string;
	setPathInput: (v: string) => void;
	pathInputRef: React.RefObject<HTMLInputElement | null>;
	loading: boolean;
	canGoUp: boolean;
	onSubmit: (e: React.FormEvent) => void;
	onUp: () => void;
}) {
	return (
		<form onSubmit={onSubmit} className="flex items-center gap-2 mb-3">
			<input
				ref={pathInputRef}
				value={pathInput}
				onChange={(e) => setPathInput(e.target.value)}
				disabled={loading}
				spellCheck={false}
				aria-label="Current path"
				placeholder="Type an absolute path and press Enter"
				className="flex-1 h-9 px-3 rounded-md text-(length:--text-xs) font-mono"
				style={{
					background: "var(--ds-bg-subtle)",
					border: "1px solid var(--ds-border-subtle)",
					color: "var(--ds-text-primary)",
					outline: "none",
				}}
			/>
			<Button
				type="button"
				variant="secondary"
				size="sm"
				disabled={!canGoUp || loading}
				onClick={onUp}
				title="Go to the parent directory."
			>
				Up
			</Button>
		</form>
	);
}

function EntryList({
	entries,
	loading,
	onOpen,
}: {
	entries: FolderBrowserEntry[];
	loading: boolean;
	onOpen: (path: string) => void;
}) {
	return (
		<ListGroup
			as="ul"
			className="m-0 max-h-[340px] list-none overflow-y-auto p-0"
			aria-label="Directory entries"
		>
			{entries.length === 0 && (
				<li className="text-(length:--text-xs) font-mono text-[var(--ds-text-muted)] px-3 py-3">
					Empty directory.
				</li>
			)}
			{entries.map((entry) => (
				<li
					key={entry.path}
					className="border-b border-[var(--ds-line-faint)] last:border-b-0"
				>
					<ListRowButton disabled={loading} onClick={() => onOpen(entry.path)}>
						<DirGlyph />
						<span className="text-(length:--text-xs) font-mono truncate">
							{entry.name}
						</span>
					</ListRowButton>
				</li>
			))}
		</ListGroup>
	);
}

function Listing({
	loading,
	error,
	entries,
	onOpen,
}: {
	loading: boolean;
	error: string | null;
	entries: FolderBrowserEntry[];
	onOpen: (path: string) => void;
}) {
	return (
		<>
			{loading && (
				<p className="text-(length:--text-xs) font-mono text-[var(--ds-text-muted)] px-1 py-2">
					Loading…
				</p>
			)}
			{error && !loading && (
				<p
					className="text-(length:--text-xs) font-mono px-1 py-2"
					style={toneTextStyle("var(--ds-decision-block)")}
				>
					{error}
				</p>
			)}
			{!loading && !error && (
				<EntryList entries={entries} loading={loading} onOpen={onOpen} />
			)}
		</>
	);
}

function useDirectoryListing(initial: string) {
	const [path, setPath] = useState(initial);
	const [pathInput, setPathInput] = useState(initial);
	const [parent, setParent] = useState("");
	const [entries, setEntries] = useState<FolderBrowserEntry[]>([]);
	const [truncated, setTruncated] = useState(false);
	const [loading, setLoading] = useState(false);
	const [error, setError] = useState<string | null>(null);
	const requestIdRef = useRef(0);

	const load = useCallback(async (target: string, showHidden: boolean) => {
		const requestId = ++requestIdRef.current;
		setLoading(true);
		setError(null);
		try {
			const data = await requestBrowse(target, showHidden);
			if (requestId !== requestIdRef.current) return;
			if (data.ok) {
				setPath(data.path);
				setPathInput(data.path);
				setParent(data.parent);
				setEntries(data.entries);
				setTruncated(data.truncated);
			} else {
				setError(reasonMessage(data));
			}
		} catch (e) {
			if (requestId !== requestIdRef.current) return;
			setError(e instanceof Error ? e.message : String(e));
		} finally {
			if (requestId === requestIdRef.current) setLoading(false);
		}
	}, []);

	return { path, pathInput, setPathInput, parent, entries, truncated, loading, error, load };
}

export function FolderBrowser({
	open,
	title,
	initialPath,
	onSelect,
	onClose,
}: FolderBrowserProps) {
	const { path, pathInput, setPathInput, parent, entries, truncated, loading, error, load } =
		useDirectoryListing(initialPath ?? "");
	const [hidden, setHidden] = useState(false);
	const pathInputRef = useRef<HTMLInputElement | null>(null);
	const openedRef = useRef(false);

	useEffect(() => {
		if (!open) {
			openedRef.current = false;
			return;
		}
		const target = openedRef.current ? path : (initialPath ?? "");
		openedRef.current = true;
		void load(target, hidden);
		return after(30, () => pathInputRef.current?.focus());
		// eslint-disable-next-line react-hooks/exhaustive-deps
	}, [open, hidden]);

	if (!open) return null;

	function submitPathInput(e: React.FormEvent) {
		e.preventDefault();
		const target = pathInput.trim();
		if (target) void load(target, hidden);
	}

	return (
		<Sheet
			open={open}
			onClose={onClose}
			title={title ?? "Choose a folder"}
			size="md"
			footer={
				<Button
					type="button"
					variant="primary"
					disabled={!path || loading}
					onClick={() => onSelect(path)}
				>
					Select this folder
				</Button>
			}
		>
			<PathForm
				pathInput={pathInput}
				setPathInput={setPathInput}
				pathInputRef={pathInputRef}
				loading={loading}
				canGoUp={!!parent}
				onSubmit={submitPathInput}
				onUp={() => void load(parent, hidden)}
			/>

			<label className="flex items-center gap-2 mb-2 text-[11px] font-mono text-[var(--ds-text-muted)] cursor-pointer">
				<input
					type="checkbox"
					checked={hidden}
					onChange={(e) => setHidden(e.target.checked)}
				/>
				Show hidden
			</label>

			<Listing
				loading={loading}
				error={error}
				entries={entries}
				onOpen={(p) => void load(p, hidden)}
			/>
			{truncated && (
				<p className="text-[11px] font-mono text-[var(--ds-text-muted)] mt-2 px-1">
					Showing first 2000 entries.
				</p>
			)}
		</Sheet>
	);
}
