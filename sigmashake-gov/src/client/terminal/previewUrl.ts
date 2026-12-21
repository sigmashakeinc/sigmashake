export type PreviewUrlCheck =
  | { ok: true; url: string }
  | {
      ok: false;
      reason: "empty" | "syntax" | "scheme" | "host" | "port" | "credentials" | "self";
    };

export type PreviewUrlRefusal = Extract<PreviewUrlCheck, { ok: false }>["reason"];

const MAX_LENGTH = 2048;
const ALLOWED = /^http:\/\/(127\.0\.0\.1|localhost):([1-9]\d{0,4})(\/[^\s#]*)?$/;
const HTTP_PREFIX = "http://";
const ALLOWED_HOSTS: readonly string[] = ["127.0.0.1", "localhost"];
const PORT_TEXT = /^[1-9]\d{0,4}$/;
const MAX_PORT = 65535;

interface AllowedParts {
  host: string;
  port: string;
}

function fail(reason: PreviewUrlRefusal): PreviewUrlCheck {
  return { ok: false, reason };
}

function effectivePort(url: URL): string {
  return url.port === "" ? (url.protocol === "https:" ? "443" : "80") : url.port;
}

function badPort(text: string): boolean {
  return !PORT_TEXT.test(text) || Number(text) > MAX_PORT;
}

function authorityOf(raw: string): string {
  return raw.slice(HTTP_PREFIX.length).split(/[/?#]/, 1)[0] ?? "";
}

function hostOf(authority: string): string {
  const colon = authority.lastIndexOf(":");
  const portInBrackets = authority.startsWith("[") && authority.indexOf("]") > colon;
  return colon === -1 || portInBrackets ? authority : authority.slice(0, colon);
}

function portTextOf(authority: string): string | null {
  const colon = authority.lastIndexOf(":");
  return colon === -1 ? null : authority.slice(colon + 1);
}

function refusalFor(raw: string): PreviewUrlRefusal {
  if (!raw.toLowerCase().startsWith(HTTP_PREFIX)) return "scheme";
  if (!raw.startsWith(HTTP_PREFIX)) return "host";
  const authority = authorityOf(raw);
  if (authority.includes("@")) return "credentials";
  if (!ALLOWED_HOSTS.includes(hostOf(authority))) return "host";
  const port = portTextOf(authority);
  if (port === null || badPort(port)) return "port";
  return "syntax";
}

function syntaxRefusal(text: string): PreviewUrlRefusal | null {
  if (text === "") return "empty";
  const broken = text.length > MAX_LENGTH || /\p{Cc}/u.test(text);
  return broken || text.includes(" ") || text.includes("\\") ? "syntax" : null;
}

function parseAllowed(text: string): AllowedParts | PreviewUrlRefusal {
  const match = ALLOWED.exec(text);
  if (match === null) return refusalFor(text);
  const port = match[2] ?? "";
  return badPort(port) ? "port" : { host: match[1] ?? "", port };
}

function parseUrl(text: string): URL | null {
  try {
    return new URL(text);
  } catch {
    return null;
  }
}

function credentialsOrHostRefusal(url: URL, host: string): PreviewUrlRefusal | null {
  if (url.username !== "" || url.password !== "") return "credentials";
  return url.hostname === host ? null : "host";
}

function isSelf(url: URL, dashboardOrigin: string): boolean {
  const dashboard = parseUrl(dashboardOrigin);
  if (dashboard === null) return true;
  return url.origin === dashboard.origin || effectivePort(url) === effectivePort(dashboard);
}

function urlRefusal(url: URL, host: string, dashboardOrigin: string): PreviewUrlRefusal | null {
  const refusal = credentialsOrHostRefusal(url, host);
  if (refusal !== null) return refusal;
  return isSelf(url, dashboardOrigin) ? "self" : null;
}

function canonicalUrl(url: URL, parts: AllowedParts): string {
  return HTTP_PREFIX + parts.host + ":" + parts.port + url.href.slice(url.origin.length);
}

export function checkPreviewUrl(raw: string, dashboardOrigin: string): PreviewUrlCheck {
  const text = raw.trim();
  const early = syntaxRefusal(text);
  if (early !== null) return fail(early);
  const parts = parseAllowed(text);
  if (typeof parts === "string") return fail(parts);
  const url = parseUrl(text);
  if (url === null) return fail("syntax");
  const refusal = urlRefusal(url, parts.host, dashboardOrigin);
  return refusal === null ? { ok: true, url: canonicalUrl(url, parts) } : fail(refusal);
}
