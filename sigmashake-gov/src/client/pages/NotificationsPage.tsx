import { useEffect, useRef, useState } from "react";
import { CountUp, ElectricBorder } from "../components/bits";
import { MaintenanceNotifications } from "../components/MaintenanceNotifications";
import { PendingAskNotifyToggle } from "../components/PendingAskNotifyToggle";
import { Alert } from "../components/ui/alert";
import { Card, CardContent } from "../components/ui/card";
import { Eyebrow, SectionHeader } from "../components/ui/section-header";

const PENDING_POLL_MS = 5_000;

async function readPendingCount(): Promise<number | null> {
  const res = await fetch("/api/health", { credentials: "same-origin" });
  if (!res.ok) return null;
  const body = (await res.json()) as { pending?: unknown };
  return typeof body.pending === "number" && body.pending > 0 ? body.pending : 0;
}

function usePendingCount(): number {
  const [pending, setPending] = useState(0);
  const aliveRef = useRef(true);

  useEffect(() => {
    aliveRef.current = true;
    let timer: ReturnType<typeof setInterval> | undefined;

    const tick = async () => {
      try {
        const n = await readPendingCount();
        if (n !== null && aliveRef.current) setPending(n);
      } catch (err) {
        console.warn("[notifications-page] pending poll error:", err);
      }
    };

    void tick();
    timer = setInterval(() => void tick(), PENDING_POLL_MS);
    return () => {
      aliveRef.current = false;
      if (timer) clearInterval(timer);
    };
  }, []);

  return pending;
}

export function NotificationsPage() {
  const pending = usePendingCount();

  return (
    <div className="space-y-4">
      <div>
        <SectionHeader level={1} title="Notifications" />
        <p className="mt-1 text-sm leading-relaxed text-[var(--ds-text-secondary)]">
          Things that need your attention — rule drift, audit log capacity,
          daemon health, noisy rules. We update this list whenever something
          changes.
        </p>
      </div>

      {pending > 0 ? (
        <ElectricBorder borderRadius={10} color="var(--ds-decision-block)">
          <Alert
            tone="critical"
            role="status"
            aria-live="polite"
            data-testid="pending-ask-accent"
          >
            <CountUp to={pending} duration={0.6} /> session approval
            {pending === 1 ? "" : "s"} waiting — a session is blocked on your
            decision.
          </Alert>
        </ElectricBorder>
      ) : null}

      <div data-tutorial="notif-list">
        <MaintenanceNotifications showEmptyState hideHeader />
      </div>

      <section data-reveal>
        <Eyebrow as="h2" className="mb-3">Notification settings</Eyebrow>
        <Card>
          <CardContent>
            <PendingAskNotifyToggle />
          </CardContent>
        </Card>
      </section>
    </div>
  );
}
