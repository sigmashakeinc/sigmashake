import {
	ACTION_ITEMS,
	NAV_ITEMS,
	type PaletteItem,
	visiblePaletteItems,
} from "./commands";
import { getAction, isActionId } from "./voice-actions";

interface SpeechRecognitionAlternativeLike {
	transcript: string;
	confidence: number;
}
interface SpeechRecognitionResultLike {
	readonly length: number;
	isFinal: boolean;
	[index: number]: SpeechRecognitionAlternativeLike;
}
interface SpeechRecognitionResultListLike {
	readonly length: number;
	[index: number]: SpeechRecognitionResultLike;
}
export interface SpeechRecognitionEventLike {
	resultIndex: number;
	results: SpeechRecognitionResultListLike;
}
export interface SpeechRecognitionErrorEventLike {
	error: string;
	message?: string;
}
export interface SpeechRecognitionLike {
	lang: string;
	continuous: boolean;
	interimResults: boolean;
	maxAlternatives: number;
	start(): void;
	stop(): void;
	abort(): void;
	onresult: ((e: SpeechRecognitionEventLike) => void) | null;
	onerror: ((e: SpeechRecognitionErrorEventLike) => void) | null;
	onend: (() => void) | null;
	onstart: (() => void) | null;
	onspeechend: (() => void) | null;
}
type SpeechRecognitionCtor = new () => SpeechRecognitionLike;

declare global {
	interface Window {
		SpeechRecognition?: SpeechRecognitionCtor;
		webkitSpeechRecognition?: SpeechRecognitionCtor;
	}
}

export function speechRecognitionCtor(): SpeechRecognitionCtor | null {
	return window.SpeechRecognition ?? window.webkitSpeechRecognition ?? null;
}

export function isRecognitionSupported(): boolean {
	return speechRecognitionCtor() !== null;
}

export function isSynthesisSupported(): boolean {
	return typeof window !== "undefined" && "speechSynthesis" in window;
}

export function prefersReducedMotion(): boolean {
	try {
		return window.matchMedia("(prefers-reduced-motion: reduce)").matches;
	} catch {
		return false;
	}
}

let cachedVoice: SpeechSynthesisVoice | null = null;

function pickVoice(): SpeechSynthesisVoice | null {
	if (!isSynthesisSupported()) return null;
	if (cachedVoice) return cachedVoice;
	const voices = window.speechSynthesis.getVoices();
	if (voices.length === 0) return null;
	const en = voices.filter((v) => v.lang.toLowerCase().startsWith("en"));
	const pool = en.length > 0 ? en : voices;
	const preferred = pool.find((v) =>
		/google|samantha|daniel|aria|natural|neural/i.test(v.name),
	);
	cachedVoice = preferred ?? pool[0] ?? null;
	return cachedVoice;
}

export function speak(
	text: string,
	opts: { muted?: boolean; onEnd?: () => void } = {},
): void {
	const done = opts.onEnd;
	if (opts.muted || !isSynthesisSupported() || !text) {
		done?.();
		return;
	}
	try {
		const synth = window.speechSynthesis;
		synth.cancel();
		const u = new SpeechSynthesisUtterance(text);
		const v = pickVoice();
		if (v) u.voice = v;
		u.rate = 1.05;
		u.pitch = 1.0;
		u.volume = 1.0;
		if (done) {
			u.onend = () => done();
			u.onerror = () => done();
		}
		synth.speak(u);
	} catch {
		done?.();
	}
}

export function stopSpeaking(): void {
	if (!isSynthesisSupported()) return;
	try {
		window.speechSynthesis.cancel();
	} catch {}
}

export function warmVoices(): void {
	if (!isSynthesisSupported()) return;
	try {
		pickVoice();
		window.speechSynthesis.addEventListener?.("voiceschanged", () => {
			cachedVoice = null;
			pickVoice();
		});
	} catch {}
}

export type VoiceIntent =
	| { kind: "nav"; item: PaletteItem }
	| { kind: "action"; item: PaletteItem }
	| { kind: "rule"; ruleText: string }
	| { kind: "rule-mutation"; text: string }
	| {
			kind: "control";
			control: "stop" | "cancel" | "confirm" | "discard" | "overwrite" | "help";
	  }
	| { kind: "unknown"; transcript: string };

export type VoiceSlots = Record<string, string | number | boolean>;

export type VoiceResolution =
	| { kind: "nav"; item: PaletteItem }
	| { kind: "action"; item: PaletteItem }
	| { kind: "rule"; ruleText: string }
	| { kind: "rule-mutation"; text: string }
	| {
			kind: "control";
			control: "stop" | "cancel" | "confirm" | "discard" | "overwrite" | "help";
	  }
	| {
			kind: "action-catalog";
			actionId: string;
			title: string;
			slots: VoiceSlots;
			destructive: boolean;
	  }
	| {
			kind: "disambiguation";
			question: string;
			options: Array<{ actionId: string; title: string; slots: VoiceSlots }>;
	  }
	| { kind: "unknown"; transcript: string };

