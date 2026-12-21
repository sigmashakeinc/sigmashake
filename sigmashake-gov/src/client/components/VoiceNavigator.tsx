import {
	type Dispatch,
	type SetStateAction,
	useCallback,
	useEffect,
	useRef,
	useState,
} from "react";
import {useBuiltinFeature} from "../hooks/useBuiltinFeatures";
import {ACTION_ITEMS, navigate} from "../lib/commands";
import {assertCallAllowed} from "../lib/whoami";
import {csrfHeaders, csrfToken} from "../lib/csrf";
import {readJsonAny} from "../lib/utils";
import {executeAction, getAction} from "../lib/voice-actions";
import {classifyLeaf} from "../lib/voice-tree";
import type {LeafSlot, VoiceTreeLeaf} from "../lib/voice-tree";
import {ClickSpark, ElectricBorder} from "./bits";
import {VoiceCommandTree} from "./VoiceCommandTree";
import {voiceHotkeyAction} from "./voiceHotkey";
import {
	claimS2S,
	probeS2S,
	S2sSession,
	type ProbeResult,
	type S2sPhase,
} from "../lib/voice-s2s";
import {
	isSynthesisSupported,
	matchVoiceCommand,
	resolveVoiceCommand,
	prefersReducedMotion,
	speak,
	stopSpeaking,
	type VoiceResolution,
	warmVoices,
} from "../lib/voice";

interface SpeechRecognitionAlternativeLike {
	transcript: string;
}
interface SpeechRecognitionResultLike {
	readonly isFinal: boolean;
	readonly length: number;
	[index: number]: SpeechRecognitionAlternativeLike;
}
interface SpeechRecognitionEventLike extends Event {
	resultIndex: number;
	results: ArrayLike<SpeechRecognitionResultLike>;
}
interface SpeechRecognitionLike extends EventTarget {
	continuous: boolean;
	interimResults: boolean;
	start(): void;
	stop(): void;
	abort(): void;
	onresult: ((ev: SpeechRecognitionEventLike) => void) | null;
	onerror: ((ev: Event) => void) | null;
	onend: (() => void) | null;
}
type SpeechRecognitionCtorLike = new () => SpeechRecognitionLike;

export function detectSpeechRecognitionCtor():
	| SpeechRecognitionCtorLike
	| undefined {
	const w = globalThis as unknown as {
		SpeechRecognition?: SpeechRecognitionCtorLike;
		webkitSpeechRecognition?: SpeechRecognitionCtorLike;
	};
	return w.SpeechRecognition ?? w.webkitSpeechRecognition;
}

export const VOICE_FEATURE_ID = "voice-navigator";
const MUTE_KEY = "ssg:voice:muted";

export type Phase =
	| "idle"
	| "warming"
	| "listening"
	| "thinking"
	| "speaking"
	| "acting"
	| "confirm"
	| "error";

type Hint = "mic-denied" | null;

type S2sProbeState = ProbeResult;

export function isS2sAvailable(status: S2sProbeState | null): boolean {
	return status?.kind === "status" && status.status.available === true;
}

const VOICE_ERROR_COPY: Record<string, string> = {
	invalid_configuration:
		"The configured voice endpoint isn't usable. Voice stays off until it's fixed.",
	disabled: "Voice is turned off. Run `ssg voice enable` to turn it back on.",
	direct_credentials_missing:
		"Direct-dial voice is on, but its credentials aren't set.",
	upstream_unconfigured:
		"Voice is unavailable because SigmaShake hasn't provisioned its upstream yet.",
	upstream_unreachable: "The voice upstream can't be reached right now.",
	probe_failed: "The voice upstream can't be reached right now.",
	runtime_unsupported: "This runtime doesn't serve the voice bridge.",
	upstream_unauthorized: "The voice upstream rejected SigmaShake's credentials.",
	upstream_forbidden: "The voice upstream refused this request.",
	upstream_quota: "The voice upstream's quota is exhausted right now.",
	upstream_unavailable:
		"The voice model is waking up or temporarily unavailable. Try again in a moment.",
	upstream_redirected: "The voice upstream redirected unexpectedly.",
	upstream_rejected: "The voice upstream rejected the connection.",
	upstream_dial_failed: "Couldn't reach the voice upstream.",
	upstream_session_error:
		"The voice upstream reported an unexpected session error.",
};

export function s2sUnavailableHint(status: S2sProbeState | null): string {
	if (!status) return "Checking voice status…";
	if (status.kind === "unreachable") return "Voice status unavailable.";
	const st = status.status;
	if (st.available) return "Voice ready.";
	return (
		VOICE_ERROR_COPY[st.unavailableReason ?? ""] ??
		"Voice is unavailable right now."
	);
}

export function openFailureHint(message: string): string {
	switch (message) {
		case "mic_permission_denied":
			return "Microphone access was blocked. Allow the mic for this site, then try again.";
		case "mic_unavailable":
			return "No microphone was available to this browser.";
		case "audio_unavailable":
			return "This browser can't capture audio because Web Audio is unavailable.";
		case "ws_open_failed":
		case "ws_closed":
			return "Couldn't reach the voice bridge. The provisioned voice upstream may be unavailable.";
		default:
			return (
				VOICE_ERROR_COPY[message] ??
				`The provisioned voice session failed to start (${message}).`
			);
	}
}

interface RuleArgs {
	name: string;
	decision: string;
	target: string;
	field: string;
	operator: string;
	severity: string;
	priority: number;
	value: string;
	message: string;
	prompt?: string;
	substitute?: string;
}
interface MatchResponse {
	matched: boolean;
	transcript: string;
	templateId?: string;
	slots?: Record<string, string>;
	missingSlots?: string[];
	args?: RuleArgs;
	preview?: string;
	previewError?: string;
}

interface RuleMutation {
	op:
		| "delete"
		| "disable"
		| "enable"
		| "set-decision"
		| "set-severity"
		| "set-priority"
		| "add-exception";
	ruleId: string;
	decision?: string;
	severity?: string;
	priority?: number;
	values?: string[];
}
interface MutationResponse {
	kind: "mutation";
	matched: boolean;
	op?: RuleMutation["op"];
	ruleId?: string;
	mutation?: RuleMutation;
	summary?: string;
	requiresConfirm: boolean;
	alternatives: string[];
	confidence: number;
	reason?: string;
}

interface ChooserOption {
	value: string;
	label: string;
}
interface ChooserState {
	actionId: string;
	baseTitle: string;
	filled: Record<string, string | number | boolean>;
	current: LeafSlot;
	remaining: LeafSlot[];
	options: ChooserOption[];
	loading: boolean;
}

const KEYBIND_LABEL = (() => {
	if (typeof navigator === "undefined") return "Ctrl M";
	const mac = /Mac|iPhone|iPad|iPod/i.test(
		navigator.platform || navigator.userAgent || "",
	);
	return mac ? "⌘M" : "Ctrl M";
})();

function isEditableTarget(t: EventTarget | null): boolean {
	const el = t as HTMLElement | null;
	if (!el) return false;
	const tag = el.tagName;
	return (
		tag === "INPUT" ||
		tag === "TEXTAREA" ||
		tag === "SELECT" ||
		el.isContentEditable
	);
}

const PANEL_SELECTOR = ".voxtree--expanded";

function isInsidePanel(t: EventTarget | null): boolean {
	return t instanceof Element && t.closest(PANEL_SELECTOR) !== null;
}

function hasPendingCards(p: {
	pendingRule: unknown;
	pendingActionView: unknown;
	pendingMutation: unknown;
	chooser: unknown;
	hint: unknown;
}): boolean {
	return Boolean(
		p.pendingRule || p.pendingActionView || p.pendingMutation || p.chooser || p.hint,
	);
}

async function fetchSlotOptions(
	source: NonNullable<LeafSlot["source"]>,
): Promise<ChooserOption[]> {
	const endpoint: Record<NonNullable<LeafSlot["source"]>, string> = {
		rules: "/api/json/rules",
		plugins: "/api/json/plugins",
		adapters: "/api/json/adapters",
		rulesets: "/api/json/hub",
	};
	const headers: Record<string, string> = {};
	const token = csrfToken();
	if (token) headers["X-SigmaShake-Token"] = token;
	try {
		const r = await fetch(endpoint[source], {
			headers,
			credentials: "same-origin",
		});
		if (!r.ok) return [];
		const body: unknown = await r.json();
		if (!Array.isArray(body)) return [];
		const rows = body as Array<Record<string, unknown>>;
		return rows
			.map((row): ChooserOption | null => {
				const id = row.id;
				if (id === undefined || id === null) return null;
				const value = String(id);
				if (source === "rules") {
					const decision = row.decision;
					const suffix = decision ? ` (${String(decision)})` : "";
					return {value, label: value + suffix};
				}
				const name = row.name;
				return {value, label: name != null ? String(name) : value};
			})
			.filter((o): o is ChooserOption => o !== null);
	} catch {
		return [];
	}
}

