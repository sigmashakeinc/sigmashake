import type { NavItem, NavSection } from "../../lib/nav-sections";
import { activeItem } from "./shell-model";

export type RailId = string;

export interface RailGroup {
	id: RailId;
	label: string;
	glyph: string;
}

export const RAIL_GROUPS: readonly RailGroup[] = [
	{ id: "home", label: "Home", glyph: "home" },
	{ id: "terminal", label: "Terminal", glyph: "terminal" },
	{ id: "rules", label: "Rules", glyph: "rules" },
	{ id: "activity", label: "Activity", glyph: "activity" },
	{ id: "tools", label: "Tools", glyph: "tools" },
	{ id: "settings", label: "Settings", glyph: "settings" },
];

const SECTION_RAIL: Readonly<Record<string, RailId>> = {
	Overview: "home",
	Start: "home",
	Rules: "rules",
	Activity: "activity",
	Tools: "tools",
	Settings: "settings",
};

export const ROUTE_RAIL: Readonly<Record<string, RailId>> = {
	"/": "home",
	"/bridge": "home",
	"/mono": "home",
	"/graph": "home",
	"/sessions": "home",
	"/notifications": "home",
	"/agents": "home",
	"/terminal": "terminal",
	"/rules": "rules",
	"/checklist": "rules",
	"/config-guard": "rules",
	"/memory-guard": "rules",
	"/hub": "rules",
	"/hub/connect": "rules",
	"/hub/publish": "rules",
	"/approvals": "rules",
	"/network": "rules",
	"/firewall": "rules",
	"/sandbox": "rules",
	"/allowlist": "rules",
	"/guardrails": "rules",
	"/spending-limits": "rules",
	"/tokenomics": "rules",
	"/resource-limits": "rules",
	"/audit": "activity",
	"/changelog": "activity",
	"/monitor": "activity",
	"/observability": "activity",
	"/strike": "activity",
	"/anomalies": "activity",
	"/secrets": "activity",
	"/plugins": "tools",
	"/publish-plugin": "tools",
	"/setup": "settings",
	"/persistence": "settings",
	"/backup": "settings",
	"/debug": "tools",
	"/profile": "settings",
	"/support": "tools",
	"/try": "tools",
};

const PREFIX_RAIL: ReadonlyArray<readonly [string, RailId]> = [
	["/sessions/", "home"],
	["/hub/", "rules"],
	["/plugins/", "tools"],
	["/apps/", "tools"],
];

export const RAIL_SUBSECTIONS: Readonly<
	Record<RailId, ReadonlyArray<{ title: string; paths: readonly string[] }>>
> = {
	rules: [
		{
			title: "Policy",
			paths: ["/rules", "/checklist", "/guardrails", "/hub", "/approvals"],
		},
		{
			title: "Guards",
			paths: [
				"/config-guard",
				"/memory-guard",
				"/sandbox",
				"/firewall",
				"/network",
				"/allowlist",
			],
		},
		{
			title: "Limits",
			paths: ["/spending-limits", "/tokenomics", "/resource-limits"],
		},
	],
};

function knownRailForPath(pathname: string): RailId | null {
	const exact = ROUTE_RAIL[pathname];
	if (exact) return exact;
	for (const [prefix, id] of PREFIX_RAIL) {
		if (pathname.startsWith(prefix)) return id;
	}
	return null;
}

export function railForPath(pathname: string): RailId {
	return knownRailForPath(pathname) ?? "home";
}

function slug(title: string): string {
	return title.toLowerCase().replace(/[^a-z0-9]+/g, "-");
}

export function railOfItem(sectionTitle: string, path: string): RailId {
	const exact = ROUTE_RAIL[path];
	if (exact) return exact;
	return SECTION_RAIL[sectionTitle] ?? slug(sectionTitle);
}

export function subsectionForPath(pathname: string): string | null {
	const subs = RAIL_SUBSECTIONS[railForPath(pathname)];
	if (!subs) return null;
	for (const sub of subs) {
		if (sub.paths.some((p) => pathname === p || pathname.startsWith(`${p}/`))) {
			return sub.title;
		}
	}
	return null;
}

export interface RailArea extends NavSection {
	id: RailId;
	glyph: string;
	href: string;
	groups: NavSection[];
}

interface RailBuckets {
	byId: Map<RailId, NavItem[]>;
	extra: Map<RailId, string>;
}

function bucketByRail(sections: readonly NavSection[]): RailBuckets {
	const byId = new Map<RailId, NavItem[]>();
	const extra = new Map<RailId, string>();
	const isKnown = (id: RailId) => RAIL_GROUPS.some((g) => g.id === id);
	for (const sec of sections) {
		for (const item of sec.items) {
			const id = railOfItem(sec.title, item.path);
			byId.set(id, [...(byId.get(id) ?? []), item]);
			if (!isKnown(id) && !extra.has(id)) extra.set(id, sec.title);
		}
	}
	return { byId, extra };
}

function groupsOfArea(group: RailGroup, items: NavItem[]): NavSection[] {
	const subs = RAIL_SUBSECTIONS[group.id];
	if (!subs) return [{ title: group.label, items }];
	const secs = subs
		.map((sub) => ({
			title: sub.title,
			items: items.filter((it) => sub.paths.includes(it.path)),
		}))
		.filter((s) => s.items.length > 0);
	const used = new Set<NavItem>(secs.flatMap((s) => s.items));
	const rest = items.filter((it) => !used.has(it));
	return rest.length > 0 ? [...secs, { title: "More", items: rest }] : secs;
}

export function buildAreas(sections: readonly NavSection[]): RailArea[] {
	const { byId, extra } = bucketByRail(sections);
	const known: RailGroup[] = [
		...RAIL_GROUPS,
		...[...extra].map(([id, label]) => ({ id, label, glyph: "plugins" })),
	];
	return known.flatMap((group) => {
		const items = byId.get(group.id);
		if (!items || items.length === 0) return [];
		const groups = groupsOfArea(group, items);
		const ordered = groups.flatMap((g) => g.items);
		const first =
			ordered.find((it) => ROUTE_RAIL[it.path] !== undefined) ?? ordered[0];
		return [
			{
				id: group.id,
				title: group.label,
				glyph: group.glyph,
				href: first?.path ?? "/",
				items: ordered,
				groups,
			},
		];
	});
}

export function headerTopic(
	sections: readonly NavSection[],
	pathname: string,
): string {
	const areas = buildAreas(sections);
	const label = areas[activeAreaIndex(areas, pathname)]?.title ?? "";
	const sub = subsectionForPath(pathname);
	return sub && label ? `${label} · ${sub}` : label;
}

export function activeAreaIndex(
	areas: readonly RailArea[],
	pathname: string,
): number {
	const current = activeItem(areas, pathname);
	if (current) return current.sectionIndex;
	const id = knownRailForPath(pathname);
	return id === null ? -1 : areas.findIndex((a) => a.id === id);
}

export function visibleAreaIndex(
	areas: readonly RailArea[],
	pathname: string,
): number {
	return Math.max(0, activeAreaIndex(areas, pathname));
}