const STOPWORDS = new Set([
	"the","a","an","to","go","goto","open","show","me","my","please","take",
	"navigate","jump","switch","bring","up","page","screen","view","let","lets",
	"hey","sigmashake","shake","assistant","navi","can","you","i","want",
	"would","like","of","for","from","and","on","into","tab","section","over",
	"there","now","then","just","gimme","give","get","head",
]);

const SYNONYMS: Record<string, string[]> = {
	"nav:/": ["home", "insights", "dashboard", "overview", "main"],
	"nav:/terminal": ["terminal", "shell", "console", "tty", "pty"],
	"nav:/approvals": ["approvals", "approval", "pending", "queue", "decisions"],
	"nav:/rules": ["rules", "rule", "policy", "policies"],
	"nav:/hub": ["hub", "marketplace", "rulesets"],
	"nav:/audit": ["audit", "activity", "log", "logs", "history"],
	"nav:/agents": ["agents", "agent", "adapters", "clients"],
	"nav:/graph": ["graph", "chart", "timeline"],
	"nav:/sessions": ["sessions", "session", "transcripts"],
	"nav:/observability": ["observability", "metrics", "telemetry", "latency"],
	"nav:/monitor": ["monitor", "watch", "tail", "live"],
	"nav:/notifications": ["notifications", "notification", "alerts", "inbox"],
	"nav:/plugins": ["plugins", "plugin", "extensions", "marketplace"],
	"nav:/setup": ["setup", "wizard", "onboarding", "install"],
	"nav:/profile": ["profile", "settings", "account"],
	"nav:/debug": ["debug", "inspector", "internals"],
	"nav:/support": ["support", "help", "ticket", "feedback"],
	"nav:/config-guard": ["config", "configuration"],
	"nav:/memory-guard": ["memory"],
	"nav:/spending-limits": ["spending", "budget", "cost", "money"],
	"nav:/guardrails": ["guardrails", "guardrail", "posture", "protections"],
	"nav:/checklist": ["checklist", "tasks", "steps"],
	"nav:/try": ["sandbox", "playground", "simulator"],
	"nav:/backup": ["backup", "export", "import", "restore", "snapshot"],
	"nav:/persistence": ["persistence", "autostart", "startup"],
	"nav:/publish-plugin": ["publish"],
	"nav:/hub/connect": ["connect"],
	"nav:/hub/publish": ["publish"],
	"act:mode:ask": ["ask"],
	"act:mode:allow": ["allow", "allowing"],
	"act:mode:deny": ["deny", "panic", "lockdown"],
	"act:rules:sync": ["sync"],
	"act:rules:reload": ["reload", "refresh"],
	"act:plugins:reload": ["plugins"],
	"act:hard-reload": ["reload", "dashboard"],
	"act:theme:toggle": ["theme", "dark", "light"],
	"act:copy-url": ["copy", "url", "link"],
	"act:docs:open": ["docs", "documentation"],
	"act:hub:open": ["hub"],
};

function singular(w: string): string {
	return w.length > 3 && w.endsWith("s") ? w.slice(0, -1) : w;
}

function tokenize(text: string): string[] {
	return text
		.toLowerCase()
		.replace(/[^a-z0-9\s-]/g, " ")
		.split(/\s+/)
		.filter(Boolean)
		.map(singular);
}

function strongLabelWords(label: string): string[] {
	return tokenize(label).filter(
		(w) => w.length >= 2 && !STOPWORDS.has(w) && w !== "set",
	);
}

function pathTailWord(hint: string): string | null {
	const tail = hint.startsWith("/") ? hint.slice(1) : "";
	return tail && /^[a-z]+$/.test(tail) ? singular(tail) : null;
}

function significantWords(it: PaletteItem): {
	strong: Set<string>;
	weak: Set<string>;
} {
	const strong = new Set<string>(strongLabelWords(it.label));
	const tailWord = pathTailWord(it.hint);
	if (tailWord) strong.add(tailWord);
	const weak = new Set<string>(
		tokenize(it.keywords ?? "").filter((w) => w.length >= 2),
	);
	for (const w of SYNONYMS[it.id] ?? []) strong.add(singular(w));
	for (const w of strong) weak.delete(w);
	return { strong, weak };
}

const RULE_TRIGGERS =
	/\b(block|blocks|deny|denies|denied|forbid|forbids|prevent|prevents|disallow|warn|allow only|ask before|require)\b/;
const RULE_PREFIX =
	/^(create|add|make|write|new|draft|set up|setup)\s+(a\s+|an\s+)?(rule|guardrail|policy)\b/;

const RULE_NOUN = /\b(rule|rules|guardrail|guardrails|policy|policies)\b/;
const MUTATION_VERB =
	/\b(delete|remove|drop|disable|deactivate|turn off|enable|activate|turn on|re-?enable|change|set|make|switch)\b/;
const EXCEPTION_PHRASE =
	/\badd (an? )?exception\b|\b(except|whitelist)\b|\ballow\s+\S.*\s(?:in|for|on)\s+.+\b(rule|guardrail|policy)\b|\bdon'?t\s+(block|fire|flag)\b/;

