import {useCallback, useEffect, useRef, useState} from 'react';
import type {MouseEvent as ReactMouseEvent, ReactNode} from 'react';
import {createPortal} from 'react-dom';
import {
  addToSet,
  buildVoiceTree,
  fetchDictateTemplates,
  resolveOrPredictHighlight,
  toggleInSet,
} from '../lib/voice-tree';
import type {
  TreeHighlight,
  VoiceTree,
  VoiceTreeBranch,
  VoiceTreeLeaf,
} from '../lib/voice-tree';
import {prefersReducedMotion} from '../lib/voice';
import {csrfToken} from '../lib/csrf';
import {ClickSpark} from './bits';

export interface VoiceCommandTreeProps {
  onPickLeaf: (leaf: VoiceTreeLeaf) => void;
  active?: string;
  phase?: string;
  expanded?: boolean;
  onToggleExpanded?: () => void;
  chrome?: ReactNode;
}

interface BranchHeaderProps {
  branch: VoiceTreeBranch;
  isOpen: boolean;
  isHighlighted: boolean;
  onToggle: () => void;
}

function BranchHeader({branch, isOpen, isHighlighted, onToggle}: BranchHeaderProps) {
  return (
    <button
      type="button"
      role="treeitem"
      aria-expanded={isOpen}
      aria-owns={`voxtree-leaves-${branch.id}`}
      data-branch-id={branch.id}
      className={[
        'voxtree-branch-btn',
        isOpen ? 'voxtree-branch-btn--open' : '',
        isHighlighted ? 'voxtree-branch-btn--highlighted' : '',
      ]
        .filter(Boolean)
        .join(' ')}
      onClick={onToggle}
      title={`${branch.label} — ${branch.leaves.length} command${branch.leaves.length !== 1 ? 's' : ''}`}
    >
      {branch.glyph && (
        <span className="voxtree-branch-glyph" aria-hidden="true">
          {branch.glyph}
        </span>
      )}
      <span className="voxtree-branch-label">{branch.label}</span>
      <span className="voxtree-branch-count" aria-hidden="true">
        {branch.leaves.length}
      </span>
      <span className="voxtree-branch-chevron" aria-hidden="true">
        {isOpen ? '▴' : '▾'}
      </span>
    </button>
  );
}

interface LeafChipProps {
  leaf: VoiceTreeLeaf;
  isMatch: boolean;
  isPredict: boolean;
  onPickLeaf: (leaf: VoiceTreeLeaf) => void;
  descId: string;
}

function LeafChip({leaf, isMatch, isPredict, onPickLeaf, descId}: LeafChipProps) {
  return (
    <>
      <button
        type="button"
        role="treeitem"
        data-leaf-id={leaf.id}
        className={[
          'voxtree-leaf',
          isMatch ? 'voxtree-leaf--match' : '',
          isPredict ? 'voxtree-leaf--predict' : '',
          leaf.destructive ? 'voxtree-leaf--destructive' : '',
        ]
          .filter(Boolean)
          .join(' ')}
        data-destructive={leaf.destructive ? 'true' : undefined}
        aria-describedby={descId}
        onClick={() => onPickLeaf(leaf)}
        title={leaf.hint ?? `Say: ${leaf.say}`}
      >
        <span className="voxtree-leaf-say">{leaf.say}</span>
        {leaf.destructive && (
          <span
            className="voxtree-leaf-warn"
            aria-hidden="true"
            title="Destructive — requires confirmation"
          >
            ⚠
          </span>
        )}
      </button>
      <span id={descId} className="voxtree-sr-only">
        say: {leaf.say}
        {leaf.hint ? `. ${leaf.hint}` : ''}
      </span>
    </>
  );
}

interface BranchListProps {
  tree: VoiceTree;
  highlight: TreeHighlight | null;
  isBranchOpen: (branchId: string) => boolean;
  toggleBranch: (branchId: string) => void;
  onPickLeaf: (leaf: VoiceTreeLeaf) => void;
}

function BranchList({
  tree,
  highlight,
  isBranchOpen,
  toggleBranch,
  onPickLeaf,
}: BranchListProps) {
  return (
    <ul className="voxtree-branches" role="group">
      {tree.branches.map(branch => {
        const open = isBranchOpen(branch.id);
        const branchHighlighted = highlight?.branchId === branch.id;
        return (
          <li
            key={branch.id}
            className={[
              'voxtree-branch',
              open ? 'voxtree-branch--open' : '',
              branchHighlighted ? 'voxtree-branch--highlighted' : '',
            ]
              .filter(Boolean)
              .join(' ')}
          >
            <span className="voxtree-connector" aria-hidden="true" />

            <BranchHeader
              branch={branch}
              isOpen={open}
              isHighlighted={branchHighlighted}
              onToggle={() => toggleBranch(branch.id)}
            />

            {open && (
              <ul
                id={`voxtree-leaves-${branch.id}`}
                className="voxtree-leaves"
                role="group"
                aria-label={`${branch.label} commands`}
              >
                {branch.leaves.map(leaf => {
                  const isMatch =
                    highlight?.leafId === leaf.id && !highlight.predictive;
                  const isPredict =
                    highlight?.leafId === leaf.id && highlight.predictive === true;
                  const descId = `voxtree-desc-${leaf.id.replace(/[^a-z0-9]/gi, '-')}`;
                  return (
                    <li key={leaf.id} className="voxtree-leaf-item">
                      <LeafChip
                        leaf={leaf}
                        isMatch={isMatch}
                        isPredict={isPredict}
                        onPickLeaf={onPickLeaf}
                        descId={descId}
                      />
                    </li>
                  );
                })}
              </ul>
            )}
          </li>
        );
      })}
    </ul>
  );
}

