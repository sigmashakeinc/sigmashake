import { useLayoutEffect, useRef } from "react";
import {
  VOLUME_MAX_PCT,
  VOLUME_MIN_PCT,
  VOLUME_STEP_PCT,
} from "../../components/ae86PushRunModel";
import { useAe86PrefsBridge } from "../ae86PrefsBridgeClient";
import { Hint, Setting, SwitchRow } from "./SettingsControls";
import { settingLabelId } from "./settingsModel";
import { syncRangeFill } from "./rangeFill";

export function PushRunPage() {
  const { prefs, connected, setEnabled, setVolume, testRun } = useAe86PrefsBridge();
  const pageRef = useRef<HTMLDivElement>(null);

  useLayoutEffect(() => {
    syncRangeFill(pageRef.current);
  }, [prefs.volume]);

  return (
    <div ref={pageRef} className="term-set-page">
      <Setting id="pushRunEnabled" label="Push run">
        <SwitchRow checked={prefs.enabled} onChange={setEnabled}>
          Play a run when origin/main moves
        </SwitchRow>
        <Hint>
          A small AE86 drifts up the edge of the workspace rail after each push to origin/main.
          The Play button in the bottom bar always plays a run. The same switch controls the Starship launch that plays when a new ssg or SigmaShake Desktop version is published. The Launch button in the bottom bar always plays a launch.
        </Hint>
      </Setting>

      <Setting id="pushRunVolume" label={`Run volume: ${prefs.volume}%`}>
        <input
          type="range"
          className="ss-input term-set-range"
          aria-labelledby={settingLabelId("pushRunVolume")}
          aria-valuetext={`${prefs.volume}%`}
          min={VOLUME_MIN_PCT}
          max={VOLUME_MAX_PCT}
          step={VOLUME_STEP_PCT}
          value={prefs.volume}
          onChange={(e) => setVolume(Number(e.target.value))}
        />
        <Hint>0 is silent. The mute button in the bottom bar still wins over the volume.</Hint>
      </Setting>

      <Setting id="pushRunTest" label="Test the run">
        <button
          type="button"
          className="ss-btn ss-btn--sm"
          aria-label="Test the push run"
          disabled={!connected}
          onClick={testRun}
        >
          Test
        </button>
        {!connected && <Hint>The test run needs the SigmaShake dashboard window.</Hint>}
        <Hint>
          Starship model: &quot;SpaceX Starship Ship S25 &amp; Booster 9&quot; by clarence365 (sketchfab.com/clarence365), licence CC BY 4.0, simplified for SigmaShake.
        </Hint>
      </Setting>
    </div>
  );
}
