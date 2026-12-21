export interface DomainPattern {
	wildcard: boolean;
	base: string;
	display: string;
}

export interface RuleConditionLike {
	field: string;
	operator: string;
	value: string;
	negate?: boolean;
}
export interface RuleLike {
	groups?: { conditions?: RuleConditionLike[] }[];
}

const LABEL = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/;

const RE_PREFIX = "^https?://";
const RE_WILDCARD = "(?:[a-z0-9.-]+\\.)?";
const RE_SUFFIX = "(?::[0-9]+)?(?:[/?#]|$)";
const RE_CMD_SUFFIX = "(?::[0-9]+)?(?:/| |$)";
const RE_SUFFIX_LEGACY = "(?:[:/?#]|$)";

export const SHELL_CHAIN_GUARD_REGEX = "[;&|\\n`]|\\$\\(";

export const COMMAND_ANCHOR_REGEX = "^curl ";
export const COMMAND_META_GUARD_REGEX = "[<>{}()$'\"\\\\#`]|[^ -~]";
export const COMMAND_FLAG_GUARD_REGEX =
	" -(?![sSLfvInq]+(?: |$))(?!-(?:silent|show-error|fail|location|compressed|verbose|head|include|quiet|no-verbose|spider)(?: |$))";

export const WIDENED_ANCHOR_REGEX =
	"^(?:curl|wget|git (?:clone|fetch|ls-remote)) ";
export const WIDENED_META_GUARD_REGEX = COMMAND_META_GUARD_REGEX + "|\\.\\.";
export const WIDENED_FLAG_GUARD_REGEX =
	" -(?![sSLfvInqO]+(?: |$))(?!-(?:silent|show-error|fail|location|compressed|verbose|head|include|quiet|no-verbose|spider)(?: |$))";
export const WIDENED_SUBCOMMAND_WORD_GUARD_REGEX =
	"^(?:curl|wget) (?:.* )?(?:clone|fetch|ls-remote)(?: |$)";

