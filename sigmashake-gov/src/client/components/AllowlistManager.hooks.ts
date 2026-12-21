import {
  type Dispatch,
  type SetStateAction,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import {csrfHeaders} from '../lib/csrf';
import type {AllowlistEntry} from '../lib/allowlist-suggest';
import {
  type Candidate,
  addDomainCandidate,
  addPackageCandidate,
  applyOwnedCheck,
  batchHeaders,
  batchResultProblem,
  buildBatchBody,
  buildModifyBody,
  collapseOwnedRows,
  entriesFromSuggestions,
  httpFailureText,
  listLoadNote,
  pruneAfterResults,
  withoutOwnedWhenResolving,
} from '../lib/allowlist-manager-state';
import {useFetch} from '../hooks/useFetch';
import {useLiveRefetch} from '../hooks/useLiveRefetch';
import type {
  AllowlistPayload,
  BatchResponse,
  BatchResult,
  CommittedHandler,
  LiveTickHook,
  WireEntry,
} from './AllowlistManager.types';

type SetCandidates = Dispatch<SetStateAction<Candidate[]>>;

function errorText(e: unknown): string {
  return e instanceof Error ? e.message : String(e);
}

function notifyCommitted(
  json: BatchResponse,
  onCommitted: CommittedHandler | undefined,
  onResolved: (() => void) | undefined,
): void {
  onCommitted?.(json.results, Boolean(json.resolved));
  if (json.resolved) onResolved?.();
}

function revokeRequest(ruleId: string): RequestInit {
  return {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      'X-SSG-Human-Confirm': '1',
      ...csrfHeaders(),
    },
    body: JSON.stringify({ruleId}),
  };
}

export function useAllowlistData(hook: LiveTickHook | undefined) {
  const liveTick = (hook ?? useLiveRefetch)(['rules-changed']);
  const {data, error, refetch} = useFetch<AllowlistPayload>(
    '/api/json/allowlist',
    [liveTick],
  );
  const firstLoad = data === null && !error;
  return {data, refetch, loadNote: listLoadNote(data !== null, error), firstLoad};
}

export function useExistingRows(data: AllowlistPayload | null): WireEntry[] {
  return useMemo<WireEntry[]>(() => {
    const rows = data?.entries ?? [];
    return collapseOwnedRows(
      [...rows].sort((a, b) => a.display.localeCompare(b.display)),
    );
  }, [data]);
}

export function useSeedCandidates(
  seedCandidates: AllowlistEntry[] | undefined,
  setCandidates: SetCandidates,
): void {
  const seeded = useRef(false);
  useEffect(() => {
    if (seeded.current) return;
    if (!seedCandidates || seedCandidates.length === 0) return;
    seeded.current = true;
    setCandidates(entriesFromSuggestions(seedCandidates));
  }, [seedCandidates, setCandidates]);
}

export function useAddForm(
  candidates: Candidate[],
  setCandidates: SetCandidates,
) {
  const [addDomainInput, setAddDomainInput] = useState('');
  const [addPkgInput, setAddPkgInput] = useState('');
  const [addMsg, setAddMsg] = useState('');

  function handleAddDomain() {
    const result = addDomainCandidate(candidates, addDomainInput);
    if (!result.ok) {
      setAddMsg(result.error);
      return;
    }
    setAddMsg('');
    setAddDomainInput('');
    setCandidates(result.next);
  }

  function handleAddPackage() {
    const result = addPackageCandidate(candidates, addPkgInput);
    if (!result.ok) {
      setAddMsg(result.error);
      return;
    }
    setAddMsg('');
    setAddPkgInput('');
    setCandidates(result.next);
  }

  return {
    addDomainInput,
    setAddDomainInput,
    addPkgInput,
    setAddPkgInput,
    addMsg,
    setAddMsg,
    handleAddDomain,
    handleAddPackage,
  };
}

async function postBatch(
  candidates: Candidate[],
  seedPendingId: string | undefined,
  body: unknown,
): Promise<BatchResponse> {
  const res = await fetch('/api/allowlist/batch', {
    method: 'POST',
    headers: {...batchHeaders(candidates, seedPendingId), ...csrfHeaders()},
    body: JSON.stringify(body),
  });
  if (!res.ok) throw new Error(await httpFailureText(res));
  return (await res.json()) as BatchResponse;
}

interface CommitDeps {
  candidates: Candidate[];
  setCandidates: SetCandidates;
  seedPendingId: string | undefined;
  refetch: () => void;
  setAddMsg: (msg: string) => void;
  onResolved: (() => void) | undefined;
  onCommitted: CommittedHandler | undefined;
}

export function useCommit({
  candidates,
  setCandidates,
  seedPendingId,
  refetch,
  setAddMsg,
  onResolved,
  onCommitted,
}: CommitDeps) {
  const [commitBusy, setCommitBusy] = useState(false);
  const [commitResults, setCommitResults] = useState<BatchResult[] | null>(
    null,
  );

  const handleCommit = useCallback(async () => {
    const batchResult = buildBatchBody(candidates, seedPendingId);
    if (!batchResult.ok) {
      setAddMsg(batchResult.error);
      return;
    }
    setCommitBusy(true);
    setCommitResults(null);
    setAddMsg('');
    try {
      const json = await postBatch(candidates, seedPendingId, batchResult.body);
      const checked = withoutOwnedWhenResolving(candidates, seedPendingId).filter(
        c => c.checked,
      );
      json.results = applyOwnedCheck(json.results, checked);
      setCommitResults(json.results);
      setCandidates(prev => pruneAfterResults(prev, checked, json.results));
      refetch();
      notifyCommitted(json, onCommitted, onResolved);
    } catch (e) {
      setAddMsg(`Commit failed: ${errorText(e)}`);
    } finally {
      setCommitBusy(false);
    }
  }, [
    candidates,
    seedPendingId,
    onResolved,
    onCommitted,
    refetch,
    setAddMsg,
    setCandidates,
  ]);

  return {commitBusy, commitResults, handleCommit};
}

export function useEntryActions(refetch: () => void) {
  const [deleteMsg, setDeleteMsg] = useState('');
  const [modifyId, setModifyId] = useState<string | null>(null);

  async function handleDelete(entry: WireEntry) {
    setDeleteMsg('');
    try {
      const res = await fetch('/api/rules/delete', revokeRequest(entry.ruleId));
      if (!res.ok) throw new Error(await httpFailureText(res));
      refetch();
    } catch (e) {
      setDeleteMsg(`Delete failed: ${errorText(e)}`);
    }
  }

  async function handleModify(entry: WireEntry, newOverride: boolean) {
    setModifyId(entry.ruleId);
    try {
      const body = buildModifyBody(entry, newOverride);
      const res = await fetch('/api/allowlist/batch', {
        method: 'POST',
        headers: {'Content-Type': 'application/json', ...csrfHeaders()},
        body: JSON.stringify(body),
      });
      if (!res.ok) throw new Error(await httpFailureText(res));
      const json = (await res.json()) as Partial<BatchResponse>;
      const problem = batchResultProblem(json.results?.[0]);
      refetch();
      if (problem) setDeleteMsg(`Modify failed: ${problem}`);
    } catch (e) {
      setDeleteMsg(`Modify failed: ${errorText(e)}`);
    } finally {
      setModifyId(null);
    }
  }

  return {deleteMsg, modifyId, handleDelete, handleModify};
}
