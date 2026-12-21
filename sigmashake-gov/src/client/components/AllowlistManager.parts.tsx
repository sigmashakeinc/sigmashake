import type {ChangeEvent, Dispatch, SetStateAction} from 'react';
import {
  type Candidate,
  batchResultProblem,
  ownedBoxShown,
  ownedDeleteLabel,
  ownedRemoveNote,
  previewForCandidate,
  removeAt,
  tierLabelForCandidate,
  toggleCheckedAt,
  toggleOverrideAt,
  toggleOwnedAt,
} from '../lib/allowlist-manager-state';
import {roleLimit, useRoleDisabled} from '../lib/whoami';
import type {BatchResult, WireEntry} from './AllowlistManager.types';
import {Button} from './ui/button';
import {Checkbox} from './ui/check';
import {Input} from './ui/field';
import {Eyebrow} from './ui/section-header';
import {TagPill} from './ui/tag-pill';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from './ui/table';
import {toneTextStyle} from './ui/tone';

type SetCandidates = Dispatch<SetStateAction<Candidate[]>>;

export function commitResultLine(r: BatchResult): string {
  const parts = [`✓ ${r.ruleId} (${r.status})`, 'active'];
  if (r.priority !== undefined) parts.push(`priority ${r.priority}`);
  if (r.outranks) parts.push(`above ${r.outranks}`);
  return parts.join(' · ');
}

export function priorityTierLabel(priority: number | undefined): string {
  const value = priority ?? 70;
  return value > 70 ? `raised · ${value}` : 'standard · 70';
}

const PROBLEM_TEXT = toneTextStyle('var(--ds-decision-block)');
const OK_TEXT = toneTextStyle('var(--ds-decision-allow)');
const DELETE_BTN_CLASS = 'shadow-[inset_0_-2px_0_var(--ds-decision-block)]';

const OWNED_LABEL =
  'Owned domain (no approval for any request, including a pipe to a shell)';

const SECTION_CLASS =
  'rounded-sm border border-[var(--ds-line-faint)] bg-[var(--ds-bg-surface)]/60 p-3';
const MESSAGE_CLASS =
  'border-l-2 border-[var(--ds-color-danger)] pl-2 text-xs text-[var(--ds-text-primary)] mb-2 font-mono';

function OwnedBox({
  candidate,
  setCandidates,
}: {
  candidate: Candidate;
  setCandidates: SetCandidates;
}) {
  if (candidate.entry.kind !== 'domain') return null;
  const owned = candidate.owned === true;
  return (
    <div className="mt-1">
      <Checkbox
        checked={owned}
        onChange={() => setCandidates(prev => toggleOwnedAt(prev, candidate.id))}
        aria-label={`${OWNED_LABEL} for ${candidate.entry.value}`}
        labelClassName="select-none gap-1"
        label={
          <span className="text-[10px] text-[var(--ds-text-secondary)]">
            {OWNED_LABEL}
          </span>
        }
      />
      {owned && (
        <p className="text-[10px] text-[var(--ds-text-muted)]" role="note">
          Use this only for a domain that you run. An agent can then send any
          request to it and its subdomains with no approval.
        </p>
      )}
    </div>
  );
}

function EntryDisplay({e}: {e: WireEntry}) {
  return (
    <TableCell className="font-mono">
      {e.display}
      {e.wildcard && <TagPill label="wildcard" className="ml-2" />}
      {e.owned === true && (
        <>
          <TagPill label="owned" className="ml-2" />
          <p
            className="text-[10px] font-normal text-[var(--ds-text-muted)]"
            role="note"
          >
            {ownedRemoveNote(e)}
          </p>
        </>
      )}
    </TableCell>
  );
}

function TierCell({e}: {e: WireEntry}) {
  return (
    <TableCell>
      {e.override ? (
        <span className="text-[10px] font-bold text-[var(--ds-decision-ask)] uppercase">
          override · 110
        </span>
      ) : (
        <span className="text-[10px] text-[var(--ds-text-muted)] uppercase">
          {priorityTierLabel(e.priority)}
        </span>
      )}
    </TableCell>
  );
}