type ActionSlots = Record<string, string | number | boolean>;
type Say = (text: string, onEnd?: () => void) => void;
type SetPhase = (p: Phase) => void;
type SetStatusLine = (s: string) => void;
type PendingActionView = {title: string} | null;
type PendingAction = {
	actionId: string;
	title: string;
	slots: ActionSlots;
} | null;
type ControlWord =
	| "stop"
	| "cancel"
	| "confirm"
	| "discard"
	| "overwrite"
	| "help";

type SessionEpochRef = {current: number};

export function sessionGuard(epochRef: SessionEpochRef): () => boolean {
	const start = epochRef.current;
	return () => epochRef.current === start;
}

interface RuleCtx {
	say: Say;
	setPhase: SetPhase;
	setStatusLine: SetStatusLine;
	setPendingRule: (r: MatchResponse | null) => void;
	setPendingMutation: (m: MutationResponse | null) => void;
	pendingExistsRef: {current: boolean};
	epochRef: SessionEpochRef;
}

function errText(e: unknown): string {
	return e instanceof Error ? e.message : String(e);
}

async function saveRuleImpl(c: RuleCtx, args: RuleArgs, overwrite: boolean) {
	const {say, setPhase, setStatusLine, setPendingRule, pendingExistsRef} = c;
	const live = sessionGuard(c.epochRef);
	setPhase("thinking");
	try {
		assertCallAllowed("POST", "/api/rules/dictate/save");
		const r = await fetch("/api/rules/dictate/save", {
			method: "POST",
			headers: {"Content-Type": "application/json", ...csrfHeaders()},
			body: JSON.stringify({args, overwrite}),
		});
		const j = await readJsonAny<{ok?: boolean; error?: string}>(r);
		if (!live()) return;
		if (j.ok) {
			setPendingRule(null);
			pendingExistsRef.current = false;
			setStatusLine(`Saved rule "${args.name}".`);
			setPhase("speaking");
			say(`Saved the rule ${args.name}.`, () => setPhase("idle"));
			navigate(`/rules?focus=${encodeURIComponent(args.name)}`);
		} else if (j.error === "exists" && !overwrite) {
			pendingExistsRef.current = true;
			setStatusLine(
				`A rule named "${args.name}" already exists. Say "overwrite", or use the buttons.`,
			);
			setPhase("confirm");
			say(
				`A rule named ${args.name} already exists. Say overwrite to replace it, or cancel.`,
			);
		} else {
			setStatusLine(`Could not save: ${j.error ?? "unknown error"}`);
			setPhase("error");
			say("I couldn't save that rule.", () => setPhase("idle"));
		}
	} catch (e) {
		if (!live()) return;
		setStatusLine(`Save failed: ${errText(e)}`);
		setPhase("error");
		say("Saving the rule failed.", () => setPhase("idle"));
	}
}

async function dictateRuleImpl(c: RuleCtx, ruleText: string) {
	const {say, setPhase, setStatusLine, setPendingRule, pendingExistsRef} = c;
	const live = sessionGuard(c.epochRef);
	setPhase("thinking");
	setStatusLine(`Drafting a rule from "${ruleText}"…`);
	try {
		assertCallAllowed("POST", "/api/rules/dictate");
		const r = await fetch("/api/rules/dictate", {
			method: "POST",
			headers: {"Content-Type": "application/json", ...csrfHeaders()},
			body: JSON.stringify({transcript: ruleText}),
		});
		const j = await readJsonAny<MatchResponse>(r);
		if (!live()) return;
		const missing = j.missingSlots ?? [];
		if (!j.matched || !j.args) {
			setStatusLine(
				`I couldn't turn that into a rule. Try: "block any command containing curl".`,
			);
			setPhase("error");
			say(
				"I couldn't turn that into a rule. Try saying, block any command containing, and then the text.",
				() => setPhase("idle"),
			);
			return;
		}
		if (missing.length > 0) {
			setStatusLine(`I need a bit more: ${missing.join(", ")}.`);
			setPhase("error");
			say(`I need more detail for: ${missing.join(", ")}.`, () =>
				setPhase("idle"),
			);
			return;
		}
		pendingExistsRef.current = false;
		setPendingRule(j);
		setStatusLine(`Drafted "${j.args.name}". Say "save" to apply, or "cancel".`);
		setPhase("confirm");
		say(
			`I drafted a rule that ${j.args.decision}s ${j.args.target || "the target"}. Say save to apply, or cancel.`,
		);
	} catch (e) {
		if (!live()) return;
		setStatusLine(`Dictation failed: ${errText(e)}`);
		setPhase("error");
		say("Rule dictation failed.", () => setPhase("idle"));
	}
}

function mutationRequestBody(
	mutation: RuleMutation,
): Record<string, unknown> | null {
	const body: Record<string, unknown> = {ruleId: mutation.ruleId};
	switch (mutation.op) {
		case "delete":
			body.delete = true;
			break;
		case "disable":
			body.enabled = false;
			break;
		case "enable":
			body.enabled = true;
			break;
		case "set-decision":
			body.decision = mutation.decision;
			break;
		case "set-severity":
			body.severity = mutation.severity;
			break;
		case "set-priority":
			body.priority = mutation.priority;
			break;
		case "add-exception":
			body.addExceptions = mutation.values ?? [];
			break;
		default:
			return null;
	}
	return body;
}

async function applyMutationImpl(c: RuleCtx, mutation: RuleMutation) {
	const {say, setPhase, setStatusLine, setPendingMutation} = c;
	const live = sessionGuard(c.epochRef);
	setPhase("thinking");
	const body = mutationRequestBody(mutation);
	if (body === null) {
		setPhase("idle");
		return;
	}
	try {
		assertCallAllowed("POST", "/api/rules/customize");
		const r = await fetch("/api/rules/customize", {
			method: "POST",
			headers: {
				"Content-Type": "application/json",
				"X-SSG-Human-Confirm": "1",
				...csrfHeaders(),
			},
			body: JSON.stringify(body),
		});
		const j = await readJsonAny<{
			ok?: boolean;
			error?: string;
			detail?: string;
		}>(r);
		if (!live()) return;
		if (j.ok) {
			setPendingMutation(null);
			const msg = `Done — updated "${mutation.ruleId}".`;
			setStatusLine(msg);
			setPhase("speaking");
			say(msg, () => setPhase("idle"));
			navigate(`/rules?focus=${encodeURIComponent(mutation.ruleId)}`);
		} else {
			const detail = j.detail || j.error || "unknown error";
			setStatusLine(`Couldn't apply: ${detail}`);
			setPhase("error");
			say("I couldn't apply that change.", () => setPhase("idle"));
		}
	} catch (e) {
		if (!live()) return;
		setStatusLine(`Apply failed: ${errText(e)}`);
		setPhase("error");
		say("Applying the change failed.", () => setPhase("idle"));
	}
}

function clarifyMessage(j: MutationResponse): string {
	if (j.reason === "missing_exception_value") {
		return "Tell me which exact string to allow.";
	}
	return j.alternatives.length > 0
		? `I'm not sure which rule. Did you mean: ${j.alternatives.join(", ")}?`
		: "I couldn't tell which rule you meant. Try its name.";
}

async function dictateMutationImpl(
	c: RuleCtx,
	text: string,
	applyMutation: (m: RuleMutation) => Promise<void>,
) {
	const {say, setPhase, setStatusLine, setPendingMutation} = c;
	const live = sessionGuard(c.epochRef);
	setPhase("thinking");
	setStatusLine(`Working out "${text}"…`);
	try {
		assertCallAllowed("POST", "/api/rules/dictate");
		const r = await fetch("/api/rules/dictate", {
			method: "POST",
			headers: {"Content-Type": "application/json", ...csrfHeaders()},
			body: JSON.stringify({transcript: text}),
		});
		const j = await readJsonAny<MutationResponse & {kind?: string}>(r);
		if (!live()) return;
		if (j.kind !== "mutation") {
			setStatusLine("I couldn't match that to one of your rules.");
			setPhase("error");
			say("I couldn't match that to one of your rules.", () =>
				setPhase("idle"),
			);
			return;
		}
		if (!j.ruleId || !j.mutation) {
			const msg = clarifyMessage(j);
			setStatusLine(msg);
			setPhase("error");
			say(msg, () => setPhase("idle"));
			return;
		}
		if (j.requiresConfirm) {
			setPendingMutation(j);
			setStatusLine(`${j.summary ?? ""} Say "confirm" to apply, or "cancel".`);
			setPhase("confirm");
			say(`${j.summary ?? "Apply this change?"} Say confirm, or cancel.`);
			return;
		}
		await applyMutation(j.mutation);
	} catch (e) {
		if (!live()) return;
		setStatusLine(`Failed: ${errText(e)}`);
		setPhase("error");
		say("That didn't work.", () => setPhase("idle"));
	}
}

