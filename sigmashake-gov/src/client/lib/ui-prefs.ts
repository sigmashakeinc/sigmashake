import {FONT_SCALE_STORAGE_KEY} from '../hooks/useFontScale';
import {THEME_STORAGE_KEY} from '../hooks/useTheme';
import {LAYOUT_STORAGE_KEY} from './layout-storage';

export {FONT_SCALE_STORAGE_KEY, LAYOUT_STORAGE_KEY, THEME_STORAGE_KEY};

export const UI_PREF_KEYS: readonly string[] = [
  THEME_STORAGE_KEY,
  FONT_SCALE_STORAGE_KEY,
  'ssg.sfx.enabled',
  'ssg:builtin-features:v1',
  'ssg:hidden-projects:v1',
  LAYOUT_STORAGE_KEY,
  'graph.viewMode.v1',
] as const;

export function collectUiPrefs(): Record<string, string> {
  const prefs: Record<string, string> = {};
  if (typeof localStorage === 'undefined') return prefs;
  for (const key of UI_PREF_KEYS) {
    try {
      const value = localStorage.getItem(key);
      if (value !== null) prefs[key] = value;
    } catch {
    }
  }
  return prefs;
}

export function applyUiPrefs(prefs: Record<string, string>): void {
  if (typeof localStorage === 'undefined') return;
  const allowed = new Set<string>(UI_PREF_KEYS);
  for (const [key, value] of Object.entries(prefs)) {
    if (!allowed.has(key)) continue;
    if (typeof value !== 'string') continue;
    try {
      localStorage.setItem(key, value);
    } catch {
    }
  }
}
