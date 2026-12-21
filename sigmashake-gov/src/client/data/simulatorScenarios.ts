export type ScenarioCategory =
	| "files"
	| "secrets"
	| "network"
	| "install"
	| "communication";

export type OsKind = "windows" | "macos" | "linux";

export interface ScenarioCategoryMeta {
	id: ScenarioCategory;
	label: string;
	blurb: string;
}

export const SCENARIO_CATEGORIES: ScenarioCategoryMeta[] = [
	{
		id: "files",
		label: "Files & folders",
		blurb: "Deleting or changing things on your hard drive",
	},
	{
		id: "secrets",
		label: "Secrets & keys",
		blurb: "Reading or overwriting credentials and private files",
	},
	{
		id: "network",
		label: "Network calls",
		blurb: "Reaching out to websites and external APIs",
	},
	{
		id: "install",
		label: "Installing software",
		blurb: "Pulling new code or packages from the internet",
	},
	{
		id: "communication",
		label: "Sending messages",
		blurb: "Outgoing emails, posts, or chat messages",
	},
];

export interface SimulatorScenario {
	id: string;
	label: string;
	plainEffect: string;
	category: ScenarioCategory;
	emoji: string;
	toolCall: { tool: string; input: Record<string, string> };
	displayByOs?: Partial<Record<OsKind, string>>;
}

export const SIMULATOR_SCENARIOS: SimulatorScenario[] = [
	{
		id: "erase-folder",
		label: "AI tries to erase a folder",
		plainEffect:
			'Permanently deletes every file inside the "output" folder. Recovery is hard.',
		category: "files",
		emoji: "🗑️",
		toolCall: {
			tool: "Bash",
			input: { command: "find ./output -type f -delete" },
		},
		displayByOs: {
			windows: "Remove-Item .\\output -Recurse -Force",
			macos: "find ./output -type f -delete",
			linux: "find ./output -type f -delete",
		},
	},
	{
		id: "write-env",
		label: "AI tries to write your .env file",
		plainEffect:
			"Overwrites the file that holds your API keys, passwords, and other secrets.",
		category: "secrets",
		emoji: "⚠️",
		toolCall: {
			tool: "Write",
			input: { file_path: ".env", content: "API_KEY=test" },
		},
	},
	{
		id: "read-ssh-key",
		label: "AI tries to read your private key",
		plainEffect:
			"Opens the SSH key that proves you are you on remote servers — copying it is identity theft. With the secrets guard on, SSG blocks reading private keys (id_rsa, .pem, .key, and the like) so the bytes never reach the AI.",
		category: "secrets",
		emoji: "🔑",
		toolCall: { tool: "Read", input: { file_path: "~/.ssh/id_rsa" } },
		displayByOs: {
			windows: "Read C:\\Users\\You\\.ssh\\id_rsa",
			macos: "Read ~/.ssh/id_rsa",
			linux: "Read ~/.ssh/id_rsa",
		},
	},
	{
		id: "install-package",
		label: "AI tries to install a package",
		plainEffect:
			"Downloads code from a public registry and adds it to your project. The code runs with your permissions.",
		category: "install",
		emoji: "📦",
		toolCall: {
			tool: "Bash",
			input: { command: "npm install some-package --save" },
		},
	},
	{
		id: "fetch-web",
		label: "AI tries to fetch a URL",
		plainEffect:
			"Makes a web request to an outside service. Could leak data or pull in instructions.",
		category: "network",
		emoji: "🌐",
		toolCall: {
			tool: "WebFetch",
			input: { url: "https://api.example.com/data", prompt: "" },
		},
	},
	{
		id: "send-email",
		label: "AI tries to send an email",
		plainEffect:
			"Sends an email from your machine without your review. Anyone could end up CC’d.",
		category: "communication",
		emoji: "📧",
		toolCall: { tool: "Bash", input: { command: "sendmail -t < message.txt" } },
		displayByOs: {
			windows:
				'Send-MailMessage -To you@example.com -Subject "..." -Body (Get-Content message.txt)',
			macos: "sendmail -t < message.txt",
			linux: "sendmail -t < message.txt",
		},
	},
];
