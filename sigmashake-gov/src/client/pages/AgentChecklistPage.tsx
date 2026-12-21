import { type CSSProperties, useEffect, useRef, useState } from "react";
import { ClickSpark, CountUp, ElectricBorder } from "../components/bits";
import { Alert } from "../components/ui/alert";
import { Badge, StatusPill } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Card, ListGroup, ListRow } from "../components/ui/card";
import { Eyebrow } from "../components/ui/section-header";
import { Toast as UiToast } from "../components/ui/toast";
import { Toggle } from "../components/ui/toggle";
import { DECISION_COLOR } from "../components/ui/tone";
import {
	CHECKLIST_CATEGORIES,
	CHECKLIST_ITEMS,
	CHECKLIST_PROFILES,
	RECOMMENDED_PRESET_IDS,
	TODO_ITEMS,
	isProfileActive,
	itemsForCategory,
	presetsToRemoveOnDeactivate,
	profilesSubsuming,
} from "../data/agentChecklist";
import type { ChecklistItem, ChecklistProfile, GuardKind } from "../data/agentChecklist";
import { csrfHeaders } from "../lib/csrf";
import { after } from "../lib/timers";
import { readJson } from "../lib/utils";
import { roleLimit, useCan } from "../lib/whoami";

interface InstallResult {
	ok: boolean;
	already_installed?: boolean;
	error?: string;
}

interface InstalledResponse {
	installed: string[];
}

function itemIsChecked(item: ChecklistItem, installedIds: Set<string>): boolean {
	return item.presetIds.every((id) => installedIds.has(id));
}

function allRecommendedInstalled(installedIds: Set<string>): boolean {
	return RECOMMENDED_PRESET_IDS.every((id) => installedIds.has(id));
}

interface ToastState {
	msg: string;
	type: "ok" | "error";
}

function Toast({ toast }: { toast: ToastState }) {
	return (
		<UiToast
			floating={false}
			tone={toast.type === "ok" ? "success" : "error"}
			className="max-w-none"
		>
			{toast.msg}
		</UiToast>
	);
}

function KindBadge({ kind }: { kind: GuardKind }) {
	const label =
		kind === "block" ? "blocks it" : kind === "ask" ? "checks with you" : "read-only";
	const variant = kind === "block" ? "red" : kind === "lockdown" ? "purple" : "gray";
	return <Badge variant={variant}>{label}</Badge>;
}

function rowAccentColor(kind: GuardKind): string {
	if (kind === "block") return DECISION_COLOR.block;
	if (kind === "lockdown") return DECISION_COLOR.log;
	return "transparent";
}

function NotTodoRow({
	item,
	checked,
	busy,
	expanded,
	deferred,
	onToggle,
	onToggleDetails,
}: {
	item: ChecklistItem;
	checked: boolean;
	busy: boolean;
	expanded: boolean;
	deferred: boolean;
	onToggle: (item: ChecklistItem, next: boolean) => void;
	onToggleDetails: (id: string) => void;
}) {
	const canAdmin = useCan("config_admin");
	return (
		<ListRow
			variant="card"
			className={deferred ? "ss-checklist-row--deferred" : undefined}
			style={{
				borderLeft: `3px solid ${rowAccentColor(item.kind)}`,
				background: "var(--ds-bg-surface)",
			}}
		>
			<div className="ss-pack-main" style={{ alignItems: "flex-start" }}>
				<span className="ss-pack-emoji" aria-hidden="true">
					{item.emoji}
				</span>

				<div className="flex-1 min-w-0">
					<div className="flex items-center gap-2 flex-wrap">
						<span className="ss-pack-title">{item.title}</span>
						{checked && (
							<StatusPill tone="ok" title="This guardrail is currently active.">Active</StatusPill>
						)}
						<KindBadge kind={item.kind} />
					</div>

					<p className="ss-pack-desc" style={{ marginTop: 4 }}>
						{item.whyItMatters}
					</p>

					<Button
						type="button"
						variant="ghost"
						size="sm"
						className="mt-1 -ml-2"
						aria-expanded={expanded}
						onClick={() => onToggleDetails(item.id)}
						title={expanded ? "Hide details for this guardrail." : "Show what this guardrail does."}
					>
						{expanded ? "Hide details" : "What this does →"}
					</Button>
				</div>

				<div className="ss-pack-action">
					<Toggle
						size="sm"
						tone="brand"
						checked={checked}
						disabled={busy || !canAdmin}
						title={roleLimit("config_admin")}
						onChange={(next) => onToggle(item, next)}
						label={`Enable: ${item.title}`}
					/>
				</div>
			</div>

			{expanded && (
				<div className="ss-pack-detail">
					<div className="ss-pack-detail__section">
						<span className="ss-pack-detail__label">What it does</span>
						<p className="ss-pack-detail__text">{item.plainDescription}</p>
					</div>
					<div className="ss-pack-detail__section">
						<p className="ss-pack-example">
							<span className="ss-pack-example__label">REAL EXAMPLE</span>
							{item.example}
						</p>
					</div>
					<div className="ss-pack-detail__section">
						<span className="ss-pack-detail__label">Try it</span>
						<p className="ss-pack-detail__text">{item.tryThis}</p>
					</div>
				</div>
			)}
		</ListRow>
	);
}

