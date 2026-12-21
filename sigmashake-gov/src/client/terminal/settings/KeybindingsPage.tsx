import type { LayoutName } from "../keymap/layouts";
import type { TerminalConfig } from "../keymap/types";
import { setShowPrefixHelp } from "../config";
import { KeymapsEditor, ModmapEditor } from "./KeybindingEditors";
import { Hint, Segmented, Setting, SwitchRow } from "./SettingsControls";
import { settingLabelId } from "./settingsModel";
import type { SimpleChange } from "./types";

const LAYOUTS: LayoutName[] = ["qwerty", "colemak", "dvorak", "azerty", "workman"];

export function KeybindingsPage({
  config,
  onChange,
  onSimpleChange,
  onRunWizard,
}: {
  config: TerminalConfig;
  onChange: (cfg: TerminalConfig) => void;
  onSimpleChange: SimpleChange;
  onRunWizard: () => void;
}) {
  return (
    <div className="term-set-page">
      <Setting
        id="keybindingSetup"
        label="Keybinding setup"
        hint="A guided setup. It picks a leader key and a binding for each common action. Nothing changes until you save."
      >
        <div>
          <button
            type="button"
            className="ss-btn ss-btn--secondary"
            onClick={onRunWizard}
          >
            Run keybinding setup
          </button>
        </div>
      </Setting>

      <Setting id="homeRowLayer" label="Home-row layer (xkeysnail)">
        <SwitchRow
          checked={config.homeRowLayer ?? false}
          onChange={(on) => onSimpleChange("homeRowLayer", on)}
        >
          Enable home-row layer
        </SwitchRow>
        <Hint>
          Ctrl+home-row→digits, Ctrl+Super→symbols, Shift+Super+HJKL→arrows. Enable only where
          xkeysnail isn{"'"}t already running. Default off.
        </Hint>
      </Setting>

      <Setting id="showPrefixHelp" label="Keybinding helper">
        <SwitchRow
          checked={config.showPrefixHelp ?? true}
          onChange={(on) =>
            onSimpleChange("showPrefixHelp", setShowPrefixHelp(config, on).showPrefixHelp)
          }
        >
          Show keybinding helper when leader is pressed
        </SwitchRow>
        <Hint>
          When enabled, pressing the leader key shows a popup listing all available next-key
          combinations and their actions. Default on.
        </Hint>
      </Setting>

      <Setting id="layout" label="Keyboard layout">
        <Segmented
          labelledBy={settingLabelId("layout")}
          options={LAYOUTS}
          value={config.layout}
          onChange={(v) => onSimpleChange("layout", v as LayoutName)}
        />
      </Setting>

      <Setting
        id="keymaps"
        label="Keybindings by mode"
        hint="Tip: press your prefix, then ?, in the terminal for a keybinding cheat sheet."
      >
        <KeymapsEditor config={config} onChange={onChange} />
      </Setting>

      <Setting
        id="modmap"
        label="Physical key remaps (modmap)"
        hint={
          <>
            Remap one physical key to another with <kbd className="ss-kbd">event.code</kbd> names
            (for example <kbd className="ss-kbd">CapsLock</kbd> to{" "}
            <kbd className="ss-kbd">ControlLeft</kbd>). The terminal applies a remap before all
            other key handling.
          </>
        }
      >
        <ModmapEditor config={config} onChange={onChange} />
      </Setting>
    </div>
  );
}
