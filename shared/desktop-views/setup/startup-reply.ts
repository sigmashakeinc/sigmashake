import type { SetupStatus, StartupStatusReply } from "../../bun/rpc-types";

/**
 * The status that a getStartupStatus reply holds. The contract reply is
 * { hasStatus, status? }. A host that has no status yet sends hasStatus false.
 * Any other reply (undefined, null, a bare status) gives null: the view waits
 * for the setupStatus event.
 */
export function statusOfReply(reply: StartupStatusReply | null | undefined): SetupStatus | null {
  if (reply === null || reply === undefined || reply.hasStatus !== true) return null;
  return reply.status ?? null;
}