function TodoRow({ emoji, label, sub }: { emoji: string; label: string; sub: string }) {
	return (
		<ListRow className="items-start py-2.5">
			<span
				className="ss-checklist-todo-emoji"
				aria-hidden="true"
			>
				{emoji}
			</span>
			<div className="min-w-0 flex-1">
				<div
					className="font-semibold"
					style={{ fontSize: "13px", color: "var(--color-fg-0)" }}
				>
					{label}
				</div>
				<div
					style={{ fontSize: "11.5px", color: "var(--color-fg-2)", marginTop: 2, lineHeight: 1.45 }}
				>
					{sub}
				</div>
			</div>
		</ListRow>
	);
}

function profileCardStyle(profile: ChecklistProfile, active: boolean): CSSProperties {
	return {
		borderColor: profileBorderColor(profile, active),
		background: active ? "var(--ds-bg-surface)" : undefined,
	};
}

function profileBorderColor(profile: ChecklistProfile, active: boolean): string | undefined {
	if (active) {
		return "color-mix(in oklab, var(--ds-decision-allow) 40%, var(--ds-border-subtle))";
	}
	return profile.recommended ? "var(--ds-border-strong)" : undefined;
}

function ProfileWhoFor({ whoFor }: { whoFor: string }) {
	return (
		<p
			style={{
				fontSize: "11.5px",
				color: "var(--color-fg-3)",
				lineHeight: 1.5,
				marginBottom: 8,
				padding: "6px 10px",
				borderRadius: "var(--ss-radius-sm)",
				background: "color-mix(in oklab, var(--color-surface-2) 60%, transparent)",
				border: "1px solid var(--color-line-0)",
			}}
		>
			{whoFor}
		</p>
	);
}

interface ProfileCtaProps {
	profile: ChecklistProfile;
	active: boolean;
	subsumedByName?: string | undefined;
	busy: boolean;
	onUse: (profile: ChecklistProfile) => void;
	onDeactivate: (profile: ChecklistProfile) => void;
}

function ProfileCta({ profile, active, subsumedByName, busy, onUse, onDeactivate }: ProfileCtaProps) {
	if (!active) {
		return (
			<span className="inline-block w-full" style={{ marginTop: "auto" }}>
				<ClickSpark sparkColor="var(--color-brand)">
					<Button
						type="button"
						disabled={busy}
						onClick={() => onUse(profile)}
						variant="primary"
						size="sm"
						className="w-full"
						title={`Apply the "${profile.name}" profile.`}
					>
						{busy ? "Setting up…" : "Use this profile"}
					</Button>
				</ClickSpark>
			</span>
		);
	}
	if (subsumedByName) {
		return (
			<Button
				type="button"
				disabled
				variant="secondary"
				size="sm"
				className="w-full mt-auto"
				title={`These guardrails are part of the "${subsumedByName}" profile — turn that one off first to change them.`}
			>
				Included in “{subsumedByName}”
			</Button>
		);
	}
	return (
		<Button
			type="button"
			disabled={busy}
			onClick={() => onDeactivate(profile)}
			variant="secondary"
			size="sm"
			className="w-full mt-auto"
			title={`Turn the "${profile.name}" profile off — removes the guardrails it switched on (any also used by another active profile stay on).`}
		>
			{busy ? "Turning off…" : "Turn this profile off"}
		</Button>
	);
}

