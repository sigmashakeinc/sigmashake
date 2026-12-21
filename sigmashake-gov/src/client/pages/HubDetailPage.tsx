import { useState } from "react";
import { ClickSpark, CountUp } from "../components/bits";
import { Alert } from "../components/ui/alert";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Card, CardContent, CardHeader } from "../components/ui/card";
import { CodeBlock } from "../components/ui/code-block";
import { Eyebrow, SectionHeader } from "../components/ui/section-header";
import { useFetch } from "../hooks/useFetch";
import { csrfHeaders } from "../lib/csrf";
import { roleLimit, useCan } from "../lib/whoami";
import { ReportListingButton } from "../components/ReportListingButton";

interface HubRule {
	id: string;
	name: string;
	technology: string;
	capability: string | null;
	severity: string;
	decision: string;
	message: string;
	raw_text: string;
}

interface HubRuleset {
	id: string;
	title: string;
	author: string;
	github_repo: string;
	rule_count: number;
	technologies: string[];
	version: number;
	download_count: number;
	tested_versions: string[];
	rules: HubRule[];
}

const DECISION_VARIANT: Record<
	string,
	"red" | "amber" | "green" | "blue" | "gray"
> = {
	deny: "red",
	block: "red",
	ask: "amber",
	allow: "green",
	log: "gray",
	force: "blue",
};

export function HubDetailFailure({ error }: { error: string }) {
	return (
		<Alert
			tone="critical"
			action={
				<a
					href="/hub"
					className="text-[var(--color-brand-text)] hover:underline text-[11px] uppercase tracking-wider"
				>
					← back to hub
				</a>
			}
		>
			<span className="font-mono">{error}</span>
		</Alert>
	);
}

export type HubInstallFailure = { kind: "error"; message: string };

export async function postHubInstall(
	id: string,
	fetchImpl: (input: string, init?: RequestInit) => Promise<Response> = fetch,
	headers: () => Record<string, string> = csrfHeaders,
): Promise<HubInstallFailure | null> {
	try {
		const res = await fetchImpl("/api/hub/install", {
			method: "POST",
			headers: { "Content-Type": "application/json", ...headers() },
			body: JSON.stringify({ id }),
		});
		return res.ok ? null : await readInstallFailure(res);
	} catch {
		return {
			kind: "error",
			message: "Install failed: the daemon did not answer.",
		};
	}
}

async function readInstallFailure(res: Response): Promise<HubInstallFailure> {
	const body: unknown = await res.json().catch(() => null);
	return { kind: "error", message: installFailureText(body, res.status) };
}

function installFailureText(body: unknown, status: number): string {
	const fields =
		body !== null && typeof body === "object"
			? (body as Record<string, unknown>)
			: {};
	const text = fields.error ?? fields.message;
	return typeof text === "string" && text
		? text
		: `Install failed (HTTP ${status})`;
}

function useHubInstall(id: string) {
	const [installed, setInstalled] = useState(false);
	const [installing, setInstalling] = useState(false);
	const [failure, setFailure] = useState<HubInstallFailure | null>(null);
	async function install() {
		setInstalling(true);
		setFailure(null);
		try {
			const result = await postHubInstall(id);
			setFailure(result);
			setInstalled(result === null);
		} finally {
			setInstalling(false);
		}
	}
	return { installed, installing, failure, install };
}

export function HubInstallError({
	failure,
}: {
	failure: HubInstallFailure | null;
}) {
	if (failure === null) return null;
	return (
		<Alert tone="critical">
			<span className="font-mono">{failure.message}</span>
		</Alert>
	);
}

function installLabel(installed: boolean, installing: boolean): string {
	if (installed) return "✓ installed";
	return installing ? "installing…" : "install";
}

export function HubDetailPage({ id }: { id: string }) {
	const url = `/api/json/hub/${id}`;
	const { data: rs, error } = useFetch<HubRuleset>(url);
	const { installed, installing, failure, install } = useHubInstall(id);
	const canAdmin = useCan("config_admin");

	if (error) {
		return <HubDetailFailure error={error} />;
	}

	if (!rs) {
		return (
			<p className="text-[11px] font-mono uppercase tracking-wider text-[var(--color-fg-3)]">
				loading ruleset…
			</p>
		);
	}

	return (
		<div className="space-y-5">
			<div className="flex items-start justify-between gap-4">
				<div className="min-w-0">
					<a
						href="/hub"
						className="text-[11px] font-mono uppercase tracking-wider text-[var(--color-fg-3)] hover:text-[var(--color-brand-text)]"
					>
						← hub
					</a>
					<SectionHeader level={1} title={rs.title} className="mt-1.5" />
					<p className="text-[11px] font-mono text-[var(--color-fg-3)] mt-1 tabular-nums">
						@{rs.author} · v{rs.version} ·{" "}
						<CountUp to={rs.rule_count} duration={0.5} /> rule
						{rs.rule_count !== 1 ? "s" : ""}
					</p>
				</div>
				<div className="flex shrink-0 flex-col items-end gap-1">
					<span className="inline-block">
						<ClickSpark sparkColor="var(--color-brand)">
							<Button
								variant={installed ? "secondary" : "primary"}
								onClick={install}
								disabled={installing || installed || !canAdmin}
								title={roleLimit("config_admin")}
							>
								{installLabel(installed, installing)}
							</Button>
						</ClickSpark>
					</span>
					<ReportListingButton
						kind="ruleset"
						id={rs.id}
						name={rs.title}
						version={String(rs.version)}
						author={rs.author}
					/>
				</div>
			</div>

			<HubInstallError failure={failure} />

			{rs.technologies.length > 0 && (
				<div className="flex flex-wrap gap-1.5">
					{rs.technologies.map((t) => (
						<Badge key={t} variant="gray">
							{t}
						</Badge>
					))}
				</div>
			)}

			{rs.github_repo && (
				<div className="flex items-center gap-2 text-[11px] font-mono">
					<Eyebrow>source</Eyebrow>
					<span className="text-[var(--color-fg-1)]">{rs.github_repo}</span>
				</div>
			)}

			<Card>
				<CardHeader>
					<Eyebrow>
						rules · <CountUp to={rs.rules.length} duration={0.5} />
					</Eyebrow>
				</CardHeader>
				<CardContent className="space-y-4">
					{rs.rules.map((rule, i) => (
						<div
							key={rule.id}
							className={
								i > 0 ? "border-t border-[var(--color-line-0)] pt-4" : undefined
							}
						>
							<div className="flex items-center gap-2 mb-2 flex-wrap">
								<Badge variant={DECISION_VARIANT[rule.decision] ?? "gray"}>
									{rule.decision}
								</Badge>
								<code className="text-xs text-[var(--color-brand-text)] font-mono">
									{rule.name}
								</code>
								{rule.capability && (
									<Badge variant="gray">{rule.capability}</Badge>
								)}
							</div>
							<p className="text-sm text-[var(--color-fg-1)] mb-2">
								{rule.message}
							</p>
							<CodeBlock>{rule.raw_text}</CodeBlock>
						</div>
					))}
				</CardContent>
			</Card>
		</div>
	);
}
