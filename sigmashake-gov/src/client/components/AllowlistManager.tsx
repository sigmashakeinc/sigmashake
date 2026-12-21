import {useMemo, useState} from 'react';
import {
  type AllowlistEntry,
  suggestEntries,
} from '../lib/allowlist-suggest';
import type {Candidate} from '../lib/allowlist-manager-state';
import {
  useAddForm,
  useAllowlistData,
  useCommit,
  useEntryActions,
  useExistingRows,
  useSeedCandidates,
} from './AllowlistManager.hooks';
import {
  AddSection,
  EntriesSection,
  PendingBanner,
} from './AllowlistManager.parts';
import type {
  BatchResult,
  CommittedHandler,
  LiveTickHook,
} from './AllowlistManager.types';
import {Button} from './ui/button';
import {BuiltinOwnedRows, decodeBuiltinRows} from './BuiltinOwnedRows';

export type {BatchResult, LiveTickHook} from './AllowlistManager.types';
export {
  commitResultLine,
  priorityTierLabel,
} from './AllowlistManager.parts';

export interface AllowlistManagerProps {
  seedPendingId?: string;
  seedCandidates?: AllowlistEntry[];
  onResolved?: () => void;
  onCommitted?: CommittedHandler;
  useLiveTick?: LiveTickHook;
}

export function AllowlistManager({
  seedPendingId,
  seedCandidates,
  onResolved,
  onCommitted,
  useLiveTick,
}: AllowlistManagerProps) {
  const {data, refetch, loadNote, firstLoad} = useAllowlistData(useLiveTick);
  const [candidates, setCandidates] = useState<Candidate[]>([]);

  useSeedCandidates(seedCandidates, setCandidates);
  const existing = useExistingRows(data);
  const form = useAddForm(candidates, setCandidates);
  const commit = useCommit({
    candidates,
    setCandidates,
    seedPendingId,
    refetch,
    setAddMsg: form.setAddMsg,
    onResolved,
    onCommitted,
  });
  const actions = useEntryActions(refetch);

  return (
    <div className="space-y-4">
      {Boolean(seedPendingId) && <PendingBanner />}

      <BuiltinOwnedRows rows={decodeBuiltinRows(data)} />

      <EntriesSection
        existing={existing}
        modifyId={actions.modifyId}
        onModify={actions.handleModify}
        onDelete={actions.handleDelete}
        deleteMsg={actions.deleteMsg}
        loadNote={loadNote}
        noData={data === null}
        firstLoad={firstLoad}
      />

      <AddSection
        candidates={candidates}
        setCandidates={setCandidates}
        seedPendingId={seedPendingId}
        addDomainInput={form.addDomainInput}
        onDomainInput={form.setAddDomainInput}
        onAddDomain={form.handleAddDomain}
        addPkgInput={form.addPkgInput}
        onPkgInput={form.setAddPkgInput}
        onAddPackage={form.handleAddPackage}
        addMsg={form.addMsg}
        commitResults={commit.commitResults}
        commitBusy={commit.commitBusy}
        onCommit={commit.handleCommit}
      />
    </div>
  );
}

export interface AllowlistSeederProps {
  tool: string;
  input: Record<string, unknown>;
  pendingId: string;
  onResolved?: () => void;
  onCommitted?: ((results: BatchResult[], resolved: boolean) => void) | undefined;
  useLiveTick?: LiveTickHook;
}

export function AllowlistSeeder({
  tool,
  input,
  pendingId,
  onResolved,
  onCommitted,
  useLiveTick,
}: AllowlistSeederProps) {
  const [open, setOpen] = useState(false);
  const candidates = useMemo(
    () => suggestEntries({tool, input}),
    [tool, input],
  );

  if (candidates.length === 0) return null;

  if (!open) {
    return (
      <Button
        type="button"
        variant="secondary" size="sm"
        title="Open the allowlist checklist to lock this decision"
        onClick={() => setOpen(true)}
      >
        Allow &amp; lock…
      </Button>
    );
  }

  return (
    <div className="mt-3">
      <AllowlistManager
        seedPendingId={pendingId}
        seedCandidates={candidates}
        {...(onCommitted ? {onCommitted} : {})}
        {...(useLiveTick ? {useLiveTick} : {})}
        onResolved={() => {
          setOpen(false);
          onResolved?.();
        }}
      />
    </div>
  );
}