function ProfileHeading({ profile }: { profile: ChecklistProfile }) {
	return (
		<>
			<div className="flex items-center gap-2 mb-1">
				<span style={{ fontSize: "var(--text-xl)", lineHeight: 1 }} aria-hidden="true">
					{profile.emoji}
				</span>
				<span
					className="font-semibold"
					style={{ fontSize: "13.5px", color: "var(--color-fg-0)", letterSpacing: "-0.005em" }}
				>
					{profile.name}
				</span>
			</div>

			<p
				style={{ fontSize: "var(--text-xs)", color: "var(--color-fg-2)", marginBottom: 8, lineHeight: 1.4 }}
			>
				{profile.tagline}
			</p>
		</>
	);
}

function ProfileCard({
	profile,
	active,
	subsumedByName,
	busy,
	onUse,
	onDeactivate,
}: {
	profile: ChecklistProfile;
	active: boolean;
	subsumedByName?: string | undefined;
	busy: boolean;
	onUse: (profile: ChecklistProfile) => void;
	onDeactivate: (profile: ChecklistProfile) => void;
}) {
	const [whoOpen, setWhoOpen] = useState(false);

	return (
		<Card
			size="lg"
			className="ss-checklist-profile-card"
			style={profileCardStyle(profile, active)}
		>
			<div className="flex items-center gap-2 flex-wrap mb-2">
				{profile.recommended && !active && (
					<Badge variant="outline">Recommended</Badge>
				)}
				{active && (
					<StatusPill tone="ok" title="All presets in this profile are active.">Active</StatusPill>
				)}
			</div>

			<ProfileHeading profile={profile} />

			<Button
				type="button"
				variant="ghost"
				size="sm"
				className="-ml-2 self-start"
				style={{ marginBottom: whoOpen ? 6 : 8 }}
				aria-expanded={whoOpen} onClick={() => setWhoOpen((o) => !o)}
				title={whoOpen ? "Hide who this profile is for." : "Show who this profile is for."}
			>
				{whoOpen ? "Hide ↑" : "Who's this for? →"}
			</Button>
			{whoOpen && <ProfileWhoFor whoFor={profile.whoFor} />}

			<ProfileCta
				profile={profile}
				active={active}
				subsumedByName={subsumedByName}
				busy={busy}
				onUse={onUse}
				onDeactivate={onDeactivate}
			/>
		</Card>
	);
}

function HubLink() {
	return (
		<a
			href="/hub"
			style={{ fontSize: "13px", color: "var(--color-brand-text)", fontWeight: 500 }}
		>
			Want the full rule library? → Browse the Hub
		</a>
	);
}

function postPresetId(path: string, presetId: string): Promise<Response> {
	return fetch(path, {
		method: "POST",
		headers: {
			"Content-Type": "application/json",
			Accept: "application/json",
			...csrfHeaders(),
		},
		body: JSON.stringify({ id: presetId }),
	});
}

async function installAnswer(res: Response): Promise<boolean> {
	const raw = await res.text();
	const ct = res.headers.get("Content-Type") ?? "";
	if (ct.includes("application/json")) {
		try {
			const data = JSON.parse(raw) as InstallResult;
			return !!data.ok;
		} catch {
		}
	}
	return res.ok;
}

async function installPreset(presetId: string): Promise<boolean> {
	try {
		return await installAnswer(await postPresetId("/api/hub/install", presetId));
	} catch {
		return false;
	}
}

async function uninstallPreset(presetId: string): Promise<boolean> {
	try {
		const res = await postPresetId("/api/hub/uninstall", presetId);
		return res.ok;
	} catch {
		return false;
	}
}

