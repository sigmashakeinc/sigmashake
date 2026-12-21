import { useEffect, useLayoutEffect, useRef, useState } from "react";
import {
  COMPLETION_SOUND_PREF_KEY,
  DEFAULT_COMPLETION_SOUND,
  completionSoundMessage,
  playCompletionSound,
  resolveCompletionSound,
  saveCompletionSound,
  type CompletionSoundPrefs,
} from "../completionSound";
import { loadPrefs, putPrefs } from "../prefsClient";
import { ErrorText, Hint, Setting, SwitchRow } from "./SettingsControls";
import { syncRangeFill } from "./rangeFill";

interface Note {
  tone: "ok" | "error";
  text: string;
}

export type TestSoundPlan =
  | { kind: "note"; tone: "error"; text: string }
  | { kind: "play" };

export function testSoundPlan(pref: CompletionSoundPrefs): TestSoundPlan {
  if (!pref.enabled) {
    return { kind: "note", tone: "error", text: "Turn the sound on to test it" };
  }
  if (pref.path.trim() === "") {
    return { kind: "note", tone: "error", text: "Enter a sound file path to test it" };
  }
  return { kind: "play" };
}

export function CompletionSoundSettings() {
  const [pref, setPref] = useState<CompletionSoundPrefs>(DEFAULT_COMPLETION_SOUND);
  const [note, setNote] = useState<Note | null>(null);
  const [testing, setTesting] = useState(false);
  const rootRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    let live = true;
    void loadPrefs().then((doc) => {
      if (!live || doc === null) return;
      setPref(resolveCompletionSound(doc.prefs));
    });
    return () => {
      live = false;
    };
  }, []);

  useLayoutEffect(() => {
    syncRangeFill(rootRef.current);
  }, [pref.volume]);

  async function commit(next: CompletionSoundPrefs): Promise<boolean> {
    const trimmed = { ...next, path: next.path.trim() };
    const ok = await saveCompletionSound(trimmed, putPrefs);
    setNote(ok ? null : { tone: "error", text: "Could not save the sound setting." });
    return ok;
  }

  async function testSound(): Promise<void> {
    const plan = testSoundPlan(pref);
    if (plan.kind === "note") {
      setNote({ tone: plan.tone, text: plan.text });
      return;
    }
    setTesting(true);
    setNote(null);
    const saved = await commit(pref);
    if (saved) {
      const result = await playCompletionSound(pref.volume);
      setNote({
        tone: result.ok ? "ok" : "error",
        text: completionSoundMessage(result),
      });
    }
    setTesting(false);
  }

  const percent = Math.round(pref.volume * 100);

  return (
    <div ref={rootRef} data-pref-key={COMPLETION_SOUND_PREF_KEY}>
      <Setting id="completionSound" label="Session finished sound">
        <SwitchRow
          checked={pref.enabled}
          onChange={(on) => {
            const next = { ...pref, enabled: on };
            setPref(next);
            void commit(next);
          }}
        >
          Play a sound when a Claude session finishes a turn
        </SwitchRow>

        <label htmlFor="term-completion-sound-path" className="ss-label">
          Sound file path
        </label>
        <input
          id="term-completion-sound-path"
          type="text"
          className="ss-input"
          placeholder="/home/you/sounds/done.mp3"
          value={pref.path}
          spellCheck={false}
          onChange={(e) => setPref({ ...pref, path: e.target.value })}
          onBlur={() => void commit(pref)}
          onKeyDown={(e) => {
            if (e.key === "Enter") void commit(pref);
          }}
        />

        <label htmlFor="term-completion-sound-volume" className="ss-label">
          {`Sound volume: ${percent}%`}
        </label>
        <input
          id="term-completion-sound-volume"
          type="range"
          className="ss-input term-set-range"
          aria-valuetext={`${percent}%`}
          min={0}
          max={100}
          step={5}
          value={percent}
          onChange={(e) => setPref({ ...pref, volume: Number(e.target.value) / 100 })}
          onPointerUp={() => void commit(pref)}
          onBlur={() => void commit(pref)}
        />

        <button
          type="button"
          className="ss-btn ss-btn--sm"
          disabled={testing}
          onClick={() => void testSound()}
        >
          Test sound
        </button>

        {note !== null && note.tone === "ok" && (
          <p className="term-set-hint" role="status">{note.text}</p>
        )}
        {note !== null && note.tone === "error" && <ErrorText>{note.text}</ErrorText>}

        <Hint>
          Plays the saved file once per finished turn, at most once every 3 seconds. Enter an absolute path to an audio file, up to 10 MB.
        </Hint>
      </Setting>
    </div>
  );
}
