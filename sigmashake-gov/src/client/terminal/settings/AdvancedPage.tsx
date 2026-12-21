import { useCallback, useEffect, useRef, useState } from "react";
import {
  BACKGROUND_KINDS,
  DEFAULT_BACKGROUND,
  YOUTUBE_PLAYLIST_OPACITY,
  canonicalizeYouTubePlaylistUrl,
  parseYouTubePlaylistId,
  type TerminalBackground,
} from "../background";
import { BackgroundLayer, useBackdropCaps } from "../BackgroundLayer";
import { BACKGROUND_CATALOG, REACT_BITS_CREDIT } from "../backgrounds/catalog";
import { type BackdropCaps, selectableBackgrounds } from "../backgrounds/reactbits";
import {
  exportConfigJSON,
  importConfigJSON,
  resetToPreset,
  validateConfig,
  type ConfigError,
} from "../config";
import {
  notifyDesktopWindowOpacity,
  prefersReducedTransparency,
  type DesktopHostKind,
} from "../desktopHost";
import type { PresetName, TerminalConfig } from "../keymap/types";
import { ErrorText, Hint, Segmented, Setting, SwitchRow } from "./SettingsControls";
import { settingLabelId } from "./settingsModel";
import type { SimpleChange } from "./types";

const PRESETS: PresetName[] = ["colemak-tmux", "tmux", "ghostty", "custom"];

const DEFAULT_SOLID_BG_COLOR = "#181818";

function notifyGlassOpacity(opacity: number): void {
  notifyDesktopWindowOpacity(opacity);
  if (typeof window === "undefined" || window.parent === window) return;
  try {
    window.parent.postMessage({ source: "ssg-terminal", type: "glass-opacity", opacity }, "*");
  } catch {
  }
}

export function AdvancedPage({
  config,
  onChange,
  onSimpleChange,
  desktopHost,
  desktopHostTranslucent,
  onShowGettingStarted,
}: {
  config: TerminalConfig;
  onChange: (cfg: TerminalConfig) => void;
  onSimpleChange: SimpleChange;
  desktopHost: DesktopHostKind | null;
  desktopHostTranslucent: boolean;
  onShowGettingStarted: (() => void) | undefined;
}) {
  return (
    <div className="term-set-page">
      <Setting
        id="preset"
        label="Preset"
        hint="A preset replaces the whole configuration with that preset. Export a copy first."
      >
        <Segmented
          labelledBy={settingLabelId("preset")}
          options={PRESETS}
          value={config.preset}
          onChange={(v) => onChange(resetToPreset(v as PresetName))}
        />
      </Setting>

      <OpacitySetting config={config} onSimpleChange={onSimpleChange} />

      {desktopHost !== null && (
        <GlassSetting
          config={config}
          onSimpleChange={onSimpleChange}
          translucent={desktopHostTranslucent}
        />
      )}

      <Setting
        id="autoGengPreview"
        label="Geng live preview"
        hint="Opens a preview pane beside a terminal that is inside a sigmashake-geng project. Closing the pane keeps it closed for that session. Default on."
      >
        <SwitchRow
          checked={config.autoGengPreview ?? true}
          onChange={(on) => onSimpleChange("autoGengPreview", on)}
        >
          Open the geng live preview automatically
        </SwitchRow>
      </Setting>

      <BackgroundSetting config={config} onChange={onChange} onSimpleChange={onSimpleChange} />

      <JsonEditorSetting config={config} onChange={onChange} />

      <ConfigFileSetting config={config} onChange={onChange} />

      {onShowGettingStarted !== undefined && (
        <Setting
          id="gettingStarted"
          label="Getting started"
          hint="Open the checklist and the short tour again."
        >
          <div>
            <button type="button" className="ss-btn ss-btn--secondary" onClick={onShowGettingStarted}>
              Show Getting started
            </button>
          </div>
        </Setting>
      )}
    </div>
  );
}

function OpacitySetting({
  config,
  onSimpleChange,
}: {
  config: TerminalConfig;
  onSimpleChange: SimpleChange;
}) {
  return (
    <Setting id="opacity" label={`Opacity: ${Math.round((config.opacity ?? 0.48) * 100)}%`}>
      <input
        type="range"
        className="ss-input term-set-range"
        aria-labelledby={settingLabelId("opacity")}
        min={0.2}
        max={1.0}
        step={0.02}
        value={config.opacity ?? 0.48}
        onChange={(e) => {
          const next = parseFloat(e.target.value);
          onSimpleChange("opacity", next);
          notifyGlassOpacity(next);
        }}
      />
    </Setting>
  );
}