function cleanInput(raw: string): string {
	return String(raw ?? "")
		.trim()
		.replace(/^[a-z][a-z0-9+.-]*:\/\//i, "")
		.split(/[/\\\s?#]/)[0]!
		.replace(/:\d+$/, "")
		.toLowerCase();
}

export const REFUSE_IP =
	"IP addresses are not domains. Enter a domain name, such as example.com.";
export const REFUSE_SUFFIX =
	"That wildcard covers a public suffix. Use a narrower domain.";

export const WILDCARD_SUFFIX_BLOCKLIST: readonly string[] = [
	"co.uk",
	"org.uk",
	"ac.uk",
	"gov.uk",
	"com.au",
	"net.au",
	"org.au",
	"co.jp",
	"co.nz",
	"co.za",
	"com.br",
	"com.cn",
	"com.mx",
	"co.in",
	"co.kr",
	"com.tr",
	"com.sg",
	"com.hk",
	"github.io",
	"githubusercontent.com",
	"herokuapp.com",
	"vercel.app",
	"pages.dev",
	"workers.dev",
	"r2.dev",
	"trycloudflare.com",
	"cloudfront.net",
	"amazonaws.com",
	"s3.amazonaws.com",
	"elasticbeanstalk.com",
	"ngrok.io",
	"ngrok-free.app",
	"ngrok.app",
	"web.app",
	"firebaseapp.com",
	"appspot.com",
	"netlify.app",
	"azurewebsites.net",
	"azureedge.net",
	"blob.core.windows.net",
	"blogspot.com",
	"glitch.me",
	"repl.co",
	"replit.dev",
	"fly.dev",
	"onrender.com",
	"railway.app",
	"deno.dev",
	"surge.sh",
	"vercel.sh",
	"netlify.com",
	"gitlab.io",
	"bitbucket.io",
];

const SUFFIX_SET: ReadonlySet<string> = new Set(WILDCARD_SUFFIX_BLOCKLIST);
const SECOND_LEVEL_LABELS: ReadonlySet<string> = new Set([
	"co",
	"com",
	"net",
	"org",
	"gov",
	"edu",
	"ac",
	"ne",
	"or",
]);
const ALL_DIGITS = /^[0-9]+$/;

export function isIpLikeHost(base: string): boolean {
	const labels = base.split(".");
	const last = labels[labels.length - 1] ?? "";
	return (
		ALL_DIGITS.test(last) ||
		labels.every((l) => ALL_DIGITS.test(l)) ||
		labels.some((l) => l.startsWith("0x"))
	);
}

export function isSuffixWildcard(base: string): boolean {
	if (SUFFIX_SET.has(base)) return true;
	const [first, second, ...rest] = base.split(".");
	return (
		rest.length === 0 &&
		SECOND_LEVEL_LABELS.has(first ?? "") &&
		/^[a-z]{2}$/.test(second ?? "")
	);
}

export function domainRefusal(p: DomainPattern): string | null {
	if (isIpLikeHost(p.base)) return REFUSE_IP;
	if (p.wildcard && isSuffixWildcard(p.base)) return REFUSE_SUFFIX;
	return null;
}

export function parseDomainShape(raw: string): DomainPattern | null {
	let v = cleanInput(raw);
	if (!v) return null;
	if (v.startsWith("*") && !v.startsWith("*.")) v = `*.${v.slice(1)}`;
	const wildcard = v.startsWith("*.");
	const base = wildcard ? v.slice(2) : v;
	const labels = base.split(".");
	if (labels.length < 2) return null;
	if (!labels.every((l) => LABEL.test(l))) return null;
	return { wildcard, base, display: wildcard ? `*.${base}` : base };
}

export function parseDomainInput(raw: string): DomainPattern | null {
	const p = parseDomainShape(raw);
	return p !== null && domainRefusal(p) === null ? p : null;
}

export function domainInputRefusal(raw: string): string | null {
	const p = parseDomainShape(raw);
	return p === null ? null : domainRefusal(p);
}

export function invalidDomainMessage(raw: string): string {
	return domainInputRefusal(raw) ?? `invalid domain: ${raw}`;
}

function escapeRegexLiteral(s: string): string {
	return s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

export function buildUrlRegex(p: DomainPattern): string {
	const sub = p.wildcard ? RE_WILDCARD : "";
	return `${RE_PREFIX}${sub}${escapeRegexLiteral(p.base)}${RE_SUFFIX}`;
}

export function escapeRulesValue(s: string): string {
	return s.replace(/\\/g, "\\\\").replace(/"/g, '\\"');
}

export function ruleIdForDomain(p: DomainPattern): string {
	const slug = p.base.replace(/[^a-z0-9_-]+/g, "-").replace(/^-+|-+$/g, "");
	return `allow-domain-${p.wildcard ? "wild-" : ""}${slug}`;
}

export function buildCommandUrlRegex(p: DomainPattern): string {
	const sub = p.wildcard ? RE_WILDCARD : "";
	return `https?://${sub}${escapeRegexLiteral(p.base)}${RE_CMD_SUFFIX}`;
}

export function buildOtherHostRegex(p: DomainPattern): string {
	const sub = p.wildcard ? RE_WILDCARD : "";
	return `://(?!${sub}${escapeRegexLiteral(p.base)}${RE_CMD_SUFFIX})`;
}

export function buildTokenRegex(p: DomainPattern): string {
	const sub = p.wildcard ? RE_WILDCARD : "";
	return ` (?!-)(?!https?://${sub}${escapeRegexLiteral(p.base)}${RE_CMD_SUFFIX})[^ ]`;
}

export function buildWidenedTokenRegex(p: DomainPattern): string {
	const sub = p.wildcard ? RE_WILDCARD : "";
	return ` (?!-)(?!https?://${sub}${escapeRegexLiteral(p.base)}${RE_CMD_SUFFIX})(?!(?:clone|fetch|ls-remote)(?: |$))[^ ]`;
}

export const DOMAIN_ALLOW_PRIORITY = 70;
export const DOMAIN_ALLOW_OVERRIDE_PRIORITY = 110;

export interface DomainRuleOptions {
	override?: boolean;
	widened?: boolean;
}

export function rulesBlockForDomain(
	p: DomainPattern,
	opts: DomainRuleOptions = {},
): string {
	const id = ruleIdForDomain(p);
	const urlRegex = escapeRulesValue(buildUrlRegex(p));
	const cmdRegex = escapeRulesValue(buildCommandUrlRegex(p));
	const otherHostRegex = escapeRulesValue(buildOtherHostRegex(p));
	const w = opts.widened === true;
	const anchorRegex = escapeRulesValue(
		w ? WIDENED_ANCHOR_REGEX : COMMAND_ANCHOR_REGEX,
	);
	const metaRegex = escapeRulesValue(
		w ? WIDENED_META_GUARD_REGEX : COMMAND_META_GUARD_REGEX,
	);
	const flagRegex = escapeRulesValue(
		w ? WIDENED_FLAG_GUARD_REGEX : COMMAND_FLAG_GUARD_REGEX,
	);
	const tokenRegex = escapeRulesValue(
		w ? buildWidenedTokenRegex(p) : buildTokenRegex(p),
	);
	const extraClause = w
		? ` AND command NOT REGEX "${escapeRulesValue(WIDENED_SUBCOMMAND_WORD_GUARD_REGEX)}"`
		: "";
	const priority = opts.override
		? DOMAIN_ALLOW_OVERRIDE_PRIORITY
		: DOMAIN_ALLOW_PRIORITY;
	const scope = p.wildcard ? `${p.base} and its subdomains` : p.display;
	const tier = opts.override ? " (override)" : "";
	return [
		`rule ${id} {`,
		"  enabled true",
		`  priority ${priority}`,
		"  severity info",
		"  ALLOW any",
		`  IF input.url REGEX "${urlRegex}" OR command REGEX "${cmdRegex}" AND command REGEX "${anchorRegex}" AND command NOT REGEX "${escapeRulesValue(SHELL_CHAIN_GUARD_REGEX)}" AND command NOT REGEX "${metaRegex}" AND command NOT REGEX "${flagRegex}" AND command NOT REGEX "${otherHostRegex}" AND command NOT REGEX "${tokenRegex}"${extraClause}`,
		`  MESSAGE "Allowed ${scope}${tier} - added from the dashboard."`,
		"}",
		"",
	].join("\n");
}

export function normalizeLegacyDomain(value: string): string {
	return String(value || "")
		.trim()
		.replace(/^https?:\/\//i, "")
		.split(/[/\s?#]/)[0]!
		.toLowerCase();
}

export function displayFromRegexValue(value: string): string | null {
	const suffix = [RE_SUFFIX, RE_SUFFIX_LEGACY].find((x) => value.endsWith(x));
	if (!value.startsWith(RE_PREFIX) || suffix === undefined) return null;
	let body = value.slice(RE_PREFIX.length, value.length - suffix.length);
	let wildcard = false;
	if (body.startsWith(RE_WILDCARD)) {
		wildcard = true;
		body = body.slice(RE_WILDCARD.length);
	}
	const base = body.replace(/\\(.)/g, "$1");
	if (!base) return null;
	return wildcard ? `*.${base}` : base;
}

function isDomainCondition(c: RuleConditionLike): boolean {
	if (c.negate) return false;
	return c.field === "url" || c.field === "host" || c.field === "input.url";
}

function displayFromCondition(c: RuleConditionLike): string {
	const d =
		c.operator === "REGEX"
			? displayFromRegexValue(c.value)
			: normalizeLegacyDomain(c.value);
	return d || "";
}

export function displayFromRule(rule: RuleLike): string {
	for (const g of rule.groups ?? []) {
		for (const c of g.conditions ?? []) {
			if (!isDomainCondition(c)) continue;
			const d = displayFromCondition(c);
			if (d) return d;
		}
	}
	return "";
}

export function webFetchHost(p: DomainPattern): string {
	return p.base;
}
