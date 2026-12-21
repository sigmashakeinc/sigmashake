import { useState } from "react";
import { ClickSpark, ElectricBorder } from "../components/bits";
import { Alert } from "../components/ui/alert";
import { Button } from "../components/ui/button";
import { Card, CardContent } from "../components/ui/card";
import { Input, Label } from "../components/ui/field";
import { SectionHeader } from "../components/ui/section-header";
import { csrfHeaders } from "../lib/csrf";
import { readJsonBody } from "../lib/utils";
import { roleLimit, useCan } from "../lib/whoami";

interface PublishResult {
	ok: boolean;
	id?: string;
	error?: string;
	message?: string;
}

function ElectricBorderWhenFailed({
	failed,
	children,
}: {
	failed: boolean;
	children: React.ReactNode;
}) {
	if (!failed) return <>{children}</>;
	return (
		<ElectricBorder color="var(--color-decision-block)" borderRadius={8}>
			{children}
		</ElectricBorder>
	);
}

export async function publishRepo(repoUrl: string): Promise<PublishResult> {
	const res = await fetch("/api/hub/publish", {
		method: "POST",
		headers: { "Content-Type": "application/json", ...csrfHeaders() },
		body: JSON.stringify({ repo_url: repoUrl }),
	});
	const data = await readJsonBody<PublishResult>(res);
	if (!res.ok) {
		return { ...data, ok: false, error: data?.error ?? `HTTP ${res.status}` };
	}
	return data ?? { ok: false, error: "response is not JSON" };
}

export function HubPublishPage() {
	const [repoUrl, setRepoUrl] = useState("");
	const [submitting, setSubmitting] = useState(false);
	const [result, setResult] = useState<PublishResult | null>(null);
	const canAdmin = useCan("config_admin");

	async function publish(e: React.FormEvent) {
		e.preventDefault();
		if (!repoUrl.trim() || !canAdmin) return;
		setSubmitting(true);
		setResult(null);
		try {
			setResult(await publishRepo(repoUrl.trim()));
		} catch (e) {
			setResult({
				ok: false,
				error: e instanceof Error ? e.message : "Unknown error",
			});
		} finally {
			setSubmitting(false);
		}
	}

	return (
		<div className="max-w-md mx-auto space-y-5">
			<div>
				<a
					href="/hub"
					className="text-[11px] font-mono uppercase tracking-wider text-[var(--color-fg-3)] hover:text-[var(--color-brand-text)]"
				>
					← hub
				</a>
				<SectionHeader level={1} title="Publish Ruleset" className="mt-2" />
				<p className="text-[12px] text-[var(--color-fg-3)] mt-1 font-mono">
					publish a github repository containing .rules files to the hub
				</p>
			</div>

			<Card>
				<CardContent>
					<form onSubmit={publish} className="space-y-4">
						<div>
							<Label htmlFor="hubpub-repo-url">github repository url</Label>
							<Input
								id="hubpub-repo-url"
								data-tutorial="hubpub-input"
								type="url"
								placeholder="https://github.com/owner/repo"
								value={repoUrl}
								onChange={(e) => setRepoUrl(e.target.value)}
								required
								className="font-mono"
							/>
						</div>
						<span className="inline-block">
							<ClickSpark sparkColor="var(--color-brand)">
								<Button type="submit" variant="primary" disabled={submitting || !canAdmin} title={roleLimit("config_admin")}>
									{submitting ? "publishing…" : "publish to hub"}
								</Button>
							</ClickSpark>
						</span>
					</form>
				</CardContent>
			</Card>

			{result && (
				<ElectricBorderWhenFailed failed={!result.ok}>
					<Alert tone={result.ok ? "success" : "critical"}>
						<span className="font-mono text-xs">
							{result.ok ? (
								<>
									✓ published!{" "}
									{result.id && (
										<a
											href={`/hub/${result.id}`}
											className="text-[var(--color-brand-text)] hover:underline uppercase tracking-wider text-[11px] ml-2"
										>
											view ruleset →
										</a>
									)}
								</>
							) : (
								(result.message ?? result.error ?? "publish failed")
							)}
						</span>
					</Alert>
				</ElectricBorderWhenFailed>
			)}
		</div>
	);
}