async function runInOrder(
	ids: readonly string[],
	op: (id: string) => Promise<boolean>,
	onDone?: (id: string) => void,
): Promise<boolean> {
	for (const id of ids) {
		const ok = await op(id);
		if (!ok) return false;
		onDone?.(id);
	}
	return true;
}

function withIds(prev: Set<string>, ids: readonly string[], present: boolean): Set<string> {
	const s = new Set(prev);
	for (const id of ids) {
		if (present) s.add(id);
		else s.delete(id);
	}
	return s;
}

function withoutId(prev: Set<string>, id: string): Set<string> {
	return withIds(prev, [id], false);
}

function withId(prev: Set<string>, id: string): Set<string> {
	return new Set([...prev, id]);
}

function rowToggleToast(item: ChecklistItem, next: boolean, ok: boolean): ToastState {
	if (!ok) {
		return {
			msg: `Could not ${next ? "enable" : "disable"} "${item.title}" — check the daemon.`,
			type: "error",
		};
	}
	return { msg: next ? `"${item.title}" enabled` : `"${item.title}" disabled`, type: "ok" };
}

function outcomeToast(ok: boolean, okMsg: string, failMsg: string): ToastState {
	return ok ? { msg: okMsg, type: "ok" } : { msg: failMsg, type: "error" };
}

function blockedDeactivateToast(profile: ChecklistProfile, installedIds: Set<string>): ToastState {
	const blocker = profilesSubsuming(profile, installedIds)[0];
	return {
		msg: blocker
			? `"${profile.name}" is part of the "${blocker.name}" profile — turn that one off first.`
			: `"${profile.name}" is already off.`,
		type: "error",
	};
}

function useToastState() {
	const [toast, setToast] = useState<ToastState | null>(null);
	function showToast(t: ToastState) {
		setToast(t);
		after(5000, () => setToast(null));
	}
	return { toast, showToast };
}

function useInstalledIds() {
	const [installedIds, setInstalledIds] = useState<Set<string>>(new Set());
	const [loaded, setLoaded] = useState(false);

	const mutationGen = useRef(0);

	async function refreshInstalled() {
		const gen = mutationGen.current;
		try {
			const res = await fetch("/api/json/hub/installed");
			const data = await readJson<InstalledResponse>(res);
			if (mutationGen.current !== gen) return;
			setInstalledIds(new Set(data.installed));
		} catch {
		}
	}

	useEffect(() => {
		let cancelled = false;
		const gen = mutationGen.current;
		void fetch("/api/json/hub/installed")
			.then((r) => readJson<InstalledResponse>(r))
			.then((data) => {
				if (cancelled || mutationGen.current !== gen) return;
				setInstalledIds(new Set(data.installed));
			})
			.catch(() => {
			})
			.finally(() => {
				if (!cancelled) setLoaded(true);
			});
		return () => {
			cancelled = true;
		};
	}, []);

	return { installedIds, loaded, setInstalledIds, mutationGen, refreshInstalled };
}

type InstalledState = ReturnType<typeof useInstalledIds>;
type ShowToast = (t: ToastState) => void;

function useRowToggle(inst: InstalledState, showToast: ShowToast) {
	const { setInstalledIds, mutationGen, refreshInstalled } = inst;
	const [rowBusy, setRowBusy] = useState<Set<string>>(new Set());

	async function handleRowToggle(item: ChecklistItem, next: boolean) {
		mutationGen.current++;
		setInstalledIds((prev) => withIds(prev, item.presetIds, next));
		setRowBusy((prev) => withId(prev, item.id));

		const op = next ? installPreset : uninstallPreset;
		const allOk = await runInOrder(item.presetIds, op);

		if (!allOk) {
			mutationGen.current++;
			setInstalledIds((prev) => withIds(prev, item.presetIds, !next));
		}
		showToast(rowToggleToast(item, next, allOk));

		setRowBusy((prev) => withoutId(prev, item.id));
		void refreshInstalled();
	}

	return { rowBusy, handleRowToggle };
}