function highlightSelector(h: TreeHighlight): string {
  return h.leafId
    ? `[data-leaf-id="${CSS.escape(h.leafId)}"]`
    : `[data-branch-id="${CSS.escape(h.branchId)}"]`;
}

function scrollHighlightIntoView(container: HTMLElement, h: TreeHighlight): boolean {
  const el = container.querySelector(highlightSelector(h));
  if (!el || typeof (el as HTMLElement).scrollIntoView !== 'function') return false;
  (el as HTMLElement).scrollIntoView({
    block: 'center',
    inline: 'nearest',
    behavior: prefersReducedMotion() ? 'auto' : 'smooth',
  });
  return true;
}

function useVoiceTree(): VoiceTree {
  const [tree, setTree] = useState<VoiceTree>(() => buildVoiceTree());
  const fetchedRef = useRef(false);

  useEffect(() => {
    if (fetchedRef.current) return;
    fetchedRef.current = true;
    void fetchDictateTemplates(csrfToken()).then(templates => {
      if (templates.length > 0) setTree(buildVoiceTree(templates));
    });
  }, []);

  return tree;
}

function useHighlight(
  active: string | undefined,
  setOpenBranches: (f: (prev: Set<string>) => Set<string>) => void,
): TreeHighlight | null {
  const [highlight, setHighlight] = useState<TreeHighlight | null>(null);

  useEffect(() => {
    const result = active ? resolveOrPredictHighlight(active) : null;
    setHighlight(result);
    if (result) setOpenBranches(prev => addToSet(prev, result.branchId));
  }, [active]);

  return highlight;
}

function useTeleprompterScroll(
  highlight: TreeHighlight | null,
  overlayRef: React.RefObject<HTMLDivElement | null>,
) {
  const lastScrolledRef = useRef<string | null>(null);

  useEffect(() => {
    if (typeof document === 'undefined') return;
    const targetId = highlight
      ? (highlight.leafId ?? highlight.branchId)
      : null;
    if (!targetId || targetId === lastScrolledRef.current) return;

    const container = overlayRef.current;
    if (!container || !highlight) return;
    if (scrollHighlightIntoView(container, highlight)) {
      lastScrolledRef.current = targetId;
    }
  }, [highlight]);
}

function useEscapeCollapse(expanded: boolean, onToggleExpanded: (() => void) | undefined) {
  useEffect(() => {
    if (!expanded) return;
    if (typeof window === 'undefined') return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onToggleExpanded?.();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [expanded, onToggleExpanded]);
}

export function VoiceCommandTree({
  onPickLeaf,
  active,
  expanded = false,
  onToggleExpanded,
  chrome,
}: VoiceCommandTreeProps) {
  const tree = useVoiceTree();
  const [openBranches, setOpenBranches] = useState<Set<string>>(() => new Set());
  const overlayRef = useRef<HTMLDivElement | null>(null);

  const highlight = useHighlight(active, setOpenBranches);
  useTeleprompterScroll(highlight, overlayRef);
  useEscapeCollapse(expanded, onToggleExpanded);

  const toggleBranch = useCallback((branchId: string) => {
    setOpenBranches(prev => toggleInSet(prev, branchId));
  }, []);

  const isBranchOpen = useCallback(
    (branchId: string) => (expanded ? true : openBranches.has(branchId)),
    [expanded, openBranches],
  );

  const onOverlayClick = useCallback(
    (e: ReactMouseEvent<HTMLDivElement>) => {
      if (e.target === e.currentTarget) onToggleExpanded?.();
    },
    [onToggleExpanded],
  );

  if (expanded && typeof document !== 'undefined') {
    return createPortal(
      <div
        ref={overlayRef}
        className="voxtree voxtree--expanded"
        role="tree"
        aria-label="Voice commands"
        onClick={onOverlayClick}
      >
        <div className="voxtree-expanded-topbar">
          <div className="voxtree-caption" aria-hidden="true">
            {active?.trim() || '…'}
          </div>
          <span className="inline-block">
            <ClickSpark sparkColor="var(--ss-brand)">
              <button
                type="button"
                className="voxtree-toggle-btn"
                onClick={onToggleExpanded}
                aria-expanded={true}
                aria-label="Collapse command tree"
              >
                Collapse
              </button>
            </ClickSpark>
          </span>
        </div>

        {chrome ? <div className="voicenav-overlay-chrome">{chrome}</div> : null}

        <BranchList
          tree={tree}
          highlight={highlight}
          isBranchOpen={isBranchOpen}
          toggleBranch={toggleBranch}
          onPickLeaf={onPickLeaf}
        />
      </div>,
      document.body,
    );
  }

  return null;
}