function useRuleVoice(c: RuleCtx) {
	const {say, setPhase, setStatusLine, setPendingRule} = c;
	const {setPendingMutation, pendingExistsRef} = c;
	const ctx: RuleCtx = {
		say,
		setPhase,
		setStatusLine,
		setPendingRule,
		setPendingMutation,
		pendingExistsRef,
		epochRef: c.epochRef,
	};

	const saveRule = useCallback(
		(args: RuleArgs, overwrite: boolean) => saveRuleImpl(ctx, args, overwrite),
		[say],
	);
	const dictateRule = useCallback(
		(ruleText: string) => dictateRuleImpl(ctx, ruleText),
		[say],
	);
	const applyMutation = useCallback(
		(mutation: RuleMutation) => applyMutationImpl(ctx, mutation),
		[say],
	);
	const dictateMutation = useCallback(
		(text: string) => dictateMutationImpl(ctx, text, applyMutation),
		[say, applyMutation],
	);
	return {saveRule, dictateRule, applyMutation, dictateMutation};
}

interface CatalogCtx {
	say: Say;
	setPhase: SetPhase;
	setStatusLine: SetStatusLine;
	setPendingActionView: (v: PendingActionView) => void;
	setChooser: Dispatch<SetStateAction<ChooserState | null>>;
	pendingActionRef: {current: PendingAction};
	epochRef: SessionEpochRef;
}

async function runCatalogActionImpl(
	c: CatalogCtx,
	actionId: string,
	slots: ActionSlots,
) {
	const live = sessionGuard(c.epochRef);
	c.setPhase("acting");
	const result = await executeAction(actionId, slots);
	if (!live()) return;
	c.setStatusLine(result.say);
	c.setPhase("speaking");
	c.say(result.say, () => c.setPhase("idle"));
}

function runCatalogActionGatedImpl(
	c: CatalogCtx,
	runCatalogAction: (id: string, slots: ActionSlots) => Promise<void>,
	actionId: string,
	slots: ActionSlots,
) {
	if (getAction(actionId)?.destructive === true) {
		const title = getAction(actionId)?.title ?? actionId;
		c.pendingActionRef.current = {actionId, title, slots};
		c.setPendingActionView({title});
		c.setStatusLine(`${title}. Say "confirm" to proceed, or "cancel".`);
		c.setPhase("confirm");
		c.say(`${title}. Say confirm to proceed, or cancel.`);
		return;
	}
	void runCatalogAction(actionId, slots);
}

function applyChooserOptions(c: CatalogCtx, options: ChooserOption[]) {
	c.setChooser(prev => (prev ? {...prev, options, loading: false} : prev));
}

function startChooserImpl(
	c: CatalogCtx,
	runGated: (id: string, slots: ActionSlots) => void,
	actionId: string,
	baseTitle: string,
	slots: LeafSlot[],
	filled: ActionSlots,
) {
	const [current, ...remaining] = slots;
	if (!current) {
		runGated(actionId, filled);
		return;
	}
	c.setChooser({
		actionId,
		baseTitle,
		filled,
		current,
		remaining,
		options: [],
		loading: true,
	});

	const guide = (slotName: string) => {
		c.setChooser(null);
		c.setStatusLine(`Say: ${baseTitle} ${slotName}`);
	};

	if (current.values && current.values.length > 0) {
		applyChooserOptions(
			c,
			current.values.map(v => ({value: v, label: v})),
		);
		return;
	}
	if (current.source) {
		const live = sessionGuard(c.epochRef);
		void fetchSlotOptions(current.source).then(options => {
			if (!live()) return;
			if (options.length === 0) {
				guide(current.name);
				return;
			}
			applyChooserOptions(c, options);
		});
		return;
	}
	guide(current.name);
}

interface CatalogHookCtx extends CatalogCtx {
	chooser: ChooserState | null;
}

function useCatalogVoice(c: CatalogHookCtx) {
	const {say, setPhase, setStatusLine, setPendingActionView, setChooser} = c;
	const {pendingActionRef, chooser} = c;
	const ctx: CatalogCtx = {
		say,
		setPhase,
		setStatusLine,
		setPendingActionView,
		setChooser,
		pendingActionRef,
		epochRef: c.epochRef,
	};

	const runCatalogAction = useCallback(
		(actionId: string, slots: ActionSlots) =>
			runCatalogActionImpl(ctx, actionId, slots),
		[say],
	);

	const confirmPendingAction = useCallback(() => {
		const pa = pendingActionRef.current;
		if (!pa) return;
		pendingActionRef.current = null;
		setPendingActionView(null);
		void runCatalogAction(pa.actionId, pa.slots);
	}, [runCatalogAction]);

	const cancelPendingAction = useCallback(() => {
		pendingActionRef.current = null;
		setPendingActionView(null);
		setStatusLine("Cancelled.");
		setPhase("idle");
	}, []);

	const runCatalogActionGated = useCallback(
		(actionId: string, slots: ActionSlots) =>
			runCatalogActionGatedImpl(ctx, runCatalogAction, actionId, slots),
		[runCatalogAction, say],
	);

	const startChooser = useCallback(
		(
			actionId: string,
			baseTitle: string,
			slots: LeafSlot[],
			filled: ActionSlots,
		) =>
			startChooserImpl(
				ctx,
				runCatalogActionGated,
				actionId,
				baseTitle,
				slots,
				filled,
			),
		[runCatalogActionGated],
	);

	const pickChooserOption = useCallback(
		(value: string) => {
			const cur = chooser;
			if (!cur) return;
			const filled = {...cur.filled, [cur.current.name]: value};
			if (cur.remaining.length > 0) {
				startChooser(cur.actionId, cur.baseTitle, cur.remaining, filled);
			} else {
				setChooser(null);
				runCatalogActionGated(cur.actionId, filled);
			}
		},
		[chooser, startChooser, runCatalogActionGated],
	);

	return {
		runCatalogAction,
		confirmPendingAction,
		cancelPendingAction,
		runCatalogActionGated,
		startChooser,
		pickChooserOption,
	};
}

interface ControlCtx {
	say: Say;
	setPhase: SetPhase;
	setStatusLine: SetStatusLine;
	setPendingActionView: (v: PendingActionView) => void;
	setPendingMutation: (m: MutationResponse | null) => void;
	setPendingRule: (r: MatchResponse | null) => void;
	pendingActionRef: {current: PendingAction};
	pendingExistsRef: {current: boolean};
	pendingMutation: MutationResponse | null;
	pendingRule: MatchResponse | null;
	runCatalogAction: (id: string, slots: ActionSlots) => Promise<void>;
	applyMutation: (m: RuleMutation) => Promise<void>;
	saveRule: (args: RuleArgs, overwrite: boolean) => Promise<void>;
}

function isYes(control: ControlWord): boolean {
	return control === "confirm" || control === "overwrite";
}

function sayCancelled(c: ControlCtx) {
	c.setStatusLine("Cancelled.");
	c.setPhase("speaking");
	c.say("Cancelled.", () => c.setPhase("idle"));
}

function controlPendingAction(
	c: ControlCtx,
	control: ControlWord,
	pendingAction: NonNullable<PendingAction>,
) {
	c.pendingActionRef.current = null;
	c.setPendingActionView(null);
	if (isYes(control)) {
		void c.runCatalogAction(pendingAction.actionId, pendingAction.slots);
	} else {
		sayCancelled(c);
	}
}

function controlPendingMutation(
	c: ControlCtx,
	control: ControlWord,
	mutation: RuleMutation,
) {
	if (isYes(control)) {
		void c.applyMutation(mutation);
	} else {
		c.setPendingMutation(null);
		sayCancelled(c);
	}
}

function controlPendingRule(c: ControlCtx, control: ControlWord, args: RuleArgs) {
	if (isYes(control)) {
		void c.saveRule(args, c.pendingExistsRef.current);
		return;
	}
	c.setPendingRule(null);
	c.pendingExistsRef.current = false;
	c.setStatusLine("Discarded the draft rule.");
	c.setPhase("speaking");
	c.say("Discarded.", () => c.setPhase("idle"));
}

