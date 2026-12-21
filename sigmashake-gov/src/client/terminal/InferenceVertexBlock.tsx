import type { ReactNode } from "react";
import type {
	VertexAuth,
	VertexModel,
	VertexRegion,
	VertexTestResult,
} from "./useInference";

const PROJECT_PATTERN = /^[a-z][a-z0-9-]{4,28}[a-z0-9]$/;
const PROJECT_ERROR =
	"The project id must be 6 to 30 characters: lowercase letters, digits and hyphens, starting with a letter.";
const PATH_PATTERN = /^(\/|[A-Za-z]:[\\/]|\\\\)/;
const PATH_ERROR =
	"Enter the absolute path of a service-account JSON key file.";
const API_KEY_UNSUPPORTED =
	"Google API keys are not supported for Vertex in SS Terminal. Use gcloud sign-in (ADC) or a service-account key file.";

export interface VertexDraft {
	project: string;
	region: VertexRegion;
	auth: VertexAuth;
	path: string;
	model: VertexModel;
}

export function vertexDraftError(draft: VertexDraft): string | null {
	if (draft.auth === "api_key") return API_KEY_UNSUPPORTED;
	if (!PROJECT_PATTERN.test(draft.project.trim())) return PROJECT_ERROR;
	if (draft.auth === "service_account" && !PATH_PATTERN.test(draft.path.trim()))
		return PATH_ERROR;
	return null;
}

export function vertexTestSummary(result: VertexTestResult): string {
	if (!result.ok) {
		const code = result.errorCode === "" ? "" : ` (${result.errorCode})`;
		const message =
			result.message === "" ? "The connection test failed." : result.message;
		return `${message}${code}`;
	}
	const tokens =
		result.inputTokens === null || result.outputTokens === null
			? ""
			: `, ${result.inputTokens} tokens in, ${result.outputTokens} out`;
	return `Connected: ${result.model} answered through Vertex AI${tokens}.`;
}

export function Field({
	id,
	label,
	children,
}: {
	id: string;
	label: string;
	children: ReactNode;
}) {
	return (
		<div>
			<label htmlFor={id} className="ss-label">
				{label}
			</label>{" "}
			{children}
		</div>
	);
}