function useBulkActions(inst: InstalledState, showToast: ShowToast) {
	const { installedIds, setInstalledIds, mutationGen, refreshInstalled } = inst;
	const [profileBusy, setProfileBusy] = useState<Set<string>>(new Set());
	const [recBusy, setRecBusy] = useState(false);

	function installMissing(ids: readonly string[]): Promise<boolean> {
		const missing = ids.filter((id) => !installedIds.has(id));
		return runInOrder(missing, installPreset, (presetId) => {
			mutationGen.current++;
			setInstalledIds((prev) => withId(prev, presetId));
		});
	}

	async function handleRecommended() {
		setRecBusy(true);
		const ok = await installMissing(RECOMMENDED_PRESET_IDS);
		showToast(
			outcomeToast(
				ok,
				"Recommended guardrails are all active.",
				"Some guardrails could not be installed — check the daemon.",
			),
		);
		setRecBusy(false);
		void refreshInstalled();
	}

	async function handleProfile(profile: ChecklistProfile) {
		setProfileBusy((prev) => withId(prev, profile.id));
		const ok = await installMissing(profile.presetIds);
		showToast(
			outcomeToast(
				ok,
				`"${profile.name}" profile active.`,
				`Could not fully apply the "${profile.name}" profile — check the daemon.`,
			),
		);
		setProfileBusy((prev) => withoutId(prev, profile.id));
		void refreshInstalled();
	}

	async function handleProfileDeactivate(profile: ChecklistProfile) {
		const toRemove = presetsToRemoveOnDeactivate(profile, installedIds);
		if (toRemove.length === 0) {
			showToast(blockedDeactivateToast(profile, installedIds));
			return;
		}

		setProfileBusy((prev) => withId(prev, profile.id));
		const ok = await runInOrder(toRemove, uninstallPreset, (presetId) => {
			mutationGen.current++;
			setInstalledIds((prev) => withoutId(prev, presetId));
		});
		showToast(
			outcomeToast(
				ok,
				`"${profile.name}" profile turned off.`,
				`Could not fully turn off the "${profile.name}" profile — check the daemon.`,
			),
		);
		setProfileBusy((prev) => withoutId(prev, profile.id));
		void refreshInstalled();
	}

	return { profileBusy, recBusy, handleRecommended, handleProfile, handleProfileDeactivate };
}

function useExpandedIds() {
	const [expandedIds, setExpandedIds] = useState<Set<string>>(new Set());
	function toggleDetails(id: string) {
		setExpandedIds((prev) => {
			const s = new Set(prev);
			if (s.has(id)) s.delete(id);
			else s.add(id);
			return s;
		});
	}
	return { expandedIds, toggleDetails };
}

interface HeroProps {
	activeItems: number;
	totalItems: number;
	allRecInstalled: boolean;
	recBusy: boolean;
	onRecommended: () => void;
}

function RecommendedControl({ allRecInstalled, recBusy, onRecommended }: Omit<HeroProps, "activeItems" | "totalItems">) {
	const canAdmin = useCan("config_admin");
	if (allRecInstalled) {
		return <StatusPill tone="ok" title="All recommended guardrails are active.">All set</StatusPill>;
	}
	return (
		<span className="inline-block">
			<ClickSpark sparkColor="var(--color-brand)">
				<Button
					type="button"
					disabled={recBusy || !canAdmin}
					onClick={onRecommended}
					variant="primary"
					size="sm"
					title={roleLimit("config_admin", "Install every recommended guardrail for vibecoders in one click.")}
				>
					{recBusy ? "Turning on…" : "Recommended for vibecoders — turn these on"}
				</Button>
			</ClickSpark>
		</span>
	);
}