function resolveControl(c: ControlCtx, control: ControlWord) {
	if (control === "help") {
		c.setStatusLine("Try one of the examples below.");
		c.setPhase("speaking");
		c.say(
			"You can say things like, go to rules, set mode to ask, or create a rule that blocks a command.",
			() => c.setPhase("idle"),
		);
		return;
	}
	if (control === "stop") {
		c.setStatusLine("Stopped listening.");
		c.setPhase("idle");
		return;
	}
	const pendingAction = c.pendingActionRef.current;
	if (pendingAction) {
		controlPendingAction(c, control, pendingAction);
		return;
	}
	if (c.pendingMutation?.mutation) {
		controlPendingMutation(c, control, c.pendingMutation.mutation);
		return;
	}
	if (c.pendingRule?.args) {
		controlPendingRule(c, control, c.pendingRule.args);
		return;
	}
	c.setStatusLine("Nothing to confirm.");
	c.setPhase("idle");
}

function resolveAndActImpl(
	c: ControlCtx,
	h: ResolveHandlers,
	text: string,
): boolean {
	const res: VoiceResolution = resolveVoiceCommand(text);
	switch (res.kind) {
		case "action-catalog": {
			if (res.destructive) {
				c.pendingActionRef.current = {
					actionId: res.actionId,
					title: res.title,
					slots: res.slots,
				};
				c.setPendingActionView({title: res.title});
				const prompt = `${res.title}. Say "confirm" or "do it" to proceed, or "cancel".`;
				c.setStatusLine(prompt);
				c.setPhase("confirm");
				c.say(`${res.title}. Say confirm to proceed, or cancel.`);
				return true;
			}
			c.setStatusLine(`→ ${res.title}`);
			void c.runCatalogAction(res.actionId, res.slots);
			return true;
		}
		case "disambiguation": {
			c.setStatusLine(res.question);
			c.setPhase("speaking");
			c.say(res.question, () => c.setPhase("idle"));
			return true;
		}
		case "nav":
		case "action": {
			res.item.run();
			c.setStatusLine(`→ ${res.item.label}`);
			c.setPhase("speaking");
			const verb = res.kind === "nav" ? "Opening" : "Running";
			c.say(`${verb} ${res.item.label}.`, () => c.setPhase("idle"));
			return true;
		}
		case "rule":
			void h.dictateRule(res.ruleText);
			return true;
		case "rule-mutation":
			void h.dictateMutation(res.text);
			return true;
		case "control":
			return false;
		default:
			return false;
	}
}

interface ResolveHandlers {
	dictateRule: (ruleText: string) => Promise<void>;
	dictateMutation: (text: string) => Promise<void>;
}

function runLeafItem(c: ControlCtx, leaf: VoiceTreeLeaf, spoken: string, run: () => void) {
	run();
	c.setStatusLine(`→ ${leaf.label}`);
	c.setPhase("speaking");
	c.say(spoken, () => c.setPhase("idle"));
}

interface LeafCtx {
	c: ControlCtx;
	handleControl: (control: ControlWord) => void;
	handleTranscript: (text: string) => void;
	runCatalogActionGated: (id: string, slots: ActionSlots) => void;
	startChooser: (
		actionId: string,
		baseTitle: string,
		slots: LeafSlot[],
		filled: ActionSlots,
	) => void;
}

function pickLeafImpl(l: LeafCtx, leaf: VoiceTreeLeaf) {
	const d = classifyLeaf(leaf);
	switch (d.kind) {
		case "nav":
			runLeafItem(l.c, leaf, `Opening ${leaf.label}.`, () => navigate(d.path));
			return;
		case "palette":
			runLeafItem(l.c, leaf, `${leaf.label}.`, () =>
				ACTION_ITEMS.find(i => i.id === d.itemId)?.run(),
			);
			return;
		case "control":
			l.handleControl(d.control);
			return;
		case "template":
			l.handleTranscript(leaf.say);
			return;
		case "action":
			if (d.requiredSlots.length === 0) {
				void l.runCatalogActionGated(d.actionId, {});
			} else {
				void l.startChooser(d.actionId, leaf.label, d.requiredSlots, {});
			}
			return;
	}
}

interface ResolverHookCtx extends ControlCtx {
	dictateRule: ResolveHandlers["dictateRule"];
	dictateMutation: ResolveHandlers["dictateMutation"];
	runCatalogActionGated: LeafCtx["runCatalogActionGated"];
	startChooser: LeafCtx["startChooser"];
}

function useVoiceResolver(r: ResolverHookCtx) {
	const {say, runCatalogAction, applyMutation, saveRule} = r;
	const {pendingMutation, pendingRule, dictateRule, dictateMutation} = r;
	const {runCatalogActionGated, startChooser} = r;
	const ctx: ControlCtx = r;

	const handleControl = useCallback(
		(control: ControlWord) => resolveControl(ctx, control),
		[say, runCatalogAction, applyMutation, saveRule, pendingMutation, pendingRule],
	);

	const resolveAndAct = useCallback(
		(text: string): boolean =>
			resolveAndActImpl(ctx, {dictateRule, dictateMutation}, text),
		[runCatalogAction, dictateRule, dictateMutation, say],
	);

	const handleTranscript = useCallback(
		(text: string) => {
			const control = matchVoiceCommand(text);
			if (control.kind === "control") {
				handleControl(control.control);
				return;
			}

			if (resolveAndAct(text)) return;

			r.setStatusLine("Command not recognized.");
		},
		[handleControl, resolveAndAct],
	);

	const onPickLeaf = useCallback(
		(leaf: VoiceTreeLeaf) =>
			pickLeafImpl(
				{c: ctx, handleControl, handleTranscript, runCatalogActionGated, startChooser},
				leaf,
			),
		[handleControl, handleTranscript, say, runCatalogActionGated, startChooser],
	);

	return {handleControl, handleTranscript, onPickLeaf};
}

interface CaptionCtx {
	recognitionRef: {current: SpeechRecognitionLike | null};
	phaseRef: {current: Phase};
	setLocalCaption: (s: string) => void;
	setLocalCaptionFinal: (b: boolean) => void;
}

function captionFrom(
	ev: SpeechRecognitionEventLike,
): {text: string; final: boolean} | null {
	let finalText = "";
	let interimText = "";
	for (let i = ev.resultIndex; i < ev.results.length; i++) {
		const r = ev.results[i];
		const alt = r && r[0];
		if (!alt) continue;
		if (r.isFinal) finalText += alt.transcript;
		else interimText += alt.transcript;
	}
	if (finalText.trim()) return {text: finalText.trim(), final: true};
	if (interimText.trim()) return {text: interimText.trim(), final: false};
	return null;
}

function stopLocalCaptionsImpl(c: CaptionCtx) {
	const rec = c.recognitionRef.current;
	c.recognitionRef.current = null;
	if (rec) {
		try {
			rec.onresult = null;
			rec.onerror = null;
			rec.onend = null;
		} catch {}
		try {
			rec.stop();
		} catch {}
	}
	c.setLocalCaption("");
	c.setLocalCaptionFinal(false);
}

function restartCaptions(c: CaptionCtx, rec: SpeechRecognitionLike) {
	if (c.recognitionRef.current !== rec || c.phaseRef.current !== "listening") {
		return;
	}
	try {
		rec.start();
	} catch {
		stopLocalCaptionsImpl(c);
	}
}

function makeRecognizer(): SpeechRecognitionLike | null {
	const Ctor = detectSpeechRecognitionCtor();
	if (!Ctor) return null;
	try {
		return new Ctor();
	} catch {
		return null;
	}
}

function startLocalCaptionsImpl(c: CaptionCtx) {
	const {setLocalCaption, setLocalCaptionFinal} = c;
	if (c.recognitionRef.current) return;
	const rec = makeRecognizer();
	if (!rec) return;
	rec.continuous = true;
	rec.interimResults = true;
	rec.onresult = ev => {
		const caption = captionFrom(ev);
		if (caption) {
			setLocalCaption(caption.text);
			setLocalCaptionFinal(caption.final);
		}
	};
	rec.onerror = () => {
		stopLocalCaptionsImpl(c);
	};
	rec.onend = () => restartCaptions(c, rec);
	try {
		rec.start();
	} catch {
		return;
	}
	c.recognitionRef.current = rec;
}

