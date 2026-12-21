import {
	type ReactNode,
	type RefObject,
	useId,
	useRef,
	useState,
	useSyncExternalStore,
} from "react";
import { BrandLogo } from "../../brand/BrandLogo";
import { useSsgUpdate } from "../../hooks/useSsgUpdate";
import { roleLimit, useRoleDisabled } from "../../lib/whoami";
import {
	DEFAULT_THEME,
	THEME_OPTIONS,
	type ThemeId,
	applyAndStoreTheme,
	currentThemeId,
	isLightTheme,
	nextThemeId,
	subscribeTheme,
} from "../../hooks/useTheme";
import { presenceLabel, presenceShort, type Presence } from "./shell-model";
import { useDismiss } from "./useDismiss";

const PROFILE_GLYPH = "M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM4 20a8 8 0 0 1 16 0";
const UPDATE_GLYPH = "M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4M7 10l5 5 5-5M12 15V3";
const GEAR_GLYPH =
	"M19.4 15a1.7 1.7 0 0 0 .3 1.8l.1.1a2 2 0 1 1-2.8 2.8l-.1-.1a1.7 1.7 0 0 0-1.8-.3 1.7 1.7 0 0 0-1 1.5V21a2 2 0 1 1-4 0v-.1a1.7 1.7 0 0 0-1.1-1.5 1.7 1.7 0 0 0-1.8.3l-.1.1a2 2 0 1 1-2.8-2.8l.1-.1a1.7 1.7 0 0 0 .3-1.8 1.7 1.7 0 0 0-1.5-1H3a2 2 0 1 1 0-4h.1a1.7 1.7 0 0 0 1.5-1.1 1.7 1.7 0 0 0-.3-1.8l-.1-.1a2 2 0 1 1 2.8-2.8l.1.1a1.7 1.7 0 0 0 1.8.3H9a1.7 1.7 0 0 0 1-1.5V3a2 2 0 1 1 4 0v.1a1.7 1.7 0 0 0 1 1.5 1.7 1.7 0 0 0 1.8-.3l.1-.1a2 2 0 1 1 2.8 2.8l-.1.1a1.7 1.7 0 0 0-.3 1.8V9a1.7 1.7 0 0 0 1.5 1H21a2 2 0 1 1 0 4h-.1a1.7 1.7 0 0 0-1.5 1z";
const MOON_GLYPH = "M21 12.8A9 9 0 1 1 11.2 3a7 7 0 0 0 9.8 9.8z";
const SUN_GLYPH =
	"M12 8a4 4 0 1 0 0 8 4 4 0 0 0 0-8zM12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4";

function Glyph({ d }: { d: string }) {
	return (
		<svg className="ss-icon" viewBox="0 0 24 24" aria-hidden="true">
			<path d={d} />
		</svg>
	);
}

type UpdateInfo = Pick<
	ReturnType<typeof useSsgUpdate>,
	"updateAvailable" | "latestVersion" | "checking" | "checkNow" | "storeManaged"
>;

function serverTheme(): ThemeId {
	return DEFAULT_THEME;
}

function themeLabel(id: ThemeId): string {
	return THEME_OPTIONS.find((o) => o.value === id)?.label ?? id;
}

function availableVersion(
	version: string | undefined,
	update: UpdateInfo,
): string | undefined {
	if (!version || !update.updateAvailable) return undefined;
	return update.latestVersion || undefined;
}

function statusTexts(
	presence: Presence,
	version: string | undefined,
): { status: string; fullStatus: string } {
	const suffix = version ? ` · v${version}` : "";
	const fullSuffix = version ? `, version ${version}` : "";
	return {
		status: `${presenceShort(presence)}${suffix}`,
		fullStatus: `${presenceLabel(presence)}${fullSuffix}`,
	};
}

