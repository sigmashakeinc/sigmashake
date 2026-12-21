import { ClickSpark, ElectricBorder } from "../components/bits";
import { Alert } from "../components/ui/alert";
import { buttonClass } from "../components/ui/button";
import { Card, CardContent } from "../components/ui/card";
import { CodeBlock } from "../components/ui/code-block";

const HUB_SUBMIT_URL = "https://github.com/sigmashakeinc/sigmashake/issues/new";
const PLUGIN_DOCS_URL = "https://docs.sigmashake.com/plugins/publishing";

interface Step {
	cmd: string;
	title: string;
	detail: string;
}

const STEPS: Step[] = [
	{
		cmd: "ssg plugins init my-plugin",
		title: "Scaffold",
		detail: "Creates plugin.toml plus a src/ template you can edit.",
	},
	{
		cmd: "ssg plugins build",
		title: "Build & sign",
		detail:
			"Bundles src/ into dist/<id>-<version>.tar.gz and an Ed25519-signed plugin.json.",
	},
	{
		cmd: "ssg plugins publish",
		title: "Publish",
		detail:
			"Pushes the source, cuts a GitHub release for the artifact, and prints the release URLs. It opens a submission form only when SSG_HUB_API_URL names a hub server that you run.",
	},
];

export function PluginPublishPage() {
	return (
		<div className="mx-auto max-w-2xl space-y-5">
			<div>
				<a
					href="/plugins"
					className="text-[11px] font-mono uppercase tracking-wider text-[var(--ds-text-secondary)] hover:text-[var(--ds-text-primary)] hover:underline"
				>
					← plugins
				</a>
				<h1 className="mt-2 text-xl font-medium tracking-tight text-[var(--ds-text-primary)]">
					Publish a plugin
				</h1>
				<p className="mt-1 font-mono text-[12px] text-[var(--color-fg-3)]">
					build, sign, and submit a dashboard plugin through the SigmaShake repository
				</p>
			</div>

			<Card>
				<CardContent>
					<h2 className="text-sm font-medium text-[var(--color-fg-1)]">
						Build it with the ssg CLI
					</h2>
					<p className="mt-1 text-xs text-[var(--color-fg-3)]">
						Plugins are built, signed, and released from your machine — the CLI
						runs the whole flow. Run these from your plugin's directory:
					</p>
					<ol className="mt-3 space-y-3">
						{STEPS.map((step, i) => (
							<li key={step.cmd} className="flex gap-3">
								<span className="mt-0.5 flex h-5 w-5 shrink-0 items-center justify-center rounded-full border border-[var(--color-line-1)] font-mono text-[11px] text-[var(--color-fg-3)]">
									{i + 1}
								</span>
								<div className="min-w-0 flex-1">
									<div className="text-xs font-medium text-[var(--color-fg-1)]">
										{step.title}
									</div>
									<CodeBlock className="mt-1 px-2.5 py-1.5">
										<code className="font-mono text-[var(--ds-text-primary)]">
											{step.cmd}
										</code>
									</CodeBlock>
									<p className="mt-1 text-[11px] text-[var(--color-fg-3)]">
										{step.detail}
									</p>
								</div>
							</li>
						))}
					</ol>
				</CardContent>
			</Card>

			<ElectricBorder color="var(--color-warning)" borderRadius={8}>
				<Alert tone="warn" className="px-3 py-2 text-xs">
					First time publishing? Create your signing key with{" "}
					<code className="font-mono">ssg keys generate</code>. The build
					step signs your plugin with this Ed25519 key.
				</Alert>
			</ElectricBorder>

			<Card>
				<CardContent>
					<h2 className="text-sm font-medium text-[var(--color-fg-1)]">
						Share your plugin
					</h2>
					<p className="mt-1 text-xs text-[var(--color-fg-3)]">
						<code className="font-mono text-[var(--color-fg-2)]">
							ssg plugins publish
						</code>{" "}
						prints the release URLs once your release is up. It opens a
						submission form only when SSG_HUB_API_URL names a hub server that
						you run. Otherwise, share the repository and the release link. To
						ask for a listing in the SigmaShake repository, open an issue:
					</p>
					<span className="mt-3 inline-block">
						<ClickSpark sparkColor="var(--ds-link)">
							<a
								href={HUB_SUBMIT_URL}
								data-tutorial="pubplug-submit"
								target="_blank"
								rel="noreferrer"
								className={buttonClass({ variant: "outline", size: "sm" })}
							>
								Open a GitHub issue
								<span aria-hidden>↗</span>
							</a>
						</ClickSpark>
					</span>
					<p className="mt-2 text-[11px] text-[var(--color-fg-4)]">
						The issue form opens in a new tab.
					</p>
				</CardContent>
			</Card>

			<p className="text-[11px] text-[var(--color-fg-3)]">
				New to plugin authoring? Read the{" "}
				<a
					href={PLUGIN_DOCS_URL}
					target="_blank"
					rel="noreferrer"
					className="text-[var(--ds-link)] hover:underline"
				>
					plugin documentation ↗
				</a>
				.
			</p>
		</div>
	);
}