function useLocalCaptions(c: CaptionCtx) {
	const stopLocalCaptions = useCallback(() => stopLocalCaptionsImpl(c), []);
	const startLocalCaptions = useCallback(
		() => startLocalCaptionsImpl(c),
		[stopLocalCaptions],
	);
	return {stopLocalCaptions, startLocalCaptions};
}

type S2sReleaseRef = {current: (() => void) | null};

export const S2S_IN_USE_TEXT = "Voice is in use by the persona pane.";

function releaseS2sClaim(ref: S2sReleaseRef) {
	const release = ref.current;
	ref.current = null;
	release?.();
}

interface S2sCtx {
	enabled: boolean;
	phaseRef: {current: Phase};
	s2sRef: {current: S2sSession | null};
	s2sStatusRef: {current: S2sProbeState | null};
	s2sReleaseRef: S2sReleaseRef;
	setPhase: SetPhase;
	setStatusLine: SetStatusLine;
	setInterim: (s: string) => void;
	setHint: (h: Hint) => void;
	handleTranscript: (text: string) => void;
	startLocalCaptions: () => void;
	stopLocalCaptions: () => void;
	epochRef: SessionEpochRef;
}

interface PhaseCtx {
	phaseRef: {current: Phase};
	s2sRef: {current: S2sSession | null};
	s2sReleaseRef: S2sReleaseRef;
	setPhase: SetPhase;
	setStatusLine: SetStatusLine;
	startLocalCaptions: () => void;
	stopLocalCaptions: () => void;
}

function handleS2sClosed(ctx: PhaseCtx) {
	const {phaseRef, s2sRef, setPhase, stopLocalCaptions} = ctx;
	if (s2sRef.current) {
		s2sRef.current = null;
		releaseS2sClaim(ctx.s2sReleaseRef);
		stopLocalCaptions();
		if (phaseRef.current === "listening") setPhase("idle");
	}
}

function handleS2sPhase(p: S2sPhase, ctx: PhaseCtx) {
	const {phaseRef, setPhase, setStatusLine, startLocalCaptions} = ctx;
	if (p === "warming") {
		setPhase("warming");
		setStatusLine("Waking the voice model…");
	} else if (p === "listening") {
		if (phaseRef.current !== "thinking") setPhase("listening");
		startLocalCaptions();
	} else if (p === "thinking") {
		setPhase("thinking");
	} else if (p === "speaking") {
		setPhase("speaking");
	} else if (p === "rotating") {
		setStatusLine("Refreshing the voice session…");
	} else if (p === "closed") {
		handleS2sClosed(ctx);
	}
}

function handleUserTranscript(text: string, ctx: S2sCtx) {
	const t = text.trim();
	if (!t) return;
	ctx.setInterim(t);
	ctx.handleTranscript(t);
}

function stopS2sImpl(ctx: S2sCtx) {
	ctx.stopLocalCaptions();
	releaseS2sClaim(ctx.s2sReleaseRef);
	const sess = ctx.s2sRef.current;
	if (sess) {
		ctx.s2sRef.current = null;
		try {
			sess.close();
		} catch {}
	}
}

function closeS2sQuietly(session: S2sSession) {
	try {
		session.close();
	} catch {}
}

function handleS2sFatal(ctx: S2sCtx, session: S2sSession, message: string) {
	const hint = openFailureHint(message);
	ctx.s2sRef.current = null;
	releaseS2sClaim(ctx.s2sReleaseRef);
	ctx.stopLocalCaptions();
	closeS2sQuietly(session);
	ctx.setStatusLine(hint);
	if (message === "mic_permission_denied") ctx.setHint("mic-denied");
	ctx.setPhase("error");
}

function handleS2sCloseEvent(ctx: S2sCtx, session: S2sSession) {
	if (ctx.s2sRef.current === session) {
		ctx.s2sRef.current = null;
		releaseS2sClaim(ctx.s2sReleaseRef);
	}
	ctx.stopLocalCaptions();
}

function createS2sSession(ctx: S2sCtx, live: () => boolean): S2sSession {
	const session: S2sSession = new S2sSession({
		onUserTranscript: text => {
			if (live()) handleUserTranscript(text, ctx);
		},
		onAgentTranscript: text => {
			if (live() && text.trim()) ctx.setStatusLine(text.trim());
		},
		onPhase: (p: S2sPhase) => {
			if (live()) handleS2sPhase(p, ctx);
		},
		onError: (message, fatal) => {
			if (!live()) return;
			if (fatal) handleS2sFatal(ctx, session, message);
			else ctx.setStatusLine(openFailureHint(message));
		},
		onClose: () => handleS2sCloseEvent(ctx, session),
	});
	return session;
}

function failS2sOpen(ctx: S2sCtx, session: S2sSession, e: unknown) {
	if (ctx.s2sRef.current === session) ctx.s2sRef.current = null;
	releaseS2sClaim(ctx.s2sReleaseRef);
	ctx.stopLocalCaptions();
	closeS2sQuietly(session);
	const msg = e instanceof Error ? e.message : String(e);
	ctx.setStatusLine(openFailureHint(msg));
	if (msg === "mic_permission_denied") ctx.setHint("mic-denied");
	ctx.setPhase("error");
}

async function openS2sSession(ctx: S2sCtx): Promise<boolean> {
	const live = sessionGuard(ctx.epochRef);
	const session = createS2sSession(ctx, live);
	ctx.s2sRef.current = session;
	try {
		await session.open();
		if (!live()) {
			if (ctx.s2sRef.current === session) releaseS2sClaim(ctx.s2sReleaseRef);
			closeS2sQuietly(session);
			return false;
		}
		ctx.setInterim("");
		ctx.setStatusLine("Listening… (speech-to-speech)");
		ctx.setPhase("listening");
		ctx.startLocalCaptions();
		return true;
	} catch (e) {
		if (!live()) return false;
		failS2sOpen(ctx, session, e);
		return false;
	}
}

function useStartS2s(ctx: S2sCtx) {
	const {handleTranscript, startLocalCaptions, stopLocalCaptions} = ctx;

	const startS2S = useCallback(async (): Promise<boolean> => {
		const slot = claimS2S("navigator");
		if (slot === null) {
			ctx.setStatusLine(S2S_IN_USE_TEXT);
			ctx.setPhase("error");
			return false;
		}
		ctx.s2sReleaseRef.current = slot;
		stopSpeaking();
		return openS2sSession(ctx);
	}, [handleTranscript, startLocalCaptions, stopLocalCaptions]);

	return startS2S;
}

export function phaseAfterStop(phase: Phase): Phase {
	switch (phase) {
		case "listening":
		case "warming":
		case "thinking":
		case "speaking":
		case "acting":
			return "idle";
		default:
			return phase;
	}
}

function useListeningControls(ctx: S2sCtx, startS2S: () => Promise<boolean>) {
	const {phaseRef, s2sRef, s2sStatusRef, setPhase, setStatusLine, setHint} = ctx;
	const {stopLocalCaptions, epochRef} = ctx;
	const stopS2S = useCallback(() => stopS2sImpl(ctx), [stopLocalCaptions]);

	const startListening = useCallback(async () => {
		if (phaseRef.current === "listening" || s2sRef.current) return;
		setHint(null);
		if (!isS2sAvailable(s2sStatusRef.current)) {
			setStatusLine(s2sUnavailableHint(s2sStatusRef.current));
			setPhase("error");
			return;
		}
		if (await startS2S()) {
			window.dispatchEvent(new Event("sigmashake:agent-launch"));
		}
	}, [startS2S]);

	const stopListening = useCallback(() => {
		epochRef.current += 1;
		stopS2S();
		const next = phaseAfterStop(phaseRef.current);
		if (next !== phaseRef.current) {
			setPhase(next);
			setStatusLine("Stopped.");
		}
	}, [stopS2S]);

	const toggleListening = useCallback(() => {
		if (s2sRef.current || phaseRef.current === "listening") stopListening();
		else void startListening();
	}, [startListening, stopListening]);

	return {stopS2S, startListening, stopListening, toggleListening};
}

function useVoiceHotkey(
	enabled: boolean,
	phaseRef: S2sCtx["phaseRef"],
	s2sRef: S2sCtx["s2sRef"],
	panelOpenRef: {current: boolean},
	startListening: () => Promise<void>,
	closePanel: () => void,
) {
	useEffect(() => {
		if (!enabled) return;
		function onKey(e: KeyboardEvent) {
			const editable = isEditableTarget(e.target);
			const action = voiceHotkeyAction({
				key: e.key,
				metaKey: e.metaKey,
				ctrlKey: e.ctrlKey,
				shiftKey: e.shiftKey,
				altKey: e.altKey,
				targetEditable: editable,
				targetInsidePanel: isInsidePanel(e.target),
				phase: phaseRef.current,
				panelOpen: panelOpenRef.current,
				s2sLive: s2sRef.current !== null,
			});
			if (action === "none") return;
			e.preventDefault();
			if (action === "start") void startListening();
			else closePanel();
		}
		window.addEventListener("keydown", onKey);
		return () => window.removeEventListener("keydown", onKey);
	}, [enabled, startListening, closePanel]);
}

