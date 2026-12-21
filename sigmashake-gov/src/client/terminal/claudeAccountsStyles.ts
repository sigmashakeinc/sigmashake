import "./claudeAccounts.css";
import type { ClaudeAccountStatus } from "./claudeAccountsClient";

export const caSmallBtn = "ss-btn ss-btn--sm ss-btn--secondary";
export const caPrimaryBtn = "ss-btn ss-btn--sm ss-btn--primary";

export const caDangerBtn = "ss-btn ss-btn--sm ss-btn--danger";

export const caInput = "ss-input";
export const caFieldLabel = "ss-label";
export const caHint = "term-ca-hint";

export const caError = "term-ca-error";

export const caCard = "ss-card term-ca-card";
export const caBanner = "term-ca-banner";

export function leftFillColor(leftPct: number | null): string {
  if (leftPct === null) return "var(--ss-interactive-muted)";
  if (leftPct <= 15) return "var(--ss-danger)";
  if (leftPct <= 40) return "var(--ss-attention)";
  return "var(--ss-success)";
}

export function caChipClass(status: ClaudeAccountStatus): string {
  return `term-ca-chip term-ca-chip--${status}`;
}