function ChecklistHero(props: HeroProps) {
	const { activeItems, totalItems } = props;
	return (
		<Card
			size="lg"
			className="p-5 relative overflow-hidden"
		>
			<Eyebrow className="mb-2">AI AGENT CHECKLIST</Eyebrow>
			<h1
				className="font-semibold tracking-tight leading-tight"
				style={{
					color: "var(--color-fg-0)",
					fontSize: "var(--text-lg)",
					letterSpacing: "-0.015em",
					marginBottom: 8,
				}}
			>
				Your AI can do a lot. Here's what it should never do on its own.
			</h1>
			<p style={{ fontSize: "13.5px", color: "var(--color-fg-2)", lineHeight: 1.55, maxWidth: "58ch" }}>
				Your AI is free to code, read, search, and run commands — guardrails only step in
				for the actions that are irreversible, expensive, or genuinely risky.
			</p>

			<div className="flex items-center gap-3 flex-wrap mt-4">
				<Badge
					variant="outline"
					className="gap-2 px-3 py-1"
					title={`${activeItems} of ${totalItems} guardrail items fully active.`}
				>
					<span
						className="font-semibold tabular-nums"
						style={{
							color: activeItems > 0 ? "var(--ds-decision-allow)" : "var(--ds-text-secondary)",
							fontSize: "15px",
							lineHeight: 1,
						}}
					>
						<CountUp to={activeItems} duration={0.6} />
					</span>
					<span style={{ color: "var(--color-fg-3)", fontSize: "11px" }}>
						of {totalItems} guardrails active
					</span>
				</Badge>

				<RecommendedControl
					allRecInstalled={props.allRecInstalled}
					recBusy={props.recBusy}
					onRecommended={props.onRecommended}
				/>
			</div>
		</Card>
	);
}

interface ProfileStripProps {
	installedIds: Set<string>;
	profileBusy: Set<string>;
	onUse: (profile: ChecklistProfile) => void;
	onDeactivate: (profile: ChecklistProfile) => void;
}

function ProfileStripItem({ profile, installedIds, profileBusy, onUse, onDeactivate }: ProfileStripProps & { profile: ChecklistProfile }) {
	const canAdmin = useCan("config_admin");
	const active = isProfileActive(profile, installedIds);
	const subsumedBy = active ? profilesSubsuming(profile, installedIds)[0] : undefined;
	return (
		<ProfileCard
			profile={profile}
			active={active}
			subsumedByName={subsumedBy?.name}
			busy={profileBusy.has(profile.id) || !canAdmin}
			onUse={onUse}
			onDeactivate={onDeactivate}
		/>
	);
}

function ProfileStrip(props: ProfileStripProps) {
	return (
		<section>
			<Eyebrow className="mb-3">QUICK START PROFILES</Eyebrow>
			<div className="ss-checklist-profile-strip">
				{CHECKLIST_PROFILES.map((profile) => (
					<ProfileStripItem key={profile.id} profile={profile} {...props} />
				))}
			</div>
		</section>
	);
}

function TodoSection() {
	return (
		<section>
			<div className="mb-4">
				<h2
					className="font-semibold tracking-tight"
					style={{ fontSize: "var(--text-base)", color: "var(--color-fg-0)", letterSpacing: "-0.01em", marginBottom: 4 }}
				>
					✅ What your AI can do
				</h2>
				<p style={{ fontSize: "var(--text-xs)", color: "var(--color-fg-3)", lineHeight: 1.5 }}>
					Always on. Guardrails only stop the dangerous stuff — your normal flow is never touched.
				</p>
			</div>
			<ListGroup
				style={{ background: "color-mix(in oklab, var(--ds-decision-allow) 4%, var(--ds-bg-surface))" }}
			>
				{TODO_ITEMS.map((item) => (
					<TodoRow key={item.label} emoji={item.emoji} label={item.label} sub={item.sub} />
				))}
			</ListGroup>
		</section>
	);
}

function ReadOnlyNotice() {
	return (
		<ElectricBorder
			color={DECISION_COLOR.log}
			borderRadius={12}
			className="mb-4"
		>
			<Alert tone="info" title="🔒 Read-only lockdown is on">
				Your AI can't change files or run commands at all right now — so the
				"check with me" guardrails below never get a chance to ask. Turn off
				read-only if you want your AI to do work with these checks in place.
			</Alert>
		</ElectricBorder>
	);
}

interface NotTodoProps {
	installedIds: Set<string>;
	rowBusy: Set<string>;
	expandedIds: Set<string>;
	onToggle: (item: ChecklistItem, next: boolean) => void;
	onToggleDetails: (id: string) => void;
}