function PresenceBlock({
	presence,
	version,
	newVersion,
}: {
	presence: Presence;
	version: string | undefined;
	newVersion: string | undefined;
}) {
	const { status, fullStatus } = statusTexts(presence, version);
	const title = newVersion
		? `${fullStatus}. v${newVersion} is available`
		: fullStatus;
	return (
		<>
			<div className="ss-avatar" data-tone="1">
				<BrandLogo size={32} decorative={false} />
				<span className={`ss-presence ss-presence--${presence}`} data-state={presence} />
			</div>
			<div className="ss-userpanel-text">
				<span className="ss-userpanel-name">SigmaShake</span>
				<span
					className="ss-userpanel-status"
					role="status"
					data-presence={presence}
					aria-label={fullStatus}
					title={title}
				>
					{status}
				</span>
			</div>
		</>
	);
}

function ThemeSwitch() {
	const theme = useSyncExternalStore(subscribeTheme, currentThemeId, serverTheme);
	const next = nextThemeId(theme);
	return (
		<button
			type="button"
			className="ss-iconbtn"
			aria-label={`Theme: ${themeLabel(theme)}`}
			title={`Switch to the ${themeLabel(next)} theme`}
			onClick={() => applyAndStoreTheme(next)}
		>
			<Glyph d={isLightTheme(theme) ? SUN_GLYPH : MOON_GLYPH} />
		</button>
	);
}

function UpdateButton({ update }: { update: UpdateInfo }) {
	const { updateAvailable, latestVersion, checking, checkNow } = update;
	const locked = useRoleDisabled("config_admin", checking);
	return (
		<button
			type="button"
			className="ss-menu-item"
			disabled={locked}
			aria-label={
				updateAvailable
					? "Update available. Check for SSG updates"
					: "Check for SSG updates"
			}
			title={roleLimit(
				"config_admin",
				updateAvailable && latestVersion
					? `ssg v${latestVersion} is available. Check for updates`
					: "Re-check npm for a newer version of SSG",
			)}
			onClick={() => void checkNow()}
		>
			<span>{updateAvailable ? "Update available" : "Check for updates"}</span>
			<Glyph d={UPDATE_GLYPH} />
		</button>
	);
}

function ToolLinks({ update }: { update: UpdateInfo }) {
	const { storeManaged } = update;
	return (
		<div className="ss-userpanel-links">
			<a className="ss-menu-item" href="/profile">
				<span>Profile</span>
				<Glyph d={PROFILE_GLYPH} />
			</a>
			{!storeManaged && (
				<UpdateButton update={update} />
			)}
		</div>
	);
}

function SettingsMenu({
	rootRef,
	showTools,
	menu,
	update,
}: {
	rootRef: RefObject<HTMLElement | null>;
	showTools: boolean;
	menu: ReactNode;
	update: UpdateInfo;
}) {
	const [menuOpen, setMenuOpen] = useState(false);
	const menuId = useId();
	const gearRef = useRef<HTMLButtonElement | null>(null);

	useDismiss(menuOpen, setMenuOpen, rootRef, gearRef);

	const needsAttention = update.updateAvailable && showTools;
	return (
		<>
			<button
				ref={gearRef}
				type="button"
				className="ss-iconbtn"
				aria-label="Display settings"
				aria-expanded={menuOpen}
				aria-controls={menuId}
				title="Display settings"
				{...(needsAttention ? { "data-alert": "" } : {})}
				onClick={() => setMenuOpen((open) => !open)}
			>
				<Glyph d={GEAR_GLYPH} />
			</button>
			{menuOpen && (
				<div
					id={menuId}
					className="ss-menu ss-userpanel-menu"
					role="group"
					aria-label="Display settings"
				>
					{showTools && (
						<ToolLinks update={update} />
					)}
					{menu}
				</div>
			)}
		</>
	);
}

export function UserPanel({
	presence,
	showTools,
	menu,
}: {
	presence: Presence;
	showTools: boolean;
	menu?: ReactNode;
}) {
	const update = useSsgUpdate();
	const rootRef = useRef<HTMLDivElement | null>(null);
	const version = update.runningVersion || undefined;
	const hasMenu = menu !== undefined || showTools;
	return (
		<div className="ss-userpanel" data-testid="user-panel" ref={rootRef}>
			<PresenceBlock
				presence={presence}
				version={version}
				newVersion={availableVersion(version, update)}
			/>
			<ThemeSwitch />
			{hasMenu && (
				<SettingsMenu
					rootRef={rootRef}
					showTools={showTools}
					menu={menu}
					update={update}
				/>
			)}
		</div>
	);
}
