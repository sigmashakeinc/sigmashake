type SetupLike = {
  status: string;
  stage?: string;
  message?: string;
  percent?: number;
};

export type ProtectionTone = "loading" | "protected" | "attention" | "offline";

export type ProtectionState = {
  tone: ProtectionTone;
  label: string;
  title: string;
  detail: string;
  nextAction: string;
};

const FALLBACK_RETRY = "Click Retry. If it still fails, open the log and copy details.";

export function setupProtectionState(payload: SetupLike): ProtectionState {
  if (payload.status === "ready") {
    return {
      tone: "protected",
      label: "Protected",
      title: "Protected",
      detail: "SSG is on and enforcing rules for AI-agent tool calls.",
      nextAction: "You can close this window. SigmaShake will keep watching agent actions.",
    };
  }

  if (payload.status === "error") {
    if (payload.stage === "ssg-not-found") {
      return {
        tone: "offline",
        label: "Offline",
        title: "Protection offline",
        detail: "The local governance binary is missing, so risky AI-agent actions cannot be checked.",
        nextAction: "Reinstall SigmaShake Desktop from the signed installer, then click Retry.",
      };
    }
    if (payload.stage === "daemon-spawn-failed" || payload.stage === "daemon-failed") {
      return {
        tone: "offline",
        label: "Offline",
        title: "Protection offline",
        detail: "The local governance service did not start, so SSG cannot enforce checks yet.",
        // Copy-pasteable next step (OI-013): `ssg probe onboard` prints a
        // single JSON verdict with a next step, so a stuck user is never left
        // with only "click Retry" when the seatbelt legitimately fires.
        nextAction:
          "Click Retry, or run `ssg probe onboard` in a terminal for a copy-pasteable next step.",
      };
    }
    if (payload.stage === "window-failed") {
      return {
        tone: "attention",
        label: "Needs attention",
        title: "Dashboard needs attention",
        detail: "The governance service started, but the dashboard window did not open.",
        nextAction: "Open the log or copy details. The service may still be protecting agent actions.",
      };
    }
    return {
      tone: "offline",
      label: "Offline",
      title: "Protection offline",
      detail: "SigmaShake could not confirm that SSG is enforcing checks.",
      nextAction: payload.message || FALLBACK_RETRY,
    };
  }

  if (payload.status === "downloading-ssg") {
    return {
      tone: "loading",
      label: "Setting up",
      title: "Installing protection",
      detail: `Downloading SSG${payload.percent == null ? "" : ` (${payload.percent}%)`}.`,
      nextAction: "Keep this window open. Setup continues automatically.",
    };
  }

  if (payload.status === "starting-daemon") {
    return {
      tone: "loading",
      label: "Setting up",
      title: "Starting protection",
      detail: "Starting the local governance service.",
      nextAction: "Keep this window open. The dashboard opens when protection is ready.",
    };
  }

  return {
    tone: "loading",
    label: "Setting up",
    title: "Checking protection",
    detail: "Locating the local SSG governance binary.",
    nextAction: "Keep this window open. Setup continues automatically.",
  };
}