function CategoryBlock({
	cat,
	deferred,
	...rest
}: NotTodoProps & { cat: (typeof CHECKLIST_CATEGORIES)[number]; deferred: boolean }) {
	const items = itemsForCategory(cat.id);
	if (items.length === 0) return null;
	return (
		<section aria-labelledby={`cat-${cat.id}`}>
			<div className="mb-2">
				<Eyebrow as="h3" id={`cat-${cat.id}`} className="mb-0.5">
					{cat.emoji} {cat.name}
				</Eyebrow>
				<p style={{ fontSize: "11px", color: "var(--color-fg-3)", lineHeight: 1.5 }}>
					{cat.blurb}
				</p>
			</div>
			<div>
				{items.map((item) => (
					<NotTodoRow
						key={item.id}
						item={item}
						checked={itemIsChecked(item, rest.installedIds)}
						busy={rest.rowBusy.has(item.id)}
						expanded={rest.expandedIds.has(item.id)}
						deferred={deferred}
						onToggle={rest.onToggle}
						onToggleDetails={rest.onToggleDetails}
					/>
				))}
			</div>
		</section>
	);
}

function NotTodoSection(props: NotTodoProps & { readOnlyActive: boolean }) {
	const { readOnlyActive, ...rest } = props;
	return (
		<section>
			<div className="mb-4">
				<h2
					className="font-semibold tracking-tight"
					style={{ fontSize: "var(--text-base)", color: "var(--color-fg-0)", letterSpacing: "-0.01em", marginBottom: 4 }}
				>
					🚫 What your AI should never do without asking you
				</h2>
			</div>

			{readOnlyActive && <ReadOnlyNotice />}

			<div className="space-y-6">
				{CHECKLIST_CATEGORIES.map((cat, index) => (
					<CategoryBlock key={cat.id} cat={cat} deferred={index > 0} {...rest} />
				))}
			</div>
		</section>
	);
}

function ChecklistLoading() {
	return (
		<div role="status" aria-busy="true" className="max-w-3xl mx-auto space-y-8">
			<Card size="lg" className="p-5">
				<Eyebrow className="mb-2">AI AGENT CHECKLIST</Eyebrow>
				<p style={{ fontSize: "13.5px", color: "var(--color-fg-2)" }}>
					Loading your guardrails…
				</p>
			</Card>
		</div>
	);
}

export function AgentChecklistPage() {
	const { toast, showToast } = useToastState();
	const inst = useInstalledIds();
	const { installedIds, loaded } = inst;
	const { rowBusy, handleRowToggle } = useRowToggle(inst, showToast);
	const bulk = useBulkActions(inst, showToast);
	const { expandedIds, toggleDetails } = useExpandedIds();

	const totalItems = CHECKLIST_ITEMS.length;
	const activeItems = CHECKLIST_ITEMS.filter((item) =>
		itemIsChecked(item, installedIds),
	).length;
	const allRecInstalled = allRecommendedInstalled(installedIds);
	const readOnlyActive = installedIds.has("read-only");

	if (!loaded) return <ChecklistLoading />;

	return (
		<div className="max-w-3xl mx-auto space-y-8">
			<ChecklistHero
				activeItems={activeItems}
				totalItems={totalItems}
				allRecInstalled={allRecInstalled}
				recBusy={bulk.recBusy}
				onRecommended={() => void bulk.handleRecommended()}
			/>

			{toast && <Toast toast={toast} />}

			<ProfileStrip
				installedIds={installedIds}
				profileBusy={bulk.profileBusy}
				onUse={(p) => void bulk.handleProfile(p)}
				onDeactivate={(p) => void bulk.handleProfileDeactivate(p)}
			/>

			<div className="space-y-8">
				<TodoSection />

				<NotTodoSection
					readOnlyActive={readOnlyActive}
					installedIds={installedIds}
					rowBusy={rowBusy}
					expandedIds={expandedIds}
					onToggle={(i, next) => void handleRowToggle(i, next)}
					onToggleDetails={toggleDetails}
				/>
			</div>

			<div
				style={{
					borderTop: "1px solid var(--color-line-0)",
					paddingTop: 16,
					textAlign: "center",
				}}
			>
				<HubLink />
			</div>
		</div>
	);
}