function looksLikeRuleMutation(s: string): boolean {
	return EXCEPTION_PHRASE.test(s) || (MUTATION_VERB.test(s) && RULE_NOUN.test(s));
}

function stripRulePrefix(text: string): string {
	return text
		.replace(RULE_PREFIX, "")
		.replace(/^\s*(that|which|to|saying)\s+/i, "")
		.trim();
}

type ControlName = Extract<VoiceIntent, { kind: "control" }>["control"];

const CONTROL_PHRASES: ReadonlyArray<readonly [RegExp, ControlName]> = [
	[/^(stop|stop listening|cancel listening|that's all|thats all|nevermind|never mind)$/, "stop"],
	[/^(cancel|discard|forget it|scratch that)$/, "cancel"],
	[/^(save|save it|yes|confirm|do it|apply)$/, "confirm"],
	[/^(overwrite|replace|replace it)$/, "overwrite"],
	[/^(no|don't|dont|stop that)$/, "discard"],
	[/^(help|what can you do|commands|options)$/, "help"],
];

function controlWordOf(lower: string): ControlName | null {
	return CONTROL_PHRASES.find(([re]) => re.test(lower))?.[1] ?? null;
}

interface PaletteCandidate {
	kind: "nav" | "action";
	item: PaletteItem;
}

function paletteCandidates(): PaletteCandidate[] {
	return [
		...visiblePaletteItems(NAV_ITEMS).map((item) => ({
			kind: "nav" as const,
			item,
		})),
		...visiblePaletteItems(ACTION_ITEMS).map((item) => ({ kind: "action" as const, item })),
	];
}

function overlapScore(
	strong: Set<string>,
	weak: Set<string>,
	wordSet: Set<string>,
): number {
	let s = 0;
	for (const w of strong) if (wordSet.has(w)) s += 3;
	for (const w of weak) if (wordSet.has(w)) s += 1;
	return s;
}

function bestPaletteMatch(
	wordSet: Set<string>,
): { cand: PaletteCandidate; score: number } | null {
	let best: PaletteCandidate | null = null;
	let bestScore = 0;
	for (const cand of paletteCandidates()) {
		const { strong, weak } = significantWords(cand.item);
		const s = overlapScore(strong, weak, wordSet);
		if (s > bestScore) {
			bestScore = s;
			best = cand;
		}
	}
	return best ? { cand: best, score: bestScore } : null;
}

function ruleIntentOf(lower: string, raw: string): VoiceIntent | null {
	if (looksLikeRuleMutation(lower) && !/\bmode\b/.test(lower)) {
		return { kind: "rule-mutation", text: raw };
	}

	if (
		(RULE_PREFIX.test(lower) || RULE_TRIGGERS.test(lower)) &&
		!/\bmode\b/.test(lower)
	) {
		const ruleText = stripRulePrefix(raw);
		if (ruleText.length >= 4) return { kind: "rule", ruleText };
	}
	return null;
}

export function matchVoiceCommand(transcript: string): VoiceIntent {
	const raw = transcript.trim();
	if (!raw) return { kind: "unknown", transcript: raw };
	const lower = raw.toLowerCase();
	const words = tokenize(raw);
	const wordSet = new Set(words);

	if (words.length <= 3) {
		const control = controlWordOf(lower);
		if (control) return { kind: "control", control };
	}

	const ruleIntent = ruleIntentOf(lower, raw);
	if (ruleIntent) return ruleIntent;

	const best = bestPaletteMatch(wordSet);

	if (best && best.score >= 3) return { kind: best.cand.kind, item: best.cand.item };

	return { kind: "unknown", transcript: raw };
}

const NUMBER_WORDS: Record<string, number> = {
	zero: 0, one: 1, two: 2, three: 3, four: 4, five: 5, six: 6, seven: 7,
	eight: 8, nine: 9, ten: 10, eleven: 11, twelve: 12, thirteen: 13,
	fourteen: 14, fifteen: 15, sixteen: 16, seventeen: 17, eighteen: 18,
	nineteen: 19, twenty: 20, thirty: 30, forty: 40, fifty: 50, sixty: 60,
	ninety: 90, hundred: 100,
};

function parseNumberPhrase(s: string): number | undefined {
	const trimmed = s.trim().toLowerCase();
	if (/^\d+$/.test(trimmed)) return parseInt(trimmed, 10);
	const parts = trimmed.split(/[\s-]+/).filter(Boolean);
	let total = 0;
	let any = false;
	for (const p of parts) {
		if (/^\d+$/.test(p)) {
			total += parseInt(p, 10);
			any = true;
		} else if (p in NUMBER_WORDS) {
			const n = NUMBER_WORDS[p]!;
			if (n === 100 && total > 0) total *= 100;
			else total += n;
			any = true;
		} else if (any) {
			break;
		}
	}
	return any ? total : undefined;
}

function extractDurationMs(s: string): number | undefined {
	const lower = s.toLowerCase();
	const m = lower.match(
		/\bfor\s+(an?\s+|\d+\s+|[a-z\s-]+?\s+)?(second|seconds|sec|secs|minute|minutes|min|mins|hour|hours|hr|hrs)\b/,
	);
	if (!m) return undefined;
	const unit = m[2]!;
	let qtyRaw = (m[1] ?? "").trim();
	let qty: number;
	if (qtyRaw === "" || qtyRaw === "a" || qtyRaw === "an") qty = 1;
	else qty = parseNumberPhrase(qtyRaw) ?? 1;
	const perUnit = /^h/.test(unit) ? 3_600_000 : /^m/.test(unit) ? 60_000 : 1_000;
	const ms = qty * perUnit;
	return ms > 0 ? ms : undefined;
}

function extractOnOff(s: string): boolean | undefined {
	const lower = s.toLowerCase();
	if (/\b(off|disable|disabled|deactivate|turn off|stop|no longer|unset)\b/.test(lower))
		return false;
	if (/\b(on|enable|enabled|activate|turn on|resume|reactivate)\b/.test(lower))
		return true;
	return undefined;
}

function extractDecision(s: string): string | undefined {
	const lower = s.toLowerCase();
	if (/\ballow(s|ed|ing)?\b/.test(lower)) return "allow";
	if (/\b(deny|denied|denies|denying|block(s|ed|ing)?)\b/.test(lower))
		return "deny";
	if (/\bask(s|ed|ing)?\b/.test(lower)) return "ask";
	if (/\blog(s|ged|ging)?\b/.test(lower)) return "log";
	return undefined;
}

function extractSeverity(s: string): string | undefined {
	const lower = s.toLowerCase();
	if (/\b(error|critical|severe)\b/.test(lower)) return "error";
	if (/\b(warn|warning|caution)\b/.test(lower)) return "warning";
	if (/\b(info|informational|notice)\b/.test(lower)) return "info";
	return undefined;
}

function extractWhich(s: string): string | undefined {
	const lower = s.toLowerCase();
	if (/\b(all|every|everything)\b/.test(lower)) return "all";
	if (/\b(last|latest|most recent|newest)\b/.test(lower)) return "last";
	if (/\b(first|top|next|oldest)\b/.test(lower)) return "first";
	return undefined;
}

const TARGET_BOUNDARY = new Set([
	"rule", "rules", "ruleset", "rulesets", "plugin", "plugins", "adapter",
	"adapters", "from", "the", "to", "and", "please", "now",
]);

function extractQuotedSpan(s: string): string | undefined {
	const m = s.match(/"([^"]+)"|'([^']+)'|`([^`]+)`/);
	return m ? (m[1] ?? m[2] ?? m[3]) : undefined;
}

const LEADING_ARTICLES = new Set(["the", "a", "an"]);

function takeTargetWords(rest: string, maxWords: number): string[] {
	const toks = rest.split(/\s+/).filter(Boolean);
	const taken: string[] = [];
	for (const tok of toks) {
		const bare = tok.replace(/[^\w.@/-]/g, "").toLowerCase();
		if (taken.length === 0 && LEADING_ARTICLES.has(bare)) continue;
		if (taken.length > 0 && TARGET_BOUNDARY.has(bare)) break;
		const clean = tok.replace(/[^\w.@/-]/g, "");
		if (clean) taken.push(clean);
		if (taken.length >= maxWords) break;
	}
	return taken;
}

function extractAfter(s: string, keywords: string[], maxWords = 3): string | undefined {
	const quoted = extractQuotedSpan(s);
	if (quoted) return quoted;
	const lower = s.toLowerCase();
	for (const kw of keywords) {
		const re = new RegExp(`\\b${kw}\\b`);
		const m = re.exec(lower);
		if (!m) continue;
		const rest = s.slice(m.index + m[0].length).trim();
		const taken = takeTargetWords(rest, maxWords);
		if (taken.length > 0) return taken.join(" ");
	}
	return undefined;
}

function extractRuleId(s: string): string | undefined {
	const quoted = extractQuotedSpan(s);
	if (quoted) return quoted;
	const kebab = s.match(/\b([a-z][a-z0-9]*(?:-[a-z0-9]+)+)\b/i);
	if (kebab) return kebab[1];
	return extractAfter(s, ["rule", "the rule"], 2);
}

interface ActionMatch {
	actionId: string;
	slots: VoiceSlots;
	weight: number;
}

type ActionMatcher = (lower: string, raw: string) => ActionMatch | null;

function hit(actionId: string, slots: VoiceSlots, weight: number): ActionMatch {
	return { actionId, slots, weight };
}

const DISAMBIGUATION_MARGIN = 0;

const PLUGIN_VERBS: ReadonlyArray<readonly [RegExp, string]> = [
	[/\buninstall\b/, "uninstall"],
	[/\binstall\b/, "install"],
	[/\b(update|upgrade)\b/, "update"],
	[/\b(enable|turn on)\b/, "enable"],
	[/\b(disable|turn off)\b/, "disable"],
];

const PLUGIN_ACTION_IDS: Record<string, string> = {
	install: "plugin.install",
	uninstall: "plugin.uninstall",
	update: "plugin.update",
	enable: "plugin.enable",
	disable: "plugin.disable",
};

function matchPluginAction(l: string, raw: string): ActionMatch | null {
	if (!/\bplugins?\b/.test(l)) return null;
	const verb = PLUGIN_VERBS.find(([re]) => re.test(l))?.[1];
	if (!verb) {
		return /\b(reload|refresh)\b.*\bregistry\b/.test(l) || /\breload plugins\b/.test(l)
			? hit("plugin.reload", {}, 10)
			: null;
	}
	const id = extractAfter(raw, [
		"plugin", `${verb} the`, `${verb}`, "the",
	], 2);
	if (!id) return null;
	return hit(PLUGIN_ACTION_IDS[verb]!, { id }, 10);
}

const ACTION_GRAMMAR: ActionMatcher[] = [
	(l) =>
		/\b(panic|lockdown|lock it down|deny everything|deny every|block everything|block every tool)\b/.test(l)
			? { actionId: "mode.panic", slots: {}, weight: 12 }
			: null,
	(l) =>
		/\b(uninstall everything|factory reset|wipe ssg|nuke ssg|reset to factory)\b/.test(l)
			? { actionId: "app.uninstall", slots: {}, weight: 12 }
			: null,
	(l) =>
		/\b(resume|turn protection back on|back to normal|protection on)\b/.test(l) &&
		!/\bself|config|memory|rule[- ]?write|sleep|banner\b/.test(l)
			? { actionId: "mode.resume", slots: {}, weight: 8 }
			: null,

	(l) => {
		if (!/\bmode\b/.test(l)) return null;
		let mode: string | undefined;
		if (/\bsoft\b/.test(l)) mode = "soft";
		else if (/\baudit\b/.test(l)) mode = "audit";
		else if (/\ballow\b/.test(l)) mode = "allow";
		else if (/\b(deny|block)\b/.test(l)) mode = "deny";
		else if (/\b(off|disable)\b/.test(l)) mode = "off";
		else if (/\b(on|enable|ask)\b/.test(l)) mode = "on";
		if (!mode) return null;
		const slots: VoiceSlots = { mode };
		const forMs = extractDurationMs(l);
		if (forMs) slots.forMs = forMs;
		return { actionId: "mode.set", slots, weight: 9 };
	},

	(l) => {
		if (!/\bconfig(uration)? guard\b/.test(l)) return null;
		if (/\b(detect|prevent)\b/.test(l)) {
			const mode = /\bprevent\b/.test(l) ? "prevent" : "detect";
			const slots: VoiceSlots = { mode };
			return { actionId: "guard.config.mode.set", slots, weight: 11 };
		}
		const on = extractOnOff(l);
		if (on === undefined) return null;
		return {
			actionId: on ? "guard.config.enable" : "guard.config.disable",
			slots: {},
			weight: 11,
		};
	},
	(l) => {
		if (!/\bmemory guard\b/.test(l)) return null;
		if (/\b(detect|prevent)\b/.test(l)) {
			const mode = /\bprevent\b/.test(l) ? "prevent" : "detect";
			const slots: VoiceSlots = { mode };
			return { actionId: "guard.memory.mode.set", slots, weight: 11 };
		}
		const on = extractOnOff(l);
		if (on === undefined) return null;
		return {
			actionId: on ? "guard.memory.enable" : "guard.memory.disable",
			slots: {},
			weight: 11,
		};
	},

	(l) => {
		if (!/\bself[- ]?protect(ion)?\b/.test(l) && !/\bprotect ssg\b/.test(l))
			return null;
		const on = extractOnOff(l);
		if (on === undefined) return null;
		return { actionId: "posture.selfprotect.set", slots: { on }, weight: 11 };
	},
	(l) => {
		if (!/\bsleep( mode| at night)?\b/.test(l)) return null;
		if (!/\bsleep\b/.test(l)) return null;
		const on = extractOnOff(l) ?? true;
		const slots: VoiceSlots = { on };
		const forMs = extractDurationMs(l);
		if (forMs) slots.forMs = forMs;
		return { actionId: "posture.sleepmode.set", slots, weight: 10 };
	},
	(l) => {
		if (!/\brule[- ]?write\b/.test(l) && !/\block the rules\b/.test(l)) return null;
		let on = extractOnOff(l);
		if (/\block the rules\b/.test(l)) on = true;
		if (on === undefined) return null;
		return { actionId: "posture.rulewrite.set", slots: { on }, weight: 11 };
	},
	(l) => {
		if (!/\b(autostart|auto[- ]?start|launch on (start|boot|login)|persistence)\b/.test(l))
			return null;
		const on = extractOnOff(l);
		if (on === undefined) return null;
		return { actionId: "posture.autostart.set", slots: { on }, weight: 10 };
	},
	(l) => {
		if (!/\bask[- ]?mode\b/.test(l) && !/\broute asks?\b/.test(l)) return null;
		const mode = /\bdashboard\b/.test(l)
			? "dashboard"
			: /\bnative\b/.test(l)
				? "native"
				: undefined;
		if (!mode) return null;
		return { actionId: "posture.askmode.set", slots: { mode }, weight: 11 };
	},
	(l) => {
		if (!/\b(session ?start )?banner\b/.test(l)) return null;
		let on = extractOnOff(l);
		if (/\bhide (the )?banner\b/.test(l)) on = false;
		if (/\bshow (the )?banner\b/.test(l)) on = true;
		if (on === undefined) return null;
		return { actionId: "posture.sessionbanner.set", slots: { on }, weight: 10 };
	},

	(l) => {
		if (/\balways\b/.test(l) && /\ballow\b/.test(l)) {
			const slots: VoiceSlots = {};
			const which = extractWhich(l);
			if (which && which !== "all") slots.which = which;
			return { actionId: "approval.alwaysAllow", slots, weight: 11 };
		}
		if (/\balways\b/.test(l) && /\b(deny|block)\b/.test(l)) {
			const slots: VoiceSlots = {};
			const which = extractWhich(l);
			if (which && which !== "all") slots.which = which;
			return { actionId: "approval.alwaysDeny", slots, weight: 11 };
		}
		return null;
	},
	(l) => {
		const isApprove = /\bapprove\b/.test(l);
		const isDeny = /\b(deny|reject)\b/.test(l) || /\bblock the pending\b/.test(l);
		const pendingCue = /\b(pending|approval|request|tool call|the call|this call)\b/.test(l);
		if (!isApprove && !(isDeny && pendingCue)) return null;
		const slots: VoiceSlots = {};
		const which = extractWhich(l);
		if (which) slots.which = which;
		const tool = extractAfter(l, ["the pending", "approve the", "deny the"], 1);
		if (tool && !["first", "last", "all", "one"].includes(tool.toLowerCase()))
			slots.tool = tool;
		return {
			actionId: isApprove ? "approval.approve" : "approval.deny",
			slots,
			weight: 8,
		};
	},

	(l) => {
		if (/\b(enable|turn on)\b.*\ball (the )?rules\b/.test(l) || /\benable all rules\b/.test(l))
			return { actionId: "rule.bulk.enableAll", slots: {}, weight: 11 };
		if (/\b(disable|turn off)\b.*\ball (the )?rules\b/.test(l) || /\bdisable all rules\b/.test(l))
			return { actionId: "rule.bulk.disableAll", slots: {}, weight: 11 };
		if (/\buninstall all rules\b/.test(l) || /\bremove (all|every) rules?\b/.test(l))
			return { actionId: "rule.bulk.uninstallAll", slots: {}, weight: 11 };
		return null;
	},
	(l) =>
		/\bsync (the )?rules?( files)?\b/.test(l) || /\bsync rule files\b/.test(l)
			? { actionId: "rule.sync", slots: {}, weight: 9 }
			: null,
	(l) =>
		/\b(force[- ]?)?reload (the )?rules?\b/.test(l)
			? { actionId: "rule.reload", slots: {}, weight: 9 }
			: null,
	(l) => {
		if (!/\b(focus|show me|jump to|highlight)\b/.test(l) || !/\brule\b/.test(l))
			return null;
		const id = extractRuleId(l);
		if (!id) return null;
		return hit("rule.focus", { id }, 9);
	},

	(l, raw) => {
		if (!/\bruleset\b/.test(l) && !/\bfrom the hub\b/.test(l)) return null;
		const install = /\b(install|add|get)\b/.test(l);
		const uninstall = /\b(uninstall|remove|delete)\b/.test(l);
		if (!install && !uninstall) return null;
		const id = extractAfter(raw, ["ruleset", "install the", "uninstall the", "remove the", "add the"], 2);
		if (!id) return null;
		return {
			actionId: uninstall ? "hub.uninstall" : "hub.install",
			slots: { id },
			weight: 10,
		};
	},
	matchPluginAction,
	(l, raw) => {
		if (!/\badapter\b/.test(l) && !/\bactive agent\b/.test(l)) return null;
		if (/\b(pin|make .* active|set active|active agent)\b/.test(l)) {
			const id = extractAfter(raw, ["pin the", "make", "adapter"], 1);
			if (!id) return null;
			return hit("adapter.setActive", { id }, 9);
		}
		if (/\binstall\b/.test(l)) {
			const id = extractAfter(raw, ["install the", "the"], 1);
			const projectDir = extractAfter(raw, ["in", "into", "at"], 2);
			if (!id || !projectDir) return null;
			return hit("adapter.install", { id, projectDir }, 9);
		}
		return null;
	},

	(l) => {
		if (!/\b(prune|clear old|trim)\b/.test(l) || !/\baudit\b/.test(l)) return null;
		const slots: VoiceSlots = {};
		const days = (() => {
			const m = l.match(/older than\s+([a-z0-9\s-]+?)\s+days?\b/);
			if (m) return parseNumberPhrase(m[1]!);
			return undefined;
		})();
		if (days !== undefined) slots.olderThanDays = days;
		return { actionId: "audit.prune", slots, weight: 11 };
	},
	(l, raw) => {
		if (!/\baudit\b/.test(l)) return null;
		if (!/\b(filter|show|for|by)\b/.test(l)) return null;
		const slots: VoiceSlots = {};
		const decision = extractDecision(l.replace(/\baudit log\b/g, "audit"));
		if (decision) slots.decision = decision;
		const tool = extractAfter(raw, ["by tool", "for tool"], 1);
		const byTool = tool ?? extractAfter(raw, ["by", "tool"], 1);
		if (byTool && extractDecision(byTool) === undefined && byTool.toLowerCase() !== "decisions")
			slots.tool = byTool;
		const rule = extractAfter(raw, ["for rule", "rule"], 1);
		if (rule) slots.rule = rule;
		if (Object.keys(slots).length === 0) return null;
		return hit("audit.filter", slots, 7);
	},
	(l) =>
		/\b(open|go to)\b.*\b(sandbox|playground)\b/.test(l) ||
		/\btry a tool call\b/.test(l)
			? { actionId: "sandbox.open", slots: {}, weight: 8 }
			: null,
	(_l, raw) => {
		const m = raw.match(/\b(dry[- ]?run|test) a ([a-z]+) (?:call )?that (.+)/i);
		if (!m) return null;
		return hit("sandbox.dryRun", { tool: m[2]!, input: m[3]!.trim() }, 9);
	},

	(l) =>
		/\b(sign out|log out|logout)\b/.test(l)
			? { actionId: "account.signOut", slots: {}, weight: 9 }
			: null,
	(l) =>
		/\b(update now|apply the update|apply update|install the update)\b/.test(l)
			? { actionId: "update.apply", slots: {}, weight: 11 }
			: null,
	(l) =>
		/\bcheck for updates?\b/.test(l) || /\bis there a new version\b/.test(l)
			? { actionId: "update.check", slots: {}, weight: 9 }
			: null,
	(l, raw) => {
		if (!/\btheme\b/.test(l) && !/\b(dark|light) mode\b/.test(l)) return null;
		const named = extractAfter(raw, ["theme to", "the", "use"], 1);
		if (/\b(set|use)\b/.test(l) && named && !/^(dark|light|the)$/i.test(named))
			return hit("app.theme.set", { theme: named }, 9);
		return hit("app.theme.toggle", {}, 7);
	},
	(l) =>
		/\b(bigger text|increase (the )?font|zoom in (the )?text|larger text)\b/.test(l)
			? { actionId: "app.font.increase", slots: {}, weight: 9 }
			: null,
	(l) =>
		/\b(smaller text|decrease (the )?font|zoom out (the )?text)\b/.test(l)
			? { actionId: "app.font.decrease", slots: {}, weight: 9 }
			: null,
	(l) =>
		/\bcopy (the )?(url|link)\b/.test(l)
			? { actionId: "app.copyUrl", slots: {}, weight: 9 }
			: null,
	(l) =>
		/\bhard reload\b/.test(l) || /\brefresh the page\b/.test(l) ||
		/\breload the dashboard\b/.test(l)
			? { actionId: "app.hardReload", slots: {}, weight: 8 }
			: null,
	(l) =>
		/\bopen (the )?docs?\b/.test(l) || /\bshow (the )?documentation\b/.test(l)
			? { actionId: "app.openDocs", slots: {}, weight: 9 }
			: null,
	(l) =>
		/\bopen (the )?hub website\b/.test(l) || /\bbrowse rulesets online\b/.test(l)
			? { actionId: "app.openHub", slots: {}, weight: 9 }
			: null,
];

function matchActionCatalog(raw: string): ActionMatch[] {
	const lower = raw.toLowerCase();
	const hits: ActionMatch[] = [];
	for (const matcher of ACTION_GRAMMAR) {
		const m = matcher(lower, raw);
		if (m && isActionId(m.actionId)) hits.push(m);
	}
	const byId = new Map<string, ActionMatch>();
	for (const h of hits) {
		const prev = byId.get(h.actionId);
		if (!prev || h.weight > prev.weight) byId.set(h.actionId, h);
	}
	return [...byId.values()].sort((a, b) => b.weight - a.weight);
}

function titleFor(actionId: string): string {
	return getAction(actionId)?.title ?? actionId;
}

function destructiveFor(actionId: string): boolean {
	return getAction(actionId)?.destructive === true;
}

const CATALOG_STRONG_WEIGHT = 9;

function packageCatalog(actions: ActionMatch[]): VoiceResolution {
	const top = actions[0]!;
	const second = actions[1];
	if (
		second &&
		top.weight - second.weight <= DISAMBIGUATION_MARGIN &&
		top.actionId !== second.actionId
	) {
		return {
			kind: "disambiguation",
			question: `Did you mean ${titleFor(top.actionId)} or ${titleFor(second.actionId)}?`,
			options: [
				{ actionId: top.actionId, title: titleFor(top.actionId), slots: top.slots },
				{
					actionId: second.actionId,
					title: titleFor(second.actionId),
					slots: second.slots,
				},
			],
		};
	}
	return {
		kind: "action-catalog",
		actionId: top.actionId,
		title: titleFor(top.actionId),
		slots: top.slots,
		destructive: destructiveFor(top.actionId),
	};
}

const RULE_CREATION_BLOCKERS: readonly RegExp[] = [
	/\bmode\b/,
	/\balways\b/,
	/\b(audit|pending|approval)\b/,
	/\b(everything|every tool|the pending|this call|all rules)\b/,
];

function hasStrongCatalogMatch(actions: ActionMatch[]): boolean {
	return actions.length > 0 && actions[0]!.weight >= CATALOG_STRONG_WEIGHT;
}

function resolveControlWord(raw: string, words: string[]): VoiceResolution | null {
	if (words.length > 3) return null;
	const ctl = matchVoiceCommand(raw);
	return ctl.kind === "control" ? ctl : null;
}

function resolveRuleMutation(lower: string, raw: string): VoiceResolution | null {
	if (!looksLikeRuleMutation(lower) || /\bmode\b/.test(lower)) return null;
	const crud = resolveRuleCrud(lower, raw);
	if (crud) return crud;
	return { kind: "rule-mutation", text: raw };
}

function resolveRuleCreation(lower: string, raw: string): VoiceResolution | null {
	const isCreation =
		(RULE_PREFIX.test(lower) || RULE_TRIGGERS.test(lower)) &&
		!RULE_CREATION_BLOCKERS.some((re) => re.test(lower));
	if (!isCreation) return null;
	const ruleText = stripRulePrefix(raw);
	return ruleText.length >= 4 ? { kind: "rule", ruleText } : null;
}

export function resolveVoiceCommand(transcript: string): VoiceResolution {
	const raw = transcript.trim();
	if (!raw) return { kind: "unknown", transcript: raw };
	const lower = raw.toLowerCase();

	const control = resolveControlWord(raw, tokenize(raw));
	if (control) return control;

	const actions = matchActionCatalog(raw);
	if (hasStrongCatalogMatch(actions)) return packageCatalog(actions);

	const mutation = resolveRuleMutation(lower, raw);
	if (mutation) return mutation;

	const created = resolveRuleCreation(lower, raw);
	if (created) return created;

	if (actions.length > 0) return packageCatalog(actions);

	const navIntent = matchVoiceCommand(raw);
	if (navIntent.kind === "nav" || navIntent.kind === "action") return navIntent;

	return { kind: "unknown", transcript: raw };
}

function crudSeverity(scan: string, id: string): VoiceResolution | null {
	if (!/\bseverity\b/.test(scan)) return null;
	const severity = extractSeverity(scan);
	return severity ? mkAction("rule.setSeverity", { id, severity }) : null;
}

function crudPriority(scan: string, id: string): VoiceResolution | null {
	if (!/\bpriority\b/.test(scan)) return null;
	const p = parseNumberPhrase(
		(scan.match(/\bpriority\b[^a-z0-9]*([a-z0-9\s-]+)/)?.[1] ?? "").trim(),
	);
	return p !== undefined ? mkAction("rule.setPriority", { id, priority: p }) : null;
}

function crudDecision(scan: string, id: string): VoiceResolution | null {
	if (!(/\b(change|set)\b/.test(scan) && /\bto\b/.test(scan))) return null;
	const decision = extractDecision(scan);
	return decision ? mkAction("rule.setDecision", { id, decision }) : null;
}

const SIMPLE_CRUD: ReadonlyArray<readonly [RegExp, string]> = [
	[/\b(delete|remove|drop)\b/, "rule.delete"],
	[/\b(disable|deactivate|turn off)\b/, "rule.disable"],
	[/\b(enable|activate|turn on|re-?enable)\b/, "rule.enable"],
];

function resolveRuleCrud(lower: string, raw: string): VoiceResolution | null {
	const id = extractRuleId(raw);
	if (!id) return null;
	const scan = lower.split(id.toLowerCase()).join(" ");

	const specific =
		crudSeverity(scan, id) ?? crudPriority(scan, id) ?? crudDecision(scan, id);
	if (specific) return specific;
	const simple = SIMPLE_CRUD.find(([re]) => re.test(scan));
	return simple ? mkAction(simple[1], { id }) : null;
}

function mkAction(actionId: string, slots: VoiceSlots): VoiceResolution {
	return {
		kind: "action-catalog",
		actionId,
		title: titleFor(actionId),
		slots,
		destructive: destructiveFor(actionId),
	};
}

export function shouldKeepListening(res: VoiceResolution): boolean {
	switch (res.kind) {
		case "unknown":
			return true;
		case "disambiguation":
			return true;
		case "rule":
			return true;
		case "rule-mutation":
			return true;
		case "action-catalog":
			return res.destructive === true;
		case "nav":
			return false;
		case "action":
			return false;
		case "control":
			return false;
		default:
			return false;
	}
}

export function eagerResolution(transcript: string): VoiceResolution | null {
	const res = resolveVoiceCommand(transcript);
	switch (res.kind) {
		case "nav":
		case "action":
			return res;
		case "action-catalog":
			return res.destructive ? null : res;
		case "control":
			return res;
		default:
			return null;
	}
}
