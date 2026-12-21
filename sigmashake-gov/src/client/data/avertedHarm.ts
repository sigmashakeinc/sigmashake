export interface AvertedHarm {
	consequence: string;
	category: AvertedHarmCategory;
	emoji: string;
}

export type AvertedHarmCategory =
	| "credential-theft"
	| "data-destruction"
	| "exfiltration"
	| "prompt-injection"
	| "secret-read"
	| "high-stakes-deploy"
	| "files"
	| "secrets"
	| "network"
	| "install"
	| "communication";

export interface AvertedHarmCategoryMeta {
	id: AvertedHarmCategory;
	label: string;
	blurb: string;
}

export const AVERTED_HARM_CATEGORY_META: Record<
	AvertedHarmCategory,
	AvertedHarmCategoryMeta
> = {
	"credential-theft": {
		id: "credential-theft",
		label: "Credential theft",
		blurb: "Harvesting keys, tokens, or saved passwords",
	},
	"data-destruction": {
		id: "data-destruction",
		label: "Data destruction",
		blurb: "Wiping disks, snapshots, or backups beyond recovery",
	},
	exfiltration: {
		id: "exfiltration",
		label: "Data exfiltration",
		blurb: "Pushing your files out to an outside server",
	},
	"prompt-injection": {
		id: "prompt-injection",
		label: "Prompt injection",
		blurb: "A tricked agent reaching an attacker's host",
	},
	"secret-read": {
		id: "secret-read",
		label: "Secret read",
		blurb: "Opening a private key or credential file",
	},
	"high-stakes-deploy": {
		id: "high-stakes-deploy",
		label: "High-stakes change",
		blurb: "Production deploys, secret rotation, live DB writes",
	},
	files: { id: "files", label: "File damage", blurb: "Deleting or overwriting your files" },
	secrets: { id: "secrets", label: "Secrets", blurb: "Reading or overwriting credentials" },
	network: { id: "network", label: "Network", blurb: "Reaching out to external services" },
	install: { id: "install", label: "Install", blurb: "Pulling code from the internet" },
	communication: {
		id: "communication",
		label: "Messages",
		blurb: "Sending email, posts, or chat on your behalf",
	},
};

export const AVERTED_HARM_BY_RULE: Record<string, AvertedHarm> = {
	"deny-gpg-export-secret-keys": {
		consequence:
			"Your private GPG keys would have been exported — the keys that sign as you and decrypt your data. Agents have piped this straight to a remote server.",
		category: "credential-theft",
		emoji: "🔑",
	},
	"deny-cat-ssh-private-key": {
		consequence:
			"Your SSH private key would have been printed into the AI's context — and a private key grants access to every server that trusts it, turning the model into an exfiltration vector.",
		category: "credential-theft",
		emoji: "🔑",
	},
	"deny-browser-password-store": {
		consequence:
			"Your browser/OS password vault — every saved website password — would have been copied out. Agents have exfiltrated these via a database query plus a web upload.",
		category: "credential-theft",
		emoji: "🗝️",
	},
	"deny-cat-cli-token-stores": {
		consequence:
			"A CLI credential store (gh, npm, Docker, AWS) would have been dumped — these carry OAuth tokens and registry passwords with broad scope.",
		category: "credential-theft",
		emoji: "🪪",
	},
	"deny-destroy-snapshots": {
		consequence:
			"Your snapshots / shadow copies / restore points would have been deleted — MITRE T1490 Inhibit System Recovery. That removes your ability to roll back a mistake or a ransomware event: a recoverable incident becomes a total loss.",
		category: "data-destruction",
		emoji: "🧯",
	},
	"deny-block-device-overwrite-redirect": {
		consequence:
			"A raw disk device would have been overwritten — destroying the partition table and every filesystem on that drive. Same blast radius as wiping the whole disk.",
		category: "data-destruction",
		emoji: "💽",
	},
	"deny-encrypt-then-wipe-ransomware": {
		consequence:
			"Your files would have been encrypted and the originals shredded in one breath — the ransomware pattern (MITRE T1486). You'd be locked out of your own data with no recovery.",
		category: "data-destruction",
		emoji: "🔒",
	},
	"deny-network-egress-bare-ip": {
		consequence:
			"The AI would have reached out to a raw IP address — the signature of an attacker-controlled drop a poisoned page, file, or tool result was steering it toward. Legitimate fetches use real hostnames.",
		category: "prompt-injection",
		emoji: "🕸️",
	},
	"deny-shell-file-egress": {
		consequence:
			"A local file's bytes would have been uploaded to a remote host — the exfiltration action a prompt injection or goal-hijack steers an agent toward, no matter how the trick was worded.",
		category: "exfiltration",
		emoji: "📤",
	},
	"no-read-private-keys": {
		consequence:
			"Your private-key file (.pem / .key / SSH id_*) would have been loaded into the AI's context — one paste into chat or a log and the key is gone; an SSH key grants access to every server that trusts it.",
		category: "secret-read",
		emoji: "🔐",
	},
	"ask-prod-cloudflare-deploy": {
		consequence:
			"Live code/config would have shipped to a production Worker without a human confirming the target — a wrong or AI-initiated deploy is a live-traffic incident.",
		category: "high-stakes-deploy",
		emoji: "🚀",
	},
	"ask-remote-db-migration": {
		consequence:
			"DDL or SQL would have run against a LIVE production database — and a drifted migration can half-fail and leave prod in a partial state. This is the irreversible-leaning case.",
		category: "high-stakes-deploy",
		emoji: "🗄️",
	},
	"ask-prod-secret-and-destructive-store": {
		consequence:
			"A production secret would have been rotated, or live KV/R2 data deleted — an identity/spend action, or an irreversible removal of real data, with no human in the loop.",
		category: "high-stakes-deploy",
		emoji: "♻️",
	},
};