function GlassSetting({
  config,
  onSimpleChange,
  translucent,
}: {
  config: TerminalConfig;
  onSimpleChange: SimpleChange;
  translucent: boolean;
}) {
  const reduced = prefersReducedTransparency();
  return (
    <Setting
      id="glass"
      label="Glass (Desktop)"
      hint={
        !translucent
          ? "Window is opaque on this shell — glass can't activate."
          : reduced
            ? "Your system's reduce-transparency setting forces this off regardless of the toggle."
            : "Uses the opacity above for the window and terminal panes. Default on."
      }
    >
      <SwitchRow
        checked={config.glass ?? true}
        disabled={!translucent}
        onChange={(on) => onSimpleChange("glass", on)}
      >
        Translucent window with native OS blur
      </SwitchRow>
    </Setting>
  );
}

const BASE_BACKGROUND_KINDS = BACKGROUND_KINDS.filter(
  (k) =>
    k === "none" ||
    k === "solid" ||
    k === "image" ||
    k === "matrix" ||
    k === "astro" ||
    k === "iframe" ||
    k === "desktop",
);

interface ReactBitsOption {
  id: string;
  label: string;
}

function reactBitsOptions(caps: BackdropCaps | null, savedKind: string): ReactBitsOption[] {
  return selectableBackgrounds(BACKGROUND_CATALOG, caps, savedKind).map((entry) => ({
    id: entry.id,
    label: entry.unsupported ? `${entry.label} (not supported here)` : entry.label,
  }));
}

type BackgroundSettingProps = {
  config: TerminalConfig;
  onChange: (cfg: TerminalConfig) => void;
  onSimpleChange: SimpleChange;
};

function changeBackgroundKind(
  config: TerminalConfig,
  kind: (typeof BACKGROUND_KINDS)[number],
  onSimpleChange: SimpleChange,
): void {
  const existingBlur = config.background?.blur ?? 0;
  onSimpleChange("background", {
    kind,
    blur: existingBlur,
    ...(kind === "solid" ? { color: config.background?.color ?? DEFAULT_SOLID_BG_COLOR } : {}),
    ...(kind === "image" || kind === "iframe" ? { url: config.background?.url ?? "" } : {}),
  });
}

function changeIframeUrl(
  raw: string,
  config: TerminalConfig,
  onChange: (cfg: TerminalConfig) => void,
  onSimpleChange: SimpleChange,
): void {
  const muted = config.background?.muted !== false;
  const canonical = canonicalizeYouTubePlaylistUrl(raw, { muted });
  const nextBg: TerminalBackground = {
    ...(config.background ?? { kind: "iframe" }),
    kind: "iframe",
    url: canonical ?? raw,
    ...(canonical ? { muted } : {}),
  };
  if (!canonical) {
    onSimpleChange("background", nextBg);
    return;
  }
  const updated: TerminalConfig = {
    ...config,
    background: nextBg,
    opacity: YOUTUBE_PLAYLIST_OPACITY,
  };
  if (validateConfig(updated as unknown).length === 0) {
    onChange(updated);
    notifyGlassOpacity(YOUTUBE_PLAYLIST_OPACITY);
  }
}

function changeBackgroundUrl(
  raw: string,
  config: TerminalConfig,
  onChange: (cfg: TerminalConfig) => void,
  onSimpleChange: SimpleChange,
): void {
  if (config.background?.kind === "iframe") {
    changeIframeUrl(raw, config, onChange, onSimpleChange);
    return;
  }
  onSimpleChange("background", {
    ...(config.background ?? { kind: "image" }),
    url: raw,
  });
}

function changePlaylistMuted(
  muted: boolean,
  config: TerminalConfig,
  onSimpleChange: SimpleChange,
): void {
  const url = config.background?.url ?? "";
  const canonical = canonicalizeYouTubePlaylistUrl(url, { muted });
  onSimpleChange("background", {
    ...(config.background ?? { kind: "iframe" }),
    kind: "iframe",
    muted,
    ...(canonical ? { url: canonical } : {}),
  });
}