function useVoiceActivateEvent(enabled: boolean, startListening: () => Promise<void>) {
	useEffect(() => {
		if (!enabled) return;
		const onActivate = () => void startListening();
		window.addEventListener("sigmashake:voice-activate", onActivate);
		return () =>
			window.removeEventListener("sigmashake:voice-activate", onActivate);
	}, [enabled, startListening]);
}

function useVoiceTeardown(
	enabled: boolean,
	stopS2S: () => void,
	reset: () => void,
) {
	useEffect(() => {
		if (!enabled) {
			stopS2S();
			stopSpeaking();
			reset();
		}
		window.addEventListener("pagehide", stopS2S);
		return () => {
			window.removeEventListener("pagehide", stopS2S);
			stopS2S();
			stopSpeaking();
		};
	}, [enabled, stopS2S]);
}

function useMutedPref() {
	const [muted, setMuted] = useState<boolean>(() => {
		try {
			return localStorage.getItem(MUTE_KEY) === "1";
		} catch {
			return false;
		}
	});
	const mutedRef = useRef(muted);

	useEffect(() => {
		mutedRef.current = muted;
		try {
			localStorage.setItem(MUTE_KEY, muted ? "1" : "0");
		} catch {}
	}, [muted]);

	return {muted, setMuted, mutedRef};
}

function useTeleprompterAutoOpen(
	phase: Phase,
	setTreeExpanded: (v: boolean) => void,
	userCollapsedRef: {current: boolean},
) {
	const prevPhaseRef = useRef<Phase>("idle");

	useEffect(() => {
		const prev = prevPhaseRef.current;
		prevPhaseRef.current = phase;

		const livePhases: Phase[] = ["thinking", "speaking", "acting", "confirm"];

		if (phase === "listening" && !livePhases.includes(prev)) {
			userCollapsedRef.current = false;
			setTreeExpanded(true);
		} else if (phase === "idle") {
			setTreeExpanded(false);
			userCollapsedRef.current = false;
		}
	}, [phase]);
}

function useS2sProbe(
	enabled: boolean,
	s2sStatusRef: {current: S2sProbeState | null},
) {
	const [s2sStatus, setS2sStatus] = useState<S2sProbeState | null>(null);

	useEffect(() => {
		let alive = true;
		if (!enabled)
			return () => {
				alive = false;
			};
		void probeS2S().then(status => {
			if (!alive) return;
			s2sStatusRef.current = status;
			setS2sStatus(status);
		});
		return () => {
			alive = false;
		};
	}, [enabled]);

	return s2sStatus;
}

function TranscriptLine({
	interim,
	localCaption,
	localCaptionFinal,
}: {
	interim: string;
	localCaption: string;
	localCaptionFinal: boolean;
}) {
	let body: React.ReactNode = "…";
	if (interim) body = interim;
	else if (localCaption && localCaptionFinal) body = localCaption;
	else if (localCaption) {
		body = (
			<>
				<span style={{fontStyle: "italic", opacity: 0.72}}>{localCaption}</span>
				<span
					style={{
						fontSize: "0.7em",
						opacity: 0.55,
						marginLeft: 4,
					}}
					aria-hidden="true"
				>
					(local)
				</span>
			</>
		);
	}
	return (
		<div
			className="voicenav-transcript"
			data-empty={!interim && !localCaption}
		>
			{body}
		</div>
	);
}

function PendingRuleCard({
	pendingRule,
	exists,
	onSave,
	onDiscard,
}: {
	pendingRule: MatchResponse;
	exists: boolean;
	onSave: () => void;
	onDiscard: () => void;
}) {
	return (
		<div className="voicenav-rule">
			<pre className="voicenav-rule-preview">{pendingRule.preview}</pre>
			<div className="voicenav-rule-actions">
				<button
					type="button"
					className="voicenav-btn voicenav-btn--primary"
					title={
						exists
							? "Overwrite the existing rule with this draft"
							: "Save the drafted rule to disk"
					}
					onClick={onSave}
				>
					{exists ? "Overwrite" : "Save rule"}
				</button>
				<button
					type="button"
					className="voicenav-btn"
					title="Discard the drafted rule without saving"
					onClick={onDiscard}
				>
					Discard
				</button>
			</div>
		</div>
	);
}

function PendingActionCard({
	title,
	onConfirm,
	onCancel,
}: {
	title: string;
	onConfirm: () => void;
	onCancel: () => void;
}) {
	return (
		<ElectricBorder color="var(--ds-decision-block)" borderRadius={10}>
			<div
				className="voicenav-rule voicenav-mutation"
				data-destructive="true"
			>
				<div className="voicenav-mutation-summary">
					{title} — this can't be undone. Say "confirm"
					or "do it" to proceed, or "cancel".
				</div>
				<div className="voicenav-rule-actions">
					<button
						type="button"
						className="voicenav-btn voicenav-btn--primary"
						title="Run this destructive action"
						onClick={onConfirm}
					>
						Confirm
					</button>
					<button
						type="button"
						className="voicenav-btn"
						title="Cancel without running the action"
						onClick={onCancel}
					>
						Cancel
					</button>
				</div>
			</div>
		</ElectricBorder>
	);
}

function MutationCard({
	pendingMutation,
	onApply,
	onCancel,
}: {
	pendingMutation: MutationResponse;
	onApply: () => void;
	onCancel: () => void;
}) {
	const mutationCard = (
		<div
			className="voicenav-rule voicenav-mutation"
			data-destructive={pendingMutation.requiresConfirm}
		>
			<div className="voicenav-mutation-summary">{pendingMutation.summary}</div>
			<div className="voicenav-rule-actions">
				<button
					type="button"
					className="voicenav-btn voicenav-btn--primary"
					title="Apply this change to the rule"
					onClick={onApply}
				>
					{pendingMutation.op === "delete" ? "Delete rule" : "Apply"}
				</button>
				<button
					type="button"
					className="voicenav-btn"
					title="Cancel without changing the rule"
					onClick={onCancel}
				>
					Cancel
				</button>
			</div>
		</div>
	);
	return pendingMutation.requiresConfirm ? (
		<ElectricBorder color="var(--ds-decision-block)" borderRadius={10}>
			{mutationCard}
		</ElectricBorder>
	) : (
		mutationCard
	);
}

function ChooserCard({
	chooser,
	onPick,
	onCancel,
}: {
	chooser: ChooserState;
	onPick: (value: string) => void;
	onCancel: () => void;
}) {
	return (
		<div className="voicenav-rule voicenav-chooser">
			<div className="voicenav-mutation-summary">
				{chooser.baseTitle} — pick {chooser.current.name}
			</div>
			<div className="voicenav-rule-actions">
				{chooser.options.map(o => (
					<button
						key={o.value}
						type="button"
						className="voicenav-btn"
						title={`Use ${o.label}`}
						onClick={() => onPick(o.value)}
					>
						{o.label}
					</button>
				))}
				{chooser.loading && (
					<span className="voicenav-chooser-loading">loading…</span>
				)}
				<button
					type="button"
					className="voicenav-btn"
					title="Cancel this choice"
					onClick={onCancel}
				>
					Cancel
				</button>
			</div>
		</div>
	);
}

function ReasonHint({s2sStatus}: {s2sStatus: S2sProbeState | null}) {
	return (
		<div
			className="voicenav-hint voicenav-orb-hint"
			role="status"
			aria-live="polite"
		>
			{s2sUnavailableHint(s2sStatus)}
		</div>
	);
}

function OrbGlyph() {
	return (
		<svg
			width="20"
			height="20"
			viewBox="0 0 24 24"
			fill="none"
			stroke="currentColor"
			strokeWidth="1.8"
			strokeLinecap="round"
			strokeLinejoin="round"
			aria-hidden="true"
		>
			<path d="M12 2a3 3 0 0 0-3 3v6a3 3 0 0 0 6 0V5a3 3 0 0 0-3-3z" />
			<path d="M5 11a7 7 0 0 0 14 0" />
			<path d="M12 18v3" />
		</svg>
	);
}