function StateCell({enabled}: {enabled: boolean}) {
  return (
    <TableCell>
      {enabled ? (
        <span className="text-[10px] text-[var(--ds-decision-allow)]">on</span>
      ) : (
        <span className="text-[10px] text-[var(--ds-text-muted)]">off</span>
      )}
    </TableCell>
  );
}

function ModifyButton({
  e,
  modifying,
  onModify,
}: {
  e: WireEntry;
  modifying: boolean;
  onModify: EntryRowProps['onModify'];
}) {
  const locked = useRoleDisabled('approve', modifying);
  return (
    <Button
      type="button"
      variant="secondary" size="sm"
      disabled={locked}
      title={roleLimit(
        'approve',
        e.override
          ? 'Lower to Standard rule priority (70)'
          : 'Raise to Override rule priority (110)',
      )}
      onClick={() => void onModify(e, !e.override)}
    >
      {modifying ? '…' : e.override ? 'Downgrade' : 'Override'}
    </Button>
  );
}

interface EntryRowProps {
  e: WireEntry;
  modifying: boolean;
  onModify: (entry: WireEntry, newOverride: boolean) => void | Promise<void>;
  onDelete: (entry: WireEntry) => void | Promise<void>;
}

function EntryRow({e, modifying, onModify, onDelete}: EntryRowProps) {
  const deleteLocked = useRoleDisabled('rules_write', false);
  return (
    <TableRow>
      <EntryDisplay e={e} />
      <TableCell className="text-[var(--ds-text-muted)]">{e.kind}</TableCell>
      <TierCell e={e} />
      <StateCell enabled={e.enabled} />
      <TableCell className="text-right">
        <div className="flex gap-1 justify-end">
          {e.owned !== true && (
            <ModifyButton e={e} modifying={modifying} onModify={onModify} />
          )}
          <Button
            type="button"
            variant="secondary" size="sm"
            className={DELETE_BTN_CLASS}
            aria-label={ownedDeleteLabel(e)}
            disabled={deleteLocked}
            title={roleLimit('rules_write')}
            onClick={() => void onDelete(e)}
          >
            Delete
          </Button>
        </div>
      </TableCell>
    </TableRow>
  );
}

export function PendingBanner() {
  return (
    <div
      role="status"
      className="px-3 py-2 rounded-sm text-xs border"
      style={{
        background: 'color-mix(in oklab, var(--ds-link) 12%, transparent)',
        borderColor: 'color-mix(in oklab, var(--ds-link) 40%, transparent)',
        color: 'color-mix(in oklab, var(--ds-link) 90%, var(--ds-text-primary))',
      }}
    >
      Committing checked entries will also resolve the pending approval.
    </div>
  );
}

interface EntriesTableProps {
  existing: WireEntry[];
  modifyId: string | null;
  onModify: EntryRowProps['onModify'];
  onDelete: EntryRowProps['onDelete'];
}

function EntriesTable({existing, modifyId, onModify, onDelete}: EntriesTableProps) {
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Display</TableHead>
          <TableHead>Kind</TableHead>
          <TableHead>Tier</TableHead>
          <TableHead>State</TableHead>
          <TableHead />
        </TableRow>
      </TableHeader>
      <TableBody>
        {existing.map((e) => (
          <EntryRow
            key={e.ruleId}
            e={e}
            modifying={modifyId === e.ruleId}
            onModify={onModify}
            onDelete={onDelete}
          />
        ))}
      </TableBody>
    </Table>
  );
}

interface EntriesSectionProps extends EntriesTableProps {
  deleteMsg: string;
  loadNote: string | null;
  noData: boolean;
  firstLoad: boolean;
}

function EmptyListNote({text, firstLoad}: {text: string | null; firstLoad: boolean}) {
  return (
    <p
      role={firstLoad ? 'status' : undefined}
      aria-busy={firstLoad ? 'true' : undefined}
      className="text-xs text-[var(--ds-text-muted)] font-mono"
    >
      {text}
    </p>
  );
}

