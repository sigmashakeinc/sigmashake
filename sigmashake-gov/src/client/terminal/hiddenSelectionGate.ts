export interface SelectionRefreshTarget {
  refresh(isLinuxMouseSelection?: boolean): void;
}

export interface HiddenSelectionGate {
  release(): void;
  dispose(): void;
}

function isRefreshTarget(value: unknown): value is SelectionRefreshTarget {
  return (
    typeof value === "object" &&
    value !== null &&
    "refresh" in value &&
    typeof value.refresh === "function"
  );
}

export function selectionServiceOf(term: object): SelectionRefreshTarget | null {
  if (!("_core" in term)) return null;
  const core = term._core;
  if (typeof core !== "object" || core === null || !("_selectionService" in core)) {
    return null;
  }
  return isRefreshTarget(core._selectionService) ? core._selectionService : null;
}

export function gateHiddenSelectionRefresh(
  term: object,
  isHidden: () => boolean,
): HiddenSelectionGate | null {
  const service = selectionServiceOf(term);
  if (!service) return null;

  const hadOwn = Object.hasOwn(service, "refresh");
  const original = service.refresh;
  let owed = false;
  let disposed = false;

  service.refresh = function gatedRefresh(isLinuxMouseSelection?: boolean): void {
    if (!disposed && isHidden()) {
      owed = true;
      return;
    }
    original.call(service, isLinuxMouseSelection);
  };

  return {
    release(): void {
      if (disposed || !owed) return;
      owed = false;
      original.call(service);
    },
    dispose(): void {
      if (disposed) return;
      disposed = true;
      owed = false;
      if (hadOwn) service.refresh = original;
      else delete (service as Partial<SelectionRefreshTarget>).refresh;
    },
  };
}
