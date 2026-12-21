import {
  Fragment,
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type ComponentType,
  type RefObject,
} from "react";
import type { ClaudeLoginLaunch } from "./claudeAccountsClient";
import type { DesktopHostKind } from "./desktopHost";
import { validateConfig } from "./config";
import type { TerminalConfig } from "./keymap/types";
import { InferencePanel } from "./InferencePanel";
import { KeybindingSetupWizard } from "./KeybindingSetupWizard";
import { AdvancedPage } from "./settings/AdvancedPage";
import { AgentsPage } from "./settings/AgentsPage";
import { AppearancePage } from "./settings/AppearancePage";
import { GovernancePage } from "./settings/GovernancePage";
import { KeybindingsPage } from "./settings/KeybindingsPage";
import { PushRunPage } from "./settings/PushRunPage";
import {
  escapeTarget,
  initialMobileView,
  isNarrowViewport,
  type MobileView,
} from "./settings/mobileView";
import { syncRangeFill } from "./settings/rangeFill";
import {
  focusableIn,
  handleNavKey,
  handleOverlayKey,
  returnFocus,
} from "./settings/overlayKeys";
import {
  DEFAULT_SETTINGS_CATEGORY,
  SETTINGS_GROUPS,
  settingsCategoryLabel,
  type SettingsCategoryId,
} from "./settings/settingsModel";
import type { SimpleChange } from "./settings/types";
import "./settings/settings.css";

export type { SettingsCategoryId } from "./settings/settingsModel";

const STATIC_PAGES: Partial<Record<SettingsCategoryId, ComponentType>> = {
  pushRun: PushRunPage,
  governance: GovernancePage,
};

interface Props {
  config: TerminalConfig;
  onChange: (cfg: TerminalConfig) => void;
  onClose: () => void;
  desktopHost: DesktopHostKind | null;
  desktopHostTranslucent: boolean;
  initialTab?: SettingsCategoryId;
  onClaudeSignIn?: (login: ClaudeLoginLaunch) => void;
  onShowGettingStarted?: () => void;
  onWizardCompleted?: () => void;
  onWizardDismissed?: () => void;
}

function useOverlayFocus(navRef: RefObject<HTMLElement | null>): void {
  useEffect(() => {
    const opener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    navRef.current?.querySelector<HTMLElement>('[aria-current="page"]')?.focus();
    return () => {
      returnFocus(opener, document.querySelector<HTMLElement>(".ghostmux-page"));
    };
  }, [navRef]);
}

function useMobileViewFocus(
  mobileView: MobileView,
  backRef: RefObject<HTMLButtonElement | null>,
  navRef: RefObject<HTMLElement | null>,
): void {
  useEffect(() => {
    if (!isNarrowViewport()) return;
    if (mobileView === "page") backRef.current?.focus();
    else navRef.current?.querySelector<HTMLElement>('[aria-current="page"]')?.focus();
  }, [mobileView, backRef, navRef]);
}