export function EntriesSection({
  existing,
  modifyId,
  onModify,
  onDelete,
  deleteMsg,
  loadNote,
  noData,
  firstLoad,
}: EntriesSectionProps) {
  return (
    <section aria-label="Current allowlist entries" className={SECTION_CLASS}>
      <Eyebrow as="h2" className="mb-2">current allowlist entries</Eyebrow>
      {deleteMsg && <p className={MESSAGE_CLASS}>{deleteMsg}</p>}
      {loadNote && !noData && <p className={MESSAGE_CLASS}>{loadNote}</p>}
      {existing.length === 0 ? (
        <EmptyListNote
          text={noData ? loadNote : 'No entries yet.'}
          firstLoad={firstLoad}
        />
      ) : (
        <EntriesTable
          existing={existing}
          modifyId={modifyId}
          onModify={onModify}
          onDelete={onDelete}
        />
      )}
    </section>
  );
}

function CandidateRow({
  c,
  seedPendingId,
  setCandidates,
}: {
  c: Candidate;
  seedPendingId: string | undefined;
  setCandidates: SetCandidates;
}) {
  const preview = previewForCandidate(c);
  return (
    <div className="rounded-sm border border-[var(--ds-line-faint)] bg-[var(--ds-bg-canvas)] px-2 py-2">
      <div className="flex items-center gap-2 flex-wrap">
        <Checkbox
          checked={c.checked}
          onChange={() => setCandidates(prev => toggleCheckedAt(prev, c.id))}
          aria-label={`Include ${c.entry.value} in commit`}
        />
        <span className="font-mono text-xs flex-1 min-w-0 truncate">
          {c.entry.value}
        </span>
        <span className="text-[10px] text-[var(--ds-text-muted)] uppercase shrink-0">
          {c.entry.kind}
        </span>
        <Checkbox
          checked={c.override}
          onChange={() => setCandidates(prev => toggleOverrideAt(prev, c.id))}
          title="Enable Override tier (priority 110) — outranks block/ask guards"
          labelClassName="shrink-0 select-none gap-1"
          label={
            <span className="text-[10px] text-[var(--ds-text-secondary)]">
              override
            </span>
          }
        />
        <span
          className="text-[10px] shrink-0"
          style={{
            color: c.override
              ? 'var(--ds-decision-ask)'
              : 'var(--ds-text-muted)',
          }}
        >
          {tierLabelForCandidate(c)}
        </span>
        <Button
          type="button"
          variant="secondary" size="sm" className="shrink-0"
          style={{color: 'var(--ds-text-muted)'}}
          onClick={() => setCandidates(prev => removeAt(prev, c.id))}
          title="Remove from checklist"
        >
          ✕
        </Button>
      </div>
      {ownedBoxShown(c, seedPendingId) && (
        <OwnedBox candidate={c} setCandidates={setCandidates} />
      )}
      <div className="mt-1 text-[10px] text-[var(--ds-text-muted)] font-mono truncate">
        {preview}
      </div>
    </div>
  );
}

function CandidateList({
  candidates,
  seedPendingId,
  setCandidates,
}: {
  candidates: Candidate[];
  seedPendingId: string | undefined;
  setCandidates: SetCandidates;
}) {
  if (candidates.length === 0) {
    return (
      <p className="text-xs text-[var(--ds-text-muted)] font-mono mb-3">
        No candidates — hand-add a domain or package below.
      </p>
    );
  }
  return (
    <div className="space-y-2 mb-3">
      {candidates.map((c) => (
        <CandidateRow
          key={c.id}
          c={c}
          seedPendingId={seedPendingId}
          setCandidates={setCandidates}
        />
      ))}
    </div>
  );
}

interface HandAddProps {
  value: string;
  onValue: (value: string) => void;
  onAdd: () => void;
  placeholder: string;
  ariaLabel: string;
  buttonLabel: string;
  rowClass: string;
}

