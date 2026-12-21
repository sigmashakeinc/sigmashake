import { WINDOW_LIST_POSITIONS, normalizeWindowListPosition } from "../config";
import type { TerminalConfig } from "../keymap/types";
import { Segmented, Setting } from "./SettingsControls";
import { settingLabelId } from "./settingsModel";
import { DEFAULT_XTERM_FONT_FAMILY } from "../xtermFontFamily";
import type { SimpleChange } from "./types";

const THEMES = ["system", "ghostty", "dark", "light", "high-contrast"] as const;
const THEME_LABELS: Partial<Record<string, string>> = {
  system: "System (match console preset)",
};
const POSITION_LABELS: Partial<Record<string, string>> = {
  left: "Left",
  right: "Right",
  top: "Top",
  bottom: "Bottom",
};
const FONTS = [
  DEFAULT_XTERM_FONT_FAMILY,
  "Cascadia Code, Fira Code, monospace",
  "Fira Code, monospace",
  "Consolas, monospace",
  "monospace",
];

export function AppearancePage({
  config,
  onSimpleChange,
}: {
  config: TerminalConfig;
  onSimpleChange: SimpleChange;
}) {
  return (
    <div className="term-set-page">
      <Setting id="theme" label="Colour theme">
        <Segmented
          labelledBy={settingLabelId("theme")}
          options={THEMES}
          value={config.theme}
          onChange={(v) => onSimpleChange("theme", v as TerminalConfig["theme"])}
          labels={THEME_LABELS}
        />
      </Setting>

      <Setting
        id="windowListPosition"
        label="Window list position"
        hint="Top and bottom show the channels in one scrolling row. A narrow window always shows the list as a drawer."
      >
        <Segmented
          labelledBy={settingLabelId("windowListPosition")}
          options={WINDOW_LIST_POSITIONS}
          value={normalizeWindowListPosition(config.windowListPosition)}
          onChange={(v) => onSimpleChange("windowListPosition", normalizeWindowListPosition(v))}
          labels={POSITION_LABELS}
        />
      </Setting>

      <Setting id="fontFamily" label="Font family">
        <select
          className="ss-select"
          aria-labelledby={settingLabelId("fontFamily")}
          value={config.fontFamily}
          onChange={(e) => onSimpleChange("fontFamily", e.target.value)}
        >
          {FONTS.map((f) => (
            <option key={f} value={f}>
              {f.split(",")[0]}
            </option>
          ))}
        </select>
      </Setting>

      <Setting id="fontSize" label={`Font size: ${config.fontSize}px`}>
        <input
          type="range"
          className="ss-input term-set-range"
          aria-labelledby={settingLabelId("fontSize")}
          min={8}
          max={24}
          value={config.fontSize}
          onChange={(e) => onSimpleChange("fontSize", parseInt(e.target.value, 10))}
        />
      </Setting>
    </div>
  );
}
