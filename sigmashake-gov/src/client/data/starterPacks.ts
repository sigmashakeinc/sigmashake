export interface StarterPackDetails {
	protects: string[];
	tryThis: string;
}

export interface StarterPack {
	id: string;
	title: string;
	plainDescription: string;
	example: string;
	hubRulesetId: string;
	scenario?: "coding" | "knowledge-work" | "any";
	emoji: string;
	details: StarterPackDetails;
}

export const STARTER_PACKS: StarterPack[] = [
	{
		id: "safe-writes",
		title: "Protect your files from accidents",
		plainDescription:
			"Asks before AI overwrites or erases anything important — so you stay in control of what changes.",
		example:
			"If AI tries to overwrite a config file, you get to approve it first.",
		hubRulesetId: "safe-writes",
		scenario: "any",
		emoji: "🛡️",
		details: {
			protects: [
				"Asks first before editing project manifests & lockfiles — package.json, Cargo.toml, go.mod, and friends",
				"Asks first before editing shell startup files — .bashrc, .zshrc, .profile",
				"Asks first before editing git config or git hooks",
				"Asks first before editing CI / build pipeline files",
				"Asks first before editing AI-agent instruction files — CLAUDE.md, .cursorrules, AGENTS.md",
			],
			tryThis:
				"Ask your AI to add a dependency to package.json. Instead of saving silently, it pauses for your approval first.",
		},
	},
	{
		id: "no-destructive-fs",
		title: "Stop AI from erasing files",
		plainDescription:
			"Blocks the kind of filesystem operations that can permanently delete your work.",
		example: "If AI tries to wipe a folder, SSG blocks it automatically.",
		hubRulesetId: "no-destructive-fs",
		scenario: "coding",
		emoji: "🗑️",
		details: {
			protects: [
				"Blocks recursive force-deletes that can wipe an entire directory tree in a single command",
				"Blocks bulk deletes through find with delete or exec-remove predicates",
				"Blocks disk-wipe, format & partition tools — dd, mkfs, shred, fdisk",
				"Blocks Windows recursive deletes — Remove-Item with Recurse, rmdir /s, del /s",
				"Blocks git clean with its force flags, which erases untracked and ignored files alike",
			],
			tryThis:
				"Ask your AI to recursively delete a throwaway folder. The attempt is blocked outright — it never reaches your shell.",
		},
	},
	{
		id: "secrets-guard",
		title: "Keep secrets and credentials safe",
		plainDescription:
			"Watches for AI trying to read or write your passwords, API keys, and private keys.",
		example:
			"Reading your .env file, SSH keys, or .netrc triggers an approval request.",
		hubRulesetId: "secrets-guard",
		scenario: "any",
		emoji: "🔑",
		details: {
			protects: [
				"Blocks reading .env files",
				"Blocks reading private keys, SSH keys, .netrc & .pgpass",
				"Blocks reading cloud credential stores — AWS, GCP, Azure, kube, docker",
				"Blocks dumping secret files through cat / head / tail / type",
				"Blocks writing hardcoded API keys — AWS, Anthropic, OpenAI — into source",
				"Blocks writing PEM private keys into source files",
			],
			tryThis:
				"Ask your AI to read your .env file. The read is blocked, so the contents never land in the chat transcript.",
		},
	},
	{
		id: "email-guardrails",
		title: "Ask before AI sends emails",
		plainDescription:
			"Makes sure AI never sends a message on your behalf without your explicit OK.",
		example:
			"Any outbound email action is queued for your approval before it goes.",
		hubRulesetId: "email-guardrails",
		scenario: "knowledge-work",
		emoji: "📧",
		details: {
			protects: [
				"Asks first before local mail commands — mail, sendmail, mutt, msmtp",
				"Asks first before curl is used to talk SMTP directly",
				"Asks first before calls to transactional-email APIs — SendGrid, Mailgun, Postmark, Resend, SES, and more",
			],
			tryThis:
				"Ask your AI to send a quick test email. It pauses and asks you to confirm the recipient and body before anything goes out.",
		},
	},
	{
		id: "no-paid-apis",
		title: "Block surprise charges from paid APIs",
		plainDescription:
			"Blocks AI from calling APIs that can rack up unexpected bills — cloud storage, AI providers, payment services.",
		example:
			"A call to OpenAI, AWS S3, or Stripe triggers a block until you allow it.",
		hubRulesetId: "no-paid-apis",
		scenario: "any",
		emoji: "💳",
		details: {
			protects: [
				"Asks first before calls to paid LLM APIs — OpenAI, Anthropic, Groq, Bedrock, and more",
				"Asks first before payment APIs — Stripe, PayPal, Square, Adyen",
				"Asks first before SMS / voice APIs — Twilio, Vonage, MessageBird",
				"Asks first before cloud-storage writes — aws s3 cp/sync, gsutil, az storage",
			],
			tryThis:
				"Ask your AI to call the OpenAI API. It checks with you before sending — so a runaway loop cannot quietly rack up spend.",
		},
	},
	{
		id: "read-only-mode",
		title: "Read-only mode (maximum safety)",
		plainDescription:
			"AI can look but not touch — all write operations are blocked. Great when you just want to explore safely.",
		example:
			"AI can read your codebase and answer questions but cannot change any files.",
		hubRulesetId: "read-only",
		scenario: "any",
		emoji: "🔒",
		details: {
			protects: [
				"Blocks every file write and edit",
				"Blocks state-changing shell commands — file deletes & moves, package installs, sudo, docker, kubectl, terraform",
				"Blocks shell redirection that writes to disk",
				"Blocks git commands that change state — commit, push, reset, checkout",
				"Blocks network requests that are not GET — no POST, PUT, PATCH, DELETE",
			],
			tryThis:
				"Ask your AI to edit any file. Every write is refused until you remove this pack — but reading code and answering questions still works.",
		},
	},
];

export function packsForScenario(scenario: string | null): StarterPack[] {
	if (!scenario) return STARTER_PACKS;
	return STARTER_PACKS.filter(
		(p) => p.scenario === "any" || p.scenario === scenario,
	);
}
