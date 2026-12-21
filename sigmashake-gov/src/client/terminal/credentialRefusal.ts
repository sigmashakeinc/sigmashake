const REASONS: Readonly<Record<string, string>> = {
  auth: "the key was rejected",
  google_auth: "Google refused the sign-in",
  credit_low: "credit is low",
  billing_disabled: "billing is disabled",
  spend_limit: "the spend limit was reached",
  budget: "the monthly budget was reached",
  rate_limited: "it was rate limited",
  quota: "the quota is used up",
};

export function credentialRefusalReason(kind: string | undefined): string | null {
  return kind === undefined ? null : (REASONS[kind] ?? null);
}
