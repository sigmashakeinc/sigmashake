import { useEffect, useMemo, useRef, useState } from "react";
import {
	ACTION_ITEMS,
	navigate,
	NAV_ITEMS,
	type PaletteItem,
	rankItem,
	visiblePaletteItems,
} from "../lib/commands";
import { csrfToken } from "../lib/csrf";
import { executeAction, isActionId } from "../lib/voice-actions";

interface RuleRow {
	id: string;
	message?: string;
	decision?: string;
	enabled?: boolean;
}

interface CommandPaletteProps {
	items?: readonly PaletteItem[];
	interactive?: boolean;
}

type SetBool = (v: boolean | ((prev: boolean) => boolean)) => void;

interface RunDetail {
	id?: string;
	slots?: Record<string, unknown>;
}

function openQueryOf(e: Event): string {
	return (e as CustomEvent<{ query?: string }>).detail?.query ?? "";
}

function runIdOf(ce: CustomEvent<RunDetail>): string | undefined {
	return ce.detail?.id;
}

function isPaletteHotkey(e: KeyboardEvent): boolean {
	return (e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k";
}

function onKey(e: KeyboardEvent, interactive: boolean, setOpen: SetBool) {
	if (!interactive) return;
	if (isPaletteHotkey(e)) {
		e.preventDefault();
		setOpen((v) => !v);
	}
}

function onOpen(
	e: Event,
	interactive: boolean,
	setOpen: SetBool,
	setQuery: (q: string) => void,
) {
	if (!interactive) return;
	setQuery(openQueryOf(e));
	setOpen(true);
}

function onRun(e: Event) {
	const ce = e as CustomEvent<RunDetail>;
	const id = runIdOf(ce);
	if (!id) return;
	if (isActionId(id)) {
		void executeAction(id, ce.detail?.slots ?? {});
		return;
	}
	const all = visiblePaletteItems([...NAV_ITEMS, ...ACTION_ITEMS]);
	const hit = all.find((x) => x.id === id);
	hit?.run();
}

function usePaletteEvents(
	live: boolean,
	setOpen: SetBool,
	setQuery: (q: string) => void,
) {
	useEffect(() => {
		const onKeyPress = (e: KeyboardEvent) => onKey(e, live, setOpen);
		const onOpenPalette = (e: Event) => onOpen(e, live, setOpen, setQuery);
		window.addEventListener("keydown", onKeyPress);
		window.addEventListener("sigmashake:open-palette", onOpenPalette);
		window.addEventListener("sigmashake:run-command", onRun as EventListener);
		return () => {
			window.removeEventListener("keydown", onKeyPress);
			window.removeEventListener("sigmashake:open-palette", onOpenPalette);
			window.removeEventListener(
				"sigmashake:run-command",
				onRun as EventListener,
			);
		};
	}, [live]);
}

function useRuleRows(interactive: boolean, open: boolean) {
	const [rules, setRules] = useState<RuleRow[]>([]);
	useEffect(() => {
		if (!interactive || !open || rules.length > 0) return;
		const tok = csrfToken();
		fetch("/api/json/rules", {
			headers: tok ? { "X-SigmaShake-Token": tok } : {},
			credentials: "same-origin",
		})
			.then((r) => (r.ok ? r.json() : []))
			.then((rows) => {
				if (Array.isArray(rows)) setRules(rows as RuleRow[]);
			})
			.catch(() => {});
	}, [interactive, open, rules.length]);
	return rules;
}

function toRuleItems(rules: RuleRow[]): PaletteItem[] {
	return rules.slice(0, 200).map((r) => ({
		id: `rule:${r.id}`,
		label: r.id,
		hint: r.message ? r.message.slice(0, 72) : (r.decision ?? "rule"),
		group: "Rules",
		keywords: `${r.decision ?? ""} ${r.enabled ? "enabled" : "disabled"}`,
		run: () => navigate(`/rules?focus=${encodeURIComponent(r.id)}`),
	}));
}

function rankItems(allItems: PaletteItem[], query: string): PaletteItem[] {
	const q = query.trim();
	const ranked = allItems
		.map((it) => ({ it, s: rankItem(q, it) }))
		.filter((r) => r.s >= 0)
		.sort((a, b) => b.s - a.s);
	return ranked.slice(0, 80).map((r) => r.it);
}

interface ItemGroup {
	group: string;
	items: PaletteItem[];
}

function groupItems(filtered: PaletteItem[], query: string): ItemGroup[] {
	if (query.trim()) return [{ group: "Matches", items: filtered }];
	const order = ["Pages", "Actions", "External", "Rules"];
	const map = new Map<string, PaletteItem[]>();
	for (const it of filtered) {
		const arr = map.get(it.group) ?? [];
		arr.push(it);
		map.set(it.group, arr);
	}
	return order
		.filter((g) => map.has(g))
		.map((g) => ({ group: g, items: map.get(g) ?? [] }));
}

type ActiveStep = (a: number) => number;

function navStep(key: string, count: number): ActiveStep | null {
	switch (key) {
		case "ArrowDown":
			return (a) => Math.min(a + 1, count - 1);
		case "ArrowUp":
			return (a) => Math.max(a - 1, 0);
		case "Home":
			return () => 0;
		case "End":
			return () => Math.max(count - 1, 0);
		case "PageDown":
			return (a) => Math.min(a + 8, count - 1);
		case "PageUp":
			return (a) => Math.max(a - 8, 0);
		default:
			return null;
	}
}

interface InputKeyCtx {
	count: number;
	choose: () => void;
	close: () => void;
	setActive: (step: ActiveStep) => void;
}

function handleInputKey(e: React.KeyboardEvent<HTMLInputElement>, ctx: InputKeyCtx) {
	if (e.key === "Escape") {
		ctx.close();
		return;
	}
	if (e.key === "Enter") {
		e.preventDefault();
		ctx.choose();
		return;
	}
	const step = navStep(e.key, ctx.count);
	if (step || e.key === "Tab") e.preventDefault();
	if (step) ctx.setActive(step);
}

interface PaletteOptionProps {
	item: PaletteItem;
	index: number;
	isActive: boolean;
	activeRef: React.MutableRefObject<HTMLDivElement | null>;
	onHover: (index: number) => void;
	onChoose: (it: PaletteItem) => void;
}

function PaletteOption({
	item: it,
	index,
	isActive,
	activeRef,
	onHover,
	onChoose,
}: PaletteOptionProps) {
	return (
		<div
			id={`cmdk-opt-${it.id}`}
			ref={isActive ? activeRef : null}
			role="option"
			aria-selected={isActive}
			tabIndex={-1}
			className="ss-menu-item"
			onMouseEnter={() => onHover(index)}
			onMouseDown={(e) => {
				e.preventDefault();
				onChoose(it);
			}}
		>
			<span className="cmdk-item-label">{it.label}</span>
			<span className="cmdk-hint">{it.hint}</span>
		</div>
	);
}

interface PaletteListProps {
	grouped: ItemGroup[];
	active: number;
	activeRef: React.MutableRefObject<HTMLDivElement | null>;
	onHover: (index: number) => void;
	onChoose: (it: PaletteItem) => void;
}

function PaletteGroups({
	grouped,
	active,
	activeRef,
	onHover,
	onChoose,
}: PaletteListProps) {
	let flatIndex = -1;
	return (
		<>
			{grouped.map((g) => (
				<div key={g.group} className="cmdk-group">
					<div className="cmdk-group-label">{g.group}</div>
					<div className="cmdk-group-list">
						{g.items.map((it) => {
							flatIndex += 1;
							return (
								<PaletteOption
									key={it.id}
									item={it}
									index={flatIndex}
									isActive={flatIndex === active}
									activeRef={activeRef}
									onHover={onHover}
									onChoose={onChoose}
								/>
							);
						})}
					</div>
				</div>
			))}
		</>
	);
}

function usePaletteFocus(
	open: boolean,
	active: number,
	query: string,
	setActive: (n: number) => void,
	inputRef: React.RefObject<HTMLInputElement | null>,
	activeRef: React.RefObject<HTMLDivElement | null>,
) {
	useEffect(() => {
		if (!open) return;
		setActive(0);
		const id = requestAnimationFrame(() => inputRef.current?.focus());
		return () => cancelAnimationFrame(id);
	}, [open]);

	// biome-ignore lint/correctness/useExhaustiveDependencies: reset highlight per query
	useEffect(() => setActive(0), [query]);

	// biome-ignore lint/correctness/useExhaustiveDependencies: active drives the scroll target
	useEffect(() => {
		if (!open) return;
		const el = activeRef.current;
		if (!el) return;
		el.scrollIntoView({ block: "nearest", inline: "nearest" });
	}, [active, open]);
}

export function CommandPalette({
	items = NAV_ITEMS,
	interactive = true,
}: CommandPaletteProps) {
	const [open, setOpen] = useState(false);
	const [query, setQuery] = useState("");
	const [active, setActive] = useState(0);
	const inputRef = useRef<HTMLInputElement | null>(null);
	const listRef = useRef<HTMLDivElement | null>(null);
	const activeRef = useRef<HTMLDivElement | null>(null);

	usePaletteEvents(interactive, setOpen, setQuery);

	useEffect(() => {
		if (interactive) return;
		setOpen(false);
		setQuery("");
	}, [interactive]);

	const rules = useRuleRows(interactive, open);
	const ruleItems = useMemo<PaletteItem[]>(() => toRuleItems(rules), [rules]);

	const allItems = useMemo(
		() => [
			...items,
			...visiblePaletteItems(ACTION_ITEMS),
			...ruleItems,
		],
		[items, ruleItems],
	);

	const filtered = useMemo(() => rankItems(allItems, query), [allItems, query]);

	const grouped = useMemo(() => groupItems(filtered, query), [filtered, query]);

	const flatOrder = useMemo(() => grouped.flatMap((g) => g.items), [grouped]);

	usePaletteFocus(open, active, query, setActive, inputRef, activeRef);

	if (!interactive || !open) return null;

	const choose = (it: PaletteItem | undefined) => {
		if (!it) return;
		setOpen(false);
		it.run();
	};

	const onInputKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) =>
		handleInputKey(e, {
			count: flatOrder.length,
			choose: () => choose(flatOrder[active]),
			close: () => setOpen(false),
			setActive,
		});

	return (
		<div
			className="ss-backdrop"
			data-align="top"
			role="dialog"
			aria-modal="true"
			aria-label="Command palette"
			onMouseDown={(e) => {
				if (e.target === e.currentTarget) setOpen(false);
			}}
		>
			<div className="ss-quickswitch">
				<input
					ref={inputRef}
					className="ss-quickswitch-input"
					placeholder="Search pages, actions, rules…"
					value={query}
					aria-label="Search"
					aria-controls="cmdk-listbox"
					aria-activedescendant={
						flatOrder[active] ? `cmdk-opt-${flatOrder[active].id}` : undefined
					}
					onChange={(e) => setQuery(e.target.value)}
					onKeyDown={onInputKeyDown}
				/>
				<div
					ref={listRef}
					id="cmdk-listbox"
					className="ss-quickswitch-list"
					role="listbox"
					aria-label="Results"
				>
					{flatOrder.length === 0 ? (
						<div className="cmdk-empty">No matches</div>
					) : (
						<PaletteGroups
							grouped={grouped}
							active={active}
							activeRef={activeRef}
							onHover={setActive}
							onChoose={choose}
						/>
					)}
				</div>
				<div className="ss-quickswitch-foot">
					<span>↑↓ navigate</span>
					<span>↵ open</span>
					<span>PgUp/PgDn jump</span>
					<span>esc close</span>
				</div>
			</div>
		</div>
	);
}