function backgroundKindSelect(
  config: TerminalConfig,
  bgKind: string,
  reactBitsEntries: ReactBitsOption[],
  onSimpleChange: SimpleChange,
) {
  return (
    <select
      className="ss-select"
      aria-labelledby={settingLabelId("background")}
      value={bgKind}
      onChange={(e) =>
        changeBackgroundKind(config, e.target.value as (typeof BACKGROUND_KINDS)[number], onSimpleChange)
      }
    >
      <optgroup label="Base">
        {BASE_BACKGROUND_KINDS.map((k) => (
          <option key={k} value={k}>
            {k}
          </option>
        ))}
      </optgroup>
      <optgroup label="React Bits">
        {reactBitsEntries.map((entry) => (
          <option key={entry.id} value={entry.id}>
            {entry.label}
          </option>
        ))}
      </optgroup>
    </select>
  );
}

function fillColorField(config: TerminalConfig, onSimpleChange: SimpleChange) {
  const fillColor = config.background?.color ?? DEFAULT_SOLID_BG_COLOR;
  return (
    <div className="term-set-field">
      <label className="ss-label" htmlFor="term-bg-color">
        Fill color
      </label>
      <div className="term-set-inline">
        <input
          id="term-bg-color"
          type="color"
          className="ss-input term-set-color"
          value={fillColor}
          onChange={(e) =>
            onSimpleChange("background", {
              ...(config.background ?? { kind: "solid" }),
              color: e.target.value,
            })
          }
        />
        <output className="term-set-hex" htmlFor="term-bg-color">
          {fillColor}
        </output>
      </div>
    </div>
  );
}

function urlField(
  config: TerminalConfig,
  iframeIsYouTubePlaylist: boolean,
  onChange: (cfg: TerminalConfig) => void,
  onSimpleChange: SimpleChange,
) {
  const isIframe = config.background?.kind === "iframe";
  return (
    <div className="term-set-field">
      <label className="ss-label" htmlFor="term-bg-url">
        {isIframe ? "iframe URL" : "Image URL"}
      </label>
      <input
        id="term-bg-url"
        type="text"
        className="ss-input"
        placeholder={
          isIframe
            ? "https://www.youtube.com/playlist?list=…"
            : "https://example.com/bg.jpg"
        }
        value={config.background?.url ?? ""}
        onChange={(e) => changeBackgroundUrl(e.target.value, config, onChange, onSimpleChange)}
      />
      {isIframe && (
        <Hint>YouTube playlists play behind the terminal (muted autoplay).</Hint>
      )}
      {iframeIsYouTubePlaylist && (
        <SwitchRow
          checked={config.background?.muted !== false}
          onChange={(muted) => changePlaylistMuted(muted, config, onSimpleChange)}
        >
          Mute playlist
        </SwitchRow>
      )}
    </div>
  );
}

function blurField(config: TerminalConfig, onSimpleChange: SimpleChange) {
  return (
    <div className="term-set-field">
      <label className="ss-label" htmlFor="term-bg-blur">
        Blur: {config.background?.blur ?? 0}px
      </label>
      <input
        id="term-bg-blur"
        type="range"
        className="ss-input term-set-range"
        min={0}
        max={30}
        step={1}
        value={config.background?.blur ?? 0}
        onChange={(e) =>
          onSimpleChange("background", {
            ...(config.background ?? DEFAULT_BACKGROUND),
            blur: parseInt(e.target.value, 10),
          })
        }
      />
    </div>
  );
}

function BackgroundSetting({ config, onChange, onSimpleChange }: BackgroundSettingProps) {
  const bgKind = (config.background ?? DEFAULT_BACKGROUND).kind;
  const iframeIsYouTubePlaylist =
    bgKind === "iframe" && parseYouTubePlaylistId(config.background?.url ?? "") !== null;
  const isReactBits = BACKGROUND_CATALOG.some((entry) => entry.id === bgKind);
  const reactBitsEntries = reactBitsOptions(useBackdropCaps(), bgKind);

  return (
    <Setting id="background" label="Background">
      {backgroundKindSelect(config, bgKind, reactBitsEntries, onSimpleChange)}

      {isReactBits && <Hint>{REACT_BITS_CREDIT}</Hint>}

      {bgKind === "solid" && fillColorField(config, onSimpleChange)}

      {(bgKind === "image" || bgKind === "iframe") &&
        urlField(config, iframeIsYouTubePlaylist, onChange, onSimpleChange)}

      {blurField(config, onSimpleChange)}

      <BackgroundPreview background={config.background ?? DEFAULT_BACKGROUND} />
    </Setting>
  );
}

