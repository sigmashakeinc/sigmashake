import { useEffect, useRef, useState } from "react";
import type { RefObject } from "react";
import { BrandLogo } from "../brand/BrandLogo";
import { csrfHeaders } from "../lib/csrf";
import { fetchNoteWrite } from "../lib/shared-get";
import type { WizardState } from "../hooks/useWizardState";
import { clearDraft, draftKey, loadDraft, mergeDraft, saveDraft } from "../lib/nav-state";
import { ShinyText, SpotlightCard, StarBorder } from "../components/bits";
import { Alert } from "../components/ui/alert";
import { Card } from "../components/ui/card";
import { Input, Label } from "../components/ui/field";
import { roleLimit, useCan } from "../lib/whoami";

const _WIZARD_DATA_LOCATION_KEY = draftKey("/", "wizard-data-location");

interface _NavigatorWithUAData extends Navigator {
	userAgentData?: { platform?: string };
}

function _isLikelyWindows(): boolean {
	if (typeof navigator === "undefined") return false;
	const nav = navigator as _NavigatorWithUAData;
	const platformHint = nav.userAgentData?.platform ?? nav.userAgent;
	return /win/i.test(platformHint);
}

function _defaultDataHomeDisplay(): string {
	return _isLikelyWindows() ? String.raw`%USERPROFILE%\.sigmashake` : "~/.sigmashake";
}

function WizardTroubleshootingDetail() {
	return (
		<p className="wizard-error-detail">
			If this keeps happening, it&#39;s usually a local daemon or
			filesystem issue, not your network — check that{" "}
			<code className="wizard-code">ssg serve</code> is running and
			that the data location is a folder your account can write to.
			{_isLikelyWindows() && (
				<>
					{" "}
					On Windows this does not mean you need to run as
					Administrator — close SigmaShake Desktop (and any running{" "}
					<code className="wizard-code">ssg daemon</code>) and retry,
					or pick a data location under your own user profile.
				</>
			)}{" "}
			Still stuck? See{" "}
			<a
				href="https://docs.sigmashake.com/install-windows/#troubleshooting"
				target="_blank"
				rel="noopener noreferrer"
				className="wizard-link"
			>
				docs.sigmashake.com/install-windows
			</a>{" "}
			or contact{" "}
			<a
				href="https://sigmashake.com/support"
				target="_blank"
				rel="noopener noreferrer"
				className="wizard-link"
			>
				sigmashake.com/support
			</a>
			.
		</p>
	);
}

interface DataLocationStepProps {
	initialDataHome: string | null;
	onComplete: (dataHome: string) => void;
	headingRef?: RefObject<HTMLHeadingElement | null>;
}