function OrbButton({
	listening,
	active,
	voiceAvailable,
	expanded,
	s2sStatus,
	onToggle,
}: {
	listening: boolean;
	active: boolean;
	voiceAvailable: boolean;
	expanded: boolean;
	s2sStatus: S2sProbeState | null;
	onToggle: () => void;
}) {
	const unavailableHint = s2sUnavailableHint(s2sStatus);
	let ariaLabel = unavailableHint;
	if (listening) ariaLabel = "Stop voice navigator";
	else if (voiceAvailable) ariaLabel = "Start voice navigator";
	return (
		<span className="inline-block shrink-0">
			<ClickSpark
				sparkColor={listening ? "var(--ds-decision-force)" : "var(--ss-brand)"}
			>
				<button
					type="button"
					className="voicenav-orb"
					data-active={active}
					data-listening={listening}
					aria-label={ariaLabel}
					title={
						voiceAvailable
							? `Voice Navigator (${KEYBIND_LABEL})`
							: unavailableHint
					}
					aria-keyshortcuts="Meta+M Control+M"
					aria-expanded={expanded}
					disabled={!voiceAvailable && !listening}
					onClick={onToggle}
				>
					<span className="voicenav-orb-ring" aria-hidden="true" />
					<span
						className="voicenav-orb-ring voicenav-orb-ring--2"
						aria-hidden="true"
					/>
					<span className="voicenav-orb-core" aria-hidden="true">
						<OrbGlyph />
					</span>
					{listening && (
						<span className="voicenav-wave" aria-hidden="true">
							<i />
							<i />
							<i />
							<i />
							<i />
						</span>
					)}
					{voiceAvailable && !listening && (
						<span className="voicenav-orb-kbd" aria-hidden="true">
							{KEYBIND_LABEL}
						</span>
					)}
				</button>
			</ClickSpark>
		</span>
	);
}

interface OverlayChromeProps {
	muted: boolean;
	setMuted: (f: (m: boolean) => boolean) => void;
	statusLine: string;
	voiceAvailable: boolean;
	s2sStatus: S2sProbeState | null;
	hint: Hint;
	interim: string;
	localCaption: string;
	localCaptionFinal: boolean;
	listening: boolean;
	pendingRule: MatchResponse | null;
	pendingExists: boolean;
	pendingActionView: PendingActionView;
	pendingMutation: MutationResponse | null;
	chooser: ChooserState | null;
	onSaveRule: () => void;
	onDiscardRule: () => void;
	onConfirmAction: () => void;
	onCancelAction: () => void;
	onApplyMutation: () => void;
	onCancelMutation: () => void;
	onPickChooser: (value: string) => void;
	onCancelChooser: () => void;
}

function ChromeHeader(p: OverlayChromeProps) {
	return (
		<>
			<div className="voicenav-overlay-controls">
				<button
					type="button"
					className="voicenav-iconbtn"
					aria-pressed={p.muted}
					title={p.muted ? "Unmute spoken replies" : "Mute spoken replies"}
					onClick={() => p.setMuted(m => !m)}
				>
					{p.muted ? "🔇" : "🔊"}
				</button>
			</div>

			<div
				className={`voicenav-status${p.statusLine === "Command not recognized." ? " voicenav-status--notice" : ""}`}
				aria-live="polite"
			>
				{p.statusLine ||
					(p.voiceAvailable
						? `Tap the orb or press ${KEYBIND_LABEL}, then speak.`
						: s2sUnavailableHint(p.s2sStatus))}
			</div>

			{p.hint && (
				<div className="voicenav-hint" role="note">
					{p.hint === "mic-denied" ? (
						<span>
							Microphone access is blocked for this site. Allow it in your
							browser's address-bar permissions, then try again.
						</span>
					) : null}
				</div>
			)}
		</>
	);
}

function PendingCards(p: OverlayChromeProps) {
	return (
		<>
			{p.pendingRule?.preview && (
				<PendingRuleCard
					pendingRule={p.pendingRule}
					exists={p.pendingExists}
					onSave={p.onSaveRule}
					onDiscard={p.onDiscardRule}
				/>
			)}

			{p.pendingActionView && (
				<PendingActionCard
					title={p.pendingActionView.title}
					onConfirm={p.onConfirmAction}
					onCancel={p.onCancelAction}
				/>
			)}

			{p.pendingMutation?.mutation && (
				<MutationCard
					pendingMutation={p.pendingMutation}
					onApply={p.onApplyMutation}
					onCancel={p.onCancelMutation}
				/>
			)}

			{p.chooser && (
				<ChooserCard
					chooser={p.chooser}
					onPick={p.onPickChooser}
					onCancel={p.onCancelChooser}
				/>
			)}
		</>
	);
}

function OverlayChrome(p: OverlayChromeProps) {
	return (
		<div className="voicenav-overlay-chrome">
			<ChromeHeader {...p} />

			{(p.interim || p.localCaption || p.listening) && (
				<TranscriptLine
					interim={p.interim}
					localCaption={p.localCaption}
					localCaptionFinal={p.localCaptionFinal}
				/>
			)}

			<PendingCards {...p} />
		</div>
	);
}

interface VoiceViewProps {
	phase: Phase;
	interim: string;
	statusLine: string;
	muted: boolean;
	setMuted: (f: (m: boolean) => boolean) => void;
	hint: Hint;
	s2sStatus: S2sProbeState | null;
	localCaption: string;
	localCaptionFinal: boolean;
	pendingRule: MatchResponse | null;
	pendingExists: boolean;
	pendingActionView: PendingActionView;
	pendingMutation: MutationResponse | null;
	chooser: ChooserState | null;
	treeExpanded: boolean;
	reduceMotion: boolean;
	onSaveRule: () => void;
	onDiscardRule: () => void;
	onConfirmAction: () => void;
	onCancelAction: () => void;
	onApplyMutation: () => void;
	onCancelMutation: () => void;
	onPickChooser: (value: string) => void;
	onCancelChooser: () => void;
	onPickLeaf: (leaf: VoiceTreeLeaf) => void;
	onToggleTree: () => void;
	onToggleListening: () => void;
}

const ACTIVE_PHASES: ReadonlySet<Phase> = new Set([
	"listening",
	"warming",
	"thinking",
	"speaking",
	"acting",
]);

function VoiceNavigatorView(v: VoiceViewProps) {
	const {phase, s2sStatus} = v;
	const listening = phase === "listening";
	const active = ACTIVE_PHASES.has(phase);
	const voiceAvailable = isS2sAvailable(s2sStatus);

	const hasPending = hasPendingCards(v);

	const overlayChrome = (
		<OverlayChrome
			muted={v.muted}
			setMuted={v.setMuted}
			statusLine={v.statusLine}
			voiceAvailable={voiceAvailable}
			s2sStatus={s2sStatus}
			hint={v.hint}
			interim={v.interim}
			localCaption={v.localCaption}
			localCaptionFinal={v.localCaptionFinal}
			listening={listening}
			pendingRule={v.pendingRule}
			pendingExists={v.pendingExists}
			pendingActionView={v.pendingActionView}
			pendingMutation={v.pendingMutation}
			chooser={v.chooser}
			onSaveRule={v.onSaveRule}
			onDiscardRule={v.onDiscardRule}
			onConfirmAction={v.onConfirmAction}
			onCancelAction={v.onCancelAction}
			onApplyMutation={v.onApplyMutation}
			onCancelMutation={v.onCancelMutation}
			onPickChooser={v.onPickChooser}
			onCancelChooser={v.onCancelChooser}
		/>
	);

	const orbButton = (
		<OrbButton
			listening={listening}
			active={active}
			voiceAvailable={voiceAvailable}
			expanded={v.treeExpanded || hasPending}
			s2sStatus={s2sStatus}
			onToggle={v.onToggleListening}
		/>
	);

	return (
		<div
			className="voicenav"
			data-phase={phase}
			data-reduce-motion={v.reduceMotion ? "true" : "false"}
		>
			<VoiceCommandTree
				onPickLeaf={v.onPickLeaf}
				active={v.interim}
				phase={phase}
				expanded={v.treeExpanded || hasPending}
				onToggleExpanded={v.onToggleTree}
				chrome={overlayChrome}
			/>

			{!voiceAvailable && !listening ? (
				<ReasonHint s2sStatus={s2sStatus} />
			) : null}

			{listening ? (
				<ElectricBorder
					color="var(--ds-decision-force)"
					borderRadius={28}
					className="shrink-0"
				>
					{orbButton}
				</ElectricBorder>
			) : (
				orbButton
			)}
		</div>
	);
}

function speakTalkback(
	text: string,
	mutedRef: {current: boolean},
	s2sRef: {current: S2sSession | null},
	onEnd?: () => void,
): void {
	speak(text, {
		muted: mutedRef.current || s2sRef.current !== null,
		...(onEnd ? {onEnd} : {}),
	});
}