export function TerminalSettings({
  config,
  onChange,
  onClose,
  desktopHost,
  desktopHostTranslucent,
  initialTab,
  onClaudeSignIn,
  onShowGettingStarted,
  onWizardCompleted,
  onWizardDismissed,
}: Props) {
  const [category, setCategory] = useState<SettingsCategoryId>(
    initialTab ?? DEFAULT_SETTINGS_CATEGORY,
  );
  const [mobileView, setMobileView] = useState<MobileView>(() =>
    initialMobileView(initialTab !== undefined),
  );
  const [wizardOpen, setWizardOpen] = useState(false);
  const backRef = useRef<HTMLButtonElement>(null);
  const rootRef = useRef<HTMLDivElement>(null);
  const navRef = useRef<HTMLElement>(null);
  const contentRef = useRef<HTMLDivElement>(null);
  const titleId = useId();

  useOverlayFocus(navRef);
  useMobileViewFocus(mobileView, backRef, navRef);

  useLayoutEffect(() => {
    syncRangeFill(contentRef.current);
  }, [config, category, mobileView]);

  useEffect(() => {
    contentRef.current?.scrollTo?.({ top: 0 });
  }, [category]);

  const handleSimpleChange = useCallback(
    <K extends keyof TerminalConfig>(key: K, value: TerminalConfig[K]) => {
      const updated: TerminalConfig = { ...config, [key]: value };
      if (validateConfig(updated as unknown).length === 0) onChange(updated);
    },
    [config, onChange],
  );

  const handleKeyDown = (e: React.KeyboardEvent<HTMLDivElement>) => {
    const root = rootRef.current;
    if (root === null) return;
    const goBack = escapeTarget(mobileView, isNarrowViewport()) === "back";
    handleOverlayKey(
      e,
      focusableIn(root).filter((node) => node.getClientRects().length > 0),
      document.activeElement,
      {
        escapeBlocked: wizardOpen,
        onClose: goBack ? () => setMobileView("list") : onClose,
      },
    );
  };

  const handleNavKeyDown = (e: React.KeyboardEvent<HTMLElement>) => {
    const items = Array.from(
      navRef.current?.querySelectorAll<HTMLElement>(".ss-settings-nav-item") ?? [],
    );
    handleNavKey(e, items, document.activeElement);
  };

  const pageTitle = settingsCategoryLabel(category);
  return (
    <div
      ref={rootRef}
      className="ss-settings"
      data-mobile-view={mobileView}
      role="dialog"
      aria-modal="true"
      aria-labelledby={titleId}
      tabIndex={-1}
      onKeyDown={handleKeyDown}
    >
      <nav
        ref={navRef}
        className="ss-settings-nav"
        aria-label="Settings categories"
        onKeyDown={handleNavKeyDown}
        inert={wizardOpen}
      >
        {SETTINGS_GROUPS.map((group) => (
          <Fragment key={group.heading}>
            <div className="ss-settings-nav-heading">{group.heading}</div>
            {group.categories.map((c) => (
              <button
                key={c.id}
                type="button"
                className="ss-settings-nav-item"
                aria-current={c.id === category ? "page" : undefined}
                onClick={() => {
                  setCategory(c.id);
                  setMobileView("page");
                }}
              >
                {c.label}
              </button>
            ))}
          </Fragment>
        ))}
      </nav>

      <div ref={contentRef} className="ss-settings-content" inert={wizardOpen}>
        <div className="term-set-mobile-head">
          <button
            ref={backRef}
            type="button"
            className="ss-iconbtn term-set-back"
            aria-label="Back to settings"
            onClick={() => setMobileView("list")}
          >
            <svg className="ss-icon" viewBox="0 0 24 24" aria-hidden="true">
              <path d="M15 5l-7 7 7 7" />
            </svg>
          </button>
          <h2 id={titleId} className="term-set-title">
            {pageTitle}
          </h2>
        </div>
        {settingsPage(category, config, onChange, handleSimpleChange, {
          onRunWizard: () => setWizardOpen(true),
          onClaudeSignIn,
          desktopHost,
          desktopHostTranslucent,
          onShowGettingStarted,
        })}
      </div>

      <button
        type="button"
        className="ss-settings-close"
        aria-label="Close settings"
        onClick={onClose}
        inert={wizardOpen}
      >
        <svg className="ss-icon" viewBox="0 0 24 24" aria-hidden="true">
          <path d="M6 6l12 12M18 6L6 18" />
        </svg>
      </button>

      {wizardOpen && (
        <KeybindingSetupWizard
          config={config}
          onApply={onChange}
          onClose={() => setWizardOpen(false)}
          {...(onWizardCompleted !== undefined ? { onCompleted: onWizardCompleted } : {})}
          {...(onWizardDismissed !== undefined ? { onDismissed: onWizardDismissed } : {})}
        />
      )}
    </div>
  );
}

interface PageExtras {
  onRunWizard: () => void;
  onClaudeSignIn: ((login: ClaudeLoginLaunch) => void) | undefined;
  desktopHost: DesktopHostKind | null;
  desktopHostTranslucent: boolean;
  onShowGettingStarted: (() => void) | undefined;
}

function settingsPage(
  category: SettingsCategoryId,
  config: TerminalConfig,
  onChange: (cfg: TerminalConfig) => void,
  handleSimpleChange: SimpleChange,
  extras: PageExtras,
) {
  const StaticPage = STATIC_PAGES[category];
  return (
    <>
      {category === "appearance" && (
        <AppearancePage config={config} onSimpleChange={handleSimpleChange} />
      )}
      {StaticPage !== undefined && <StaticPage />}
      {category === "inference" && <InferencePanel />}
      {category === "keybindings" && (
        <KeybindingsPage
          config={config}
          onChange={onChange}
          onSimpleChange={handleSimpleChange}
          onRunWizard={extras.onRunWizard}
        />
      )}
      {category === "agents" && (
        <AgentsPage
          config={config}
          onSimpleChange={handleSimpleChange}
          onClaudeSignIn={extras.onClaudeSignIn}
        />
      )}
      {category === "advanced" && (
        <AdvancedPage
          config={config}
          onChange={onChange}
          onSimpleChange={handleSimpleChange}
          desktopHost={extras.desktopHost}
          desktopHostTranslucent={extras.desktopHostTranslucent}
          onShowGettingStarted={extras.onShowGettingStarted}
        />
      )}
    </>
  );
}