export function DataLocationStep({
	initialDataHome,
	onComplete,
	headingRef,
}: DataLocationStepProps) {
	const [dataHome, setDataHome] = useState(() => {
		const saved = loadDraft(_WIZARD_DATA_LOCATION_KEY);
		return mergeDraft({ dataHome: initialDataHome ?? "" }, saved)
			.dataHome as string;
	});
	const [submitting, setSubmitting] = useState(false);
	const [error, setError] = useState<string | null>(null);
	const submittingRef = useRef(false);
	const canAdmin = useCan("config_admin");

	async function handleContinue() {
		if (!canAdmin || submittingRef.current) return;
		submittingRef.current = true;
		setSubmitting(true);
		setError(null);
		try {
			const patch: Record<string, unknown> = { setupCompleted: true };
			const trimmed = dataHome.trim();
			if (trimmed) patch.dataHome = trimmed;

			const res = await fetchNoteWrite("/api/json/wizard-state", {
				method: "POST",
				headers: { "Content-Type": "application/json", ...csrfHeaders() },
				body: JSON.stringify(patch),
			});
			if (!res.ok) {
				setError(`Could not save settings (HTTP ${res.status}). Please try again.`);
				return;
			}
			clearDraft(_WIZARD_DATA_LOCATION_KEY);
			onComplete(trimmed);
		} catch {
			setError("Network error — please check your connection and try again.");
		} finally {
			submittingRef.current = false;
			setSubmitting(false);
		}
	}

	return (
		<div className="wizard-step" data-testid="wizard-data-location-step">
			<div className="wizard-step-header">
				<h2 className="wizard-step-title" ref={headingRef} tabIndex={-1}>
					{WIZARD_STEP_NAMES["data-location"]}
				</h2>
				<p className="wizard-step-subtitle">
					SigmaShake stores governance data, audit logs, and local config under
					a data home directory. The default is{" "}
					<code className="wizard-code">{_defaultDataHomeDisplay()}</code>.
				</p>
			</div>

			<SpotlightCard className="!p-0 !border-0 !bg-transparent !rounded-none">
			<Card className="p-4">
				<Label className="wizard-field-label" htmlFor="wizard-data-home">
					Data location{" "}
					<span className="wizard-field-optional">(optional)</span>
				</Label>
				<Input
					id="wizard-data-home"
					type="text"
					placeholder={_defaultDataHomeDisplay()}
					value={dataHome}
					onChange={(e) => {
						setDataHome(e.target.value);
						saveDraft(_WIZARD_DATA_LOCATION_KEY, { dataHome: e.target.value });
					}}
					data-testid="wizard-data-home-input"
					autoComplete="off"
					spellCheck={false}
				/>
				<p className="wizard-field-hint">
					Leave blank to use the default. This setting is informational — the
					CLI and <code className="wizard-code">ssg serve</code> resolver own
					actual data relocation. Changing this field does not move existing
					data on disk.
				</p>
			</Card>
			</SpotlightCard>

			{error && (
				<Alert tone="critical" className="wizard-error">
					<p>{error}</p>
					<WizardTroubleshootingDetail />
				</Alert>
			)}

			<div className="wizard-actions">
				<StarBorder
					as="button"
					type="button"
					disabled={submitting || !canAdmin}
					title={roleLimit("config_admin")}
					onClick={() => void handleContinue()}
					data-testid="wizard-setup-continue-btn"
					innerClassName="py-[10px] px-[24px] text-[14px] font-semibold"
					style={{ opacity: submitting ? 0.55 : 1, cursor: submitting ? "default" : "pointer" }}
				>
					{submitting ? "Saving…" : "Get Started"}
				</StarBorder>
			</div>
		</div>
	);
}

type WizardStep = "data-location" | "done";

const WIZARD_STEP_NAMES: Record<WizardStep, string> = {
	"data-location": "Data Location",
	done: "You're all set",
};

interface WizardPageProps {
	wizardState: WizardState;
	onDone: () => void;
}

export function WizardPage({ wizardState, onDone }: WizardPageProps) {
	const [step, setStep] = useState<WizardStep>("data-location");
	const stepHeadingRef = useRef<HTMLHeadingElement | null>(null);
	const isInitialStepRender = useRef(true);

	useEffect(() => {
		if (isInitialStepRender.current) {
			isInitialStepRender.current = false;
			return;
		}
		stepHeadingRef.current?.focus({ preventScroll: true });
	}, [step]);

	function handleDataLocationDone(_dataHome: string) {
		setStep("done");
		onDone();
	}

	return (
		<div
			className="wizard-shell"
			data-testid="wizard-shell"
			role="dialog"
			aria-modal="true"
			aria-label="SigmaShake setup"
		>
			<div className="wizard-container">
				<div className="wizard-brand">
					<BrandLogo size={32} decorative />
					<span className="wizard-brand-name">
						<ShinyText text="SigmaShake" />
					</span>
				</div>

				<div
					className="sr-only"
					role="status"
					aria-live="polite"
					data-testid="wizard-step-announcement"
				>
					{`Step: ${WIZARD_STEP_NAMES[step]}`}
				</div>

				{step === "data-location" && (
					<DataLocationStep
						initialDataHome={wizardState.dataHome}
						onComplete={handleDataLocationDone}
						headingRef={stepHeadingRef}
					/>
				)}

				{step === "done" && (
					<div className="wizard-step" data-testid="wizard-done-step">
						<div className="wizard-step-header">
							<h2
								className="wizard-step-title"
								ref={stepHeadingRef}
								tabIndex={-1}
							>
								{WIZARD_STEP_NAMES.done}
							</h2>
							<p className="wizard-step-subtitle">
								Opening your SigmaShake dashboard…
							</p>
						</div>
					</div>
				)}
			</div>
		</div>
	);
}