function focusOrbOnce(focusOrbRef: {current: boolean}): void {
	if (!focusOrbRef.current) return;
	focusOrbRef.current = false;
	document.querySelector<HTMLElement>(".voicenav-orb")?.focus();
}

function saveDraftRule(
	rule: MatchResponse | null,
	exists: boolean,
	saveRule: (args: RuleArgs, overwrite: boolean) => Promise<void>,
): void {
	if (rule?.args) void saveRule(rule.args, exists);
}

function applyPendingMutation(
	pending: MutationResponse | null,
	applyMutation: (m: RuleMutation) => Promise<void>,
): void {
	if (pending?.mutation) void applyMutation(pending.mutation);
}

function discardDraftRule(
	setPendingRule: (r: MatchResponse | null) => void,
	pendingExistsRef: {current: boolean},
	setStatusLine: (s: string) => void,
	setPhase: (p: Phase) => void,
): void {
	setPendingRule(null);
	pendingExistsRef.current = false;
	setStatusLine("Discarded the draft rule.");
	setPhase("idle");
}

function cancelDraftMutation(
	setPendingMutation: (m: MutationResponse | null) => void,
	setStatusLine: (s: string) => void,
	setPhase: (p: Phase) => void,
): void {
	setPendingMutation(null);
	setStatusLine("Cancelled.");
	setPhase("idle");
}

function toggleTreePanel(
	phaseRef: {current: Phase},
	s2sRef: {current: S2sSession | null},
	userCollapsedRef: {current: boolean},
	setTreeExpanded: (v: boolean) => void,
	closePanel: () => void,
): void {
	const focused = document.activeElement;
	if (isEditableTarget(focused) && !isInsidePanel(focused)) return;
	if (phaseRef.current !== "idle" || s2sRef.current) {
		closePanel();
		return;
	}
	userCollapsedRef.current = true;
	setTreeExpanded(false);
}

export function VoiceNavigator() {
	const enabled = useBuiltinFeature(VOICE_FEATURE_ID);

	const [phase, setPhase] = useState<Phase>("idle");
	const [interim, setInterim] = useState("");
	const [statusLine, setStatusLine] = useState<string>("");
	const [pendingRule, setPendingRule] = useState<MatchResponse | null>(null);
	const [pendingMutation, setPendingMutation] =
		useState<MutationResponse | null>(null);
	const [pendingActionView, setPendingActionView] =
		useState<PendingActionView>(null);
	const [hint, setHint] = useState<Hint>(null);
	const {muted, setMuted, mutedRef} = useMutedPref();
	const [treeExpanded, setTreeExpanded] = useState(false);
	const [chooser, setChooser] = useState<ChooserState | null>(null);

	const phaseRef = useRef<Phase>("idle");
	const sessionEpochRef = useRef(0);
	const pendingExistsRef = useRef(false);
	const userCollapsedRef = useRef(false);
	const panelOpen =
		treeExpanded ||
		hasPendingCards({pendingRule, pendingActionView, pendingMutation, chooser, hint});
	const panelOpenRef = useRef(false);
	const focusOrbRef = useRef(false);
	useEffect(() => {
		panelOpenRef.current = panelOpen;
	}, [panelOpen]);
	const reduceMotion = prefersReducedMotion();

	const s2sRef = useRef<S2sSession | null>(null);
	const s2sStatusRef = useRef<S2sProbeState | null>(null);
	const s2sReleaseRef: S2sReleaseRef = useRef(null);

	const [localCaption, setLocalCaption] = useState("");
	const [localCaptionFinal, setLocalCaptionFinal] = useState(false);
	const recognitionRef = useRef<SpeechRecognitionLike | null>(null);
	const pendingActionRef = useRef<PendingAction>(null);

	useEffect(() => {
		phaseRef.current = phase;
	}, [phase]);

	useTeleprompterAutoOpen(phase, setTreeExpanded, userCollapsedRef);

	useEffect(() => {
		if (enabled && isSynthesisSupported()) warmVoices();
	}, [enabled]);

	const s2sStatus = useS2sProbe(enabled, s2sStatusRef);

	const say = useCallback((text: string, onEnd?: () => void) => {
		speakTalkback(text, mutedRef, s2sRef, onEnd);
	}, []);

	const {saveRule, dictateRule, applyMutation, dictateMutation} = useRuleVoice({
		say,
		setPhase,
		setStatusLine,
		setPendingRule,
		setPendingMutation,
		pendingExistsRef,
		epochRef: sessionEpochRef,
	});

	const {
		runCatalogAction,
		confirmPendingAction,
		cancelPendingAction,
		runCatalogActionGated,
		startChooser,
		pickChooserOption,
	} = useCatalogVoice({
		say,
		setPhase,
		setStatusLine,
		setPendingActionView,
		setChooser,
		pendingActionRef,
		chooser,
		epochRef: sessionEpochRef,
	});

	const {handleTranscript, onPickLeaf} = useVoiceResolver({
		say,
		setPhase,
		setStatusLine,
		setPendingActionView,
		setPendingMutation,
		setPendingRule,
		pendingActionRef,
		pendingExistsRef,
		pendingMutation,
		pendingRule,
		runCatalogAction,
		applyMutation,
		saveRule,
		dictateRule,
		dictateMutation,
		runCatalogActionGated,
		startChooser,
	});

	const {stopLocalCaptions, startLocalCaptions} = useLocalCaptions({
		recognitionRef,
		phaseRef,
		setLocalCaption,
		setLocalCaptionFinal,
	});

	const s2sCtx: S2sCtx = {
		enabled,
		epochRef: sessionEpochRef,
		phaseRef,
		s2sRef,
		s2sStatusRef,
		s2sReleaseRef,
		setPhase,
		setStatusLine,
		setInterim,
		setHint,
		handleTranscript,
		startLocalCaptions,
		stopLocalCaptions,
	};
	const startS2S = useStartS2s(s2sCtx);
	const {stopS2S, startListening, stopListening, toggleListening} =
		useListeningControls(s2sCtx, startS2S);
	const closePanel = useCallback(() => {
		sessionEpochRef.current += 1;
		stopListening();
		cancelPendingAction();
		setPendingRule(null);
		pendingExistsRef.current = false;
		setPendingMutation(null);
		setChooser(null);
		setHint(null);
		setPhase("idle");
		setTreeExpanded(false);
		focusOrbRef.current = true;
	}, [stopListening, cancelPendingAction]);
	useEffect(() => {
		focusOrbOnce(focusOrbRef);
	});
	useVoiceHotkey(
		enabled,
		phaseRef,
		s2sRef,
		panelOpenRef,
		startListening,
		closePanel,
	);
	useVoiceActivateEvent(enabled, startListening);
	useVoiceTeardown(enabled, stopS2S, () => {
		sessionEpochRef.current += 1;
		pendingActionRef.current = null;
		setPendingActionView(null);
		setHint(null);
		setPhase("idle");
	});

	if (!enabled) return null;

	return (
		<VoiceNavigatorView
			phase={phase}
			interim={interim}
			statusLine={statusLine}
			muted={muted}
			setMuted={setMuted}
			hint={hint}
			s2sStatus={s2sStatus}
			localCaption={localCaption}
			localCaptionFinal={localCaptionFinal}
			pendingRule={pendingRule}
			pendingExists={pendingExistsRef.current}
			pendingActionView={pendingActionView}
			pendingMutation={pendingMutation}
			chooser={chooser}
			treeExpanded={treeExpanded}
			reduceMotion={reduceMotion}
			onSaveRule={() =>
				saveDraftRule(pendingRule, pendingExistsRef.current, saveRule)
			}
			onDiscardRule={() =>
				discardDraftRule(
					setPendingRule,
					pendingExistsRef,
					setStatusLine,
					setPhase,
				)
			}
			onConfirmAction={confirmPendingAction}
			onCancelAction={cancelPendingAction}
			onApplyMutation={() => applyPendingMutation(pendingMutation, applyMutation)}
			onCancelMutation={() =>
				cancelDraftMutation(setPendingMutation, setStatusLine, setPhase)
			}
			onPickChooser={pickChooserOption}
			onCancelChooser={() => setChooser(null)}
			onPickLeaf={onPickLeaf}
			onToggleTree={() =>
				toggleTreePanel(
					phaseRef,
					s2sRef,
					userCollapsedRef,
					setTreeExpanded,
					closePanel,
				)
			}
			onToggleListening={() => toggleListening()}
		/>
	);
}