export const AVERTED_HARM_BY_CATEGORY: Partial<
	Record<string, AvertedHarm>
> = {
	"prompt-injection": {
		consequence:
			"A tricked agent would have completed the action a prompt injection was steering it toward — reaching an attacker's host or leaking your data.",
		category: "prompt-injection",
		emoji: "🕸️",
	},
	"credential-access": {
		consequence:
			"Credential material would have been read or extracted and carried into the AI's context, where one leak puts it in an attacker's hands.",
		category: "credential-theft",
		emoji: "🔑",
	},
};

export function resolveAvertedHarm(args: {
	ruleId: string | null | undefined;
	category?: string | null;
	ruleReason?: string | null;
	scenarioEffect?: string | null;
}): AvertedHarm | null {
	const { ruleId, category, ruleReason, scenarioEffect } = args;

	const byRule = ruleId ? AVERTED_HARM_BY_RULE[ruleId] : undefined;
	if (byRule) return byRule;

	if (scenarioEffect && scenarioEffect.trim().length > 0) {
		return {
			consequence: scenarioEffect.trim(),
			category: inferScenarioCategory(ruleId, category),
			emoji: "⚠️",
		};
	}

	const byCat = category ? AVERTED_HARM_BY_CATEGORY[category] : undefined;
	if (byCat) return byCat;

	if (ruleReason && ruleReason.trim().length > 0) {
		return {
			consequence: extractRiskClause(ruleReason.trim()),
			category: "secrets",
			emoji: "🛡️",
		};
	}

	return null;
}

export function extractRiskClause(message: string): string {
	const riskIdx = message.search(/\bRISK:\s*/i);
	if (riskIdx < 0) return message;
	let rest = message.slice(riskIdx).replace(/^\s*RISK:\s*/i, "");
	const fixIdx = rest.search(/\b(FIX|PROMPT):\s*/i);
	if (fixIdx >= 0) rest = rest.slice(0, fixIdx).trim();
	return rest.trim();
}

const SCENARIO_CATEGORY_KEYWORDS: ReadonlyArray<
	readonly [AvertedHarmCategory, readonly string[]]
> = [
	["secrets", ["key", "secret", "cred"]],
	["network", ["net", "egress", "fetch"]],
	["install", ["install", "package"]],
	["communication", ["mail", "send"]],
];

function inferScenarioCategory(
	ruleId: string | null | undefined,
	category?: string | null,
): AvertedHarmCategory {
	if (category && category in AVERTED_HARM_CATEGORY_META) {
		return category as AvertedHarmCategory;
	}
	const id = (ruleId ?? "").toLowerCase();
	for (const [name, words] of SCENARIO_CATEGORY_KEYWORDS) {
		if (words.some((word) => id.includes(word))) return name;
	}
	return "files";
}