function HandAddRow({
  value,
  onValue,
  onAdd,
  placeholder,
  ariaLabel,
  buttonLabel,
  rowClass,
}: HandAddProps) {
  return (
    <div className={rowClass}>
      <Input
        value={value}
        onChange={(e: ChangeEvent<HTMLInputElement>) => onValue(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === 'Enter') onAdd();
        }}
        placeholder={placeholder}
        aria-label={ariaLabel}
        controlSize="sm"
        className="flex-1 min-w-[180px] w-auto font-mono"
      />
      <Button type="button" variant="secondary" size="sm" onClick={onAdd}>
        {buttonLabel}
      </Button>
    </div>
  );
}

function CommitResultsList({results}: {results: BatchResult[]}) {
  return (
    <div className="mb-3 space-y-1">
      {results.map((r, i) => {
        const problem = batchResultProblem(r);
        return (
          <div
            key={i}
            className="text-xs font-mono"
            style={problem ? PROBLEM_TEXT : OK_TEXT}
          >
            {problem ? `✗ ${r.entry.value}: ${problem}` : commitResultLine(r)}
          </div>
        );
      })}
    </div>
  );
}

function commitTitle(checkedCount: number): string {
  if (checkedCount === 0) return 'Check at least one entry';
  return `Commit ${checkedCount} checked entr${checkedCount === 1 ? 'y' : 'ies'}`;
}

function commitLabel(busy: boolean, checkedCount: number): string {
  if (busy) return 'Committing…';
  return `Commit ${checkedCount > 0 ? checkedCount : ''} checked`.trim();
}

function CommitButton({
  busy,
  checkedCount,
  onCommit,
}: {
  busy: boolean;
  checkedCount: number;
  onCommit: () => void | Promise<void>;
}) {
  const locked = useRoleDisabled('approve', busy || checkedCount === 0);
  return (
    <div className="flex justify-end">
      <Button
        type="button"
        variant="secondary" size="sm"
        disabled={locked}
        onClick={() => void onCommit()}
        title={roleLimit('approve', commitTitle(checkedCount))}
      >
        {commitLabel(busy, checkedCount)}
      </Button>
    </div>
  );
}

export interface AddSectionProps {
  candidates: Candidate[];
  setCandidates: SetCandidates;
  seedPendingId: string | undefined;
  addDomainInput: string;
  onDomainInput: (value: string) => void;
  onAddDomain: () => void;
  addPkgInput: string;
  onPkgInput: (value: string) => void;
  onAddPackage: () => void;
  addMsg: string;
  commitResults: BatchResult[] | null;
  commitBusy: boolean;
  onCommit: () => void | Promise<void>;
}

export function AddSection(p: AddSectionProps) {
  const checkedCount = p.candidates.filter((c) => c.checked).length;
  return (
    <section aria-label="Add allowlist entries" className={SECTION_CLASS}>
      <Eyebrow as="h2" className="mb-2">add entries</Eyebrow>
      <p className="text-xs text-[var(--ds-text-muted)] mb-3">
        Check entries to allow and click Commit. Each row shows the regex scope
        the rule will enforce.
      </p>

      <CandidateList
        candidates={p.candidates}
        seedPendingId={p.seedPendingId}
        setCandidates={p.setCandidates}
      />

      <HandAddRow
        value={p.addDomainInput}
        onValue={p.onDomainInput}
        onAdd={p.onAddDomain}
        placeholder="api.example.com or *.example.com"
        ariaLabel="Domain to add"
        buttonLabel="+ Domain"
        rowClass="flex flex-wrap gap-2 mb-2"
      />

      <HandAddRow
        value={p.addPkgInput}
        onValue={p.onPkgInput}
        onAdd={p.onAddPackage}
        placeholder="npm install lodash or pip install requests"
        ariaLabel="Package install command to add"
        buttonLabel="+ Package"
        rowClass="flex flex-wrap gap-2 mb-3"
      />

      {p.addMsg && (
        <p className="text-xs text-[var(--ds-text-muted)] font-mono mb-2">
          {p.addMsg}
        </p>
      )}

      {p.commitResults && <CommitResultsList results={p.commitResults} />}

      <CommitButton
        busy={p.commitBusy}
        checkedCount={checkedCount}
        onCommit={p.onCommit}
      />
    </section>
  );
}