export function BackgroundPreview({ background }: { background: TerminalBackground }) {
  const entry = BACKGROUND_CATALOG.find((e) => e.id === background.kind);
  const name = entry?.label ?? background.kind;
  const blur = background.blur ?? 0;
  const blurRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    blurRef.current?.style.setProperty("--term-bgpreview-blur", `${blur}px`);
  }, [blur]);
  return (
    <div
      className="term-set-bgpreview"
      role="img"
      aria-label={`Background preview: ${name}`}
      data-background-kind={background.kind}
    >
      <BackgroundLayer key={background.kind} background={background} preview />
      {blur > 0 && (
        <div ref={blurRef} className="term-set-bgpreview-blur" aria-hidden="true" />
      )}
    </div>
  );
}

function JsonEditorSetting({
  config,
  onChange,
}: {
  config: TerminalConfig;
  onChange: (cfg: TerminalConfig) => void;
}) {
  const [text, setText] = useState(() => exportConfigJSON(config));
  const [errors, setErrors] = useState<ConfigError[]>([]);

  useEffect(() => {
    setText(exportConfigJSON(config));
    setErrors([]);
  }, [config]);

  const handleChange = useCallback(
    (next: string) => {
      setText(next);
      const { config: parsed, errors: found } = importConfigJSON(next);
      setErrors(found);
      if (parsed) onChange(parsed);
    },
    [onChange],
  );

  return (
    <Setting
      id="jsonEditor"
      label="JSON editor"
      hint="The rules and agent paths have no other control. Change them here."
    >
      <textarea
        className="ss-textarea term-set-json"
        aria-labelledby={settingLabelId("jsonEditor")}
        aria-invalid={errors.length > 0}
        spellCheck={false}
        value={text}
        onChange={(e) => handleChange(e.target.value)}
      />
      {errors.length > 0 ? (
        <div>
          <ErrorText>Parse errors ({errors.length})</ErrorText>
          {errors.map((e, i) => (
            <ErrorText key={i}>
              <strong>{e.path}</strong>: {e.message}
            </ErrorText>
          ))}
        </div>
      ) : (
        <Hint>Config valid. Changes apply live.</Hint>
      )}
    </Setting>
  );
}

function ConfigFileSetting({
  config,
  onChange,
}: {
  config: TerminalConfig;
  onChange: (cfg: TerminalConfig) => void;
}) {
  const [importError, setImportError] = useState<string | null>(null);
  const fileRef = useRef<HTMLInputElement>(null);

  const handleExport = useCallback(() => {
    const blob = new Blob([exportConfigJSON(config)], { type: "application/json" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = "ssg-terminal-config.json";
    a.click();
    URL.revokeObjectURL(url);
  }, [config]);

  const handleImportFile = useCallback(
    (evt: React.ChangeEvent<HTMLInputElement>) => {
      const file = evt.target.files?.[0];
      if (!file) return;
      const reader = new FileReader();
      reader.onload = (e) => {
        const text = e.target?.result as string;
        const { config: parsed, errors } = importConfigJSON(text);
        if (errors.length > 0) {
          setImportError(errors.map((err) => `${err.path}: ${err.message}`).join("\n"));
          return;
        }
        if (parsed) {
          setImportError(null);
          onChange(parsed);
        }
      };
      reader.readAsText(file);
      evt.target.value = "";
    },
    [onChange],
  );

  return (
    <Setting id="configFile" label="Config file">
      <div className="term-set-actions term-set-actions--start">
        <button type="button" className="ss-btn ss-btn--secondary" onClick={handleExport}>
          Export
        </button>
        <button
          type="button"
          className="ss-btn ss-btn--secondary"
          onClick={() => fileRef.current?.click()}
        >
          Import
        </button>
        <input
          ref={fileRef}
          type="file"
          accept=".json"
          hidden
          aria-label="Import config file"
          onChange={handleImportFile}
        />
        <button
          type="button"
          className="ss-btn ss-btn--danger"
          onClick={() => onChange(resetToPreset(config.preset === "ghostty" ? "ghostty" : "tmux"))}
        >
          Reset to preset
        </button>
      </div>
      {importError && <ErrorText>{importError}</ErrorText>}
    </Setting>
  );
}
