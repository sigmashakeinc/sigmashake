import React from 'react';
import ReactDOM from 'react-dom/client';
import '@xterm/xterm/css/xterm.css';
import '@ssdesign/console-shell.css';
import './tailwind-entry.css';
import {
  isLightTheme,
  migrateThemeId,
  resolveThemeId,
} from '../../src/client/hooks/useTheme';
import {TerminalPage} from '../../src/client/terminal/TerminalPage';
import {loadWhoami} from '../../src/client/lib/whoami';
import {watchEngineMarker} from '../../src/client/terminal/desktopHost';
import {tokenFetch} from './whoami-fetch';
import './plugin-terminal.css';

declare global {
  interface Window {
    __SSG_PLUGIN_CONFIG__?: {
      id: string;
      port: number;
      token: string;
      origin: string;
      theme?: string;
      preset?: string;
      density?: string;
    };
    __TERMINAL_TOKEN__?: string;
  }
}

const THEME_STORAGE_KEY = 'ssg:ui:theme:v1';

const OS_CONTRAST_QUERY = '(prefers-contrast: more)';
let storedTheme: string | null = null;

function applyTheme(theme: string | null): void {
  const root = document.documentElement;
  storedTheme = theme;
  const id = resolveThemeId(theme);
  root.setAttribute('data-theme', id);
  root.style.colorScheme = isLightTheme(id) ? 'light' : 'dark';
}

const injectedTheme =
  window.__SSG_PLUGIN_CONFIG__?.preset ??
  window.__SSG_PLUGIN_CONFIG__?.theme ??
  null;
try {
  applyTheme(injectedTheme ?? localStorage.getItem(THEME_STORAGE_KEY));
} catch {
  applyTheme(injectedTheme);
}

function applyDensity(density: unknown): void {
  const root = document.documentElement;
  if (density === 'compact' || density === 'spacious') {
    root.setAttribute('data-density', density);
    return;
  }
  root.removeAttribute('data-density');
}

const injectedDensity = window.__SSG_PLUGIN_CONFIG__?.density;
if (injectedDensity !== undefined) applyDensity(injectedDensity);

window.addEventListener('message', event => {
  if (event.source !== window.parent) return;
  const data: unknown = event.data;
  if (typeof data !== 'object' || data === null) return;
  const msg = data as {
    type?: unknown;
    theme?: unknown;
    preset?: unknown;
    density?: unknown;
  };
  if (msg.type === 'density') {
    applyDensity(msg.density);
    return;
  }
  if (msg.type !== 'theme' || typeof msg.theme !== 'string') return;
  applyTheme(typeof msg.preset === 'string' ? msg.preset : msg.theme);
});

window.addEventListener('storage', event => {
  if (event.key !== THEME_STORAGE_KEY) return;
  applyTheme(event.newValue);
});

window.matchMedia(OS_CONTRAST_QUERY).addEventListener('change', () => {
  if (migrateThemeId(storedTheme) === null) applyTheme(storedTheme);
});

const cfg = window.__SSG_PLUGIN_CONFIG__;
if (cfg?.token) {
  window.__TERMINAL_TOKEN__ = cfg.token;
}

void loadWhoami(tokenFetch(() => window.__TERMINAL_TOKEN__));

const root = document.getElementById('plugin-root');
if (!root) throw new Error('[terminal-plugin] missing #plugin-root mount node');

watchEngineMarker();

ReactDOM.createRoot(root).render(
  <React.StrictMode>
    <div className="terminal-plugin-shell">
      <TerminalPage />
    </div>
  </React.StrictMode>,
);
