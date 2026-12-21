import { useCallback, type ChangeEvent } from "react";
import { originOsNotice, type LocalHostInfo } from "../hosts";
import {
  PORTABLE_LAYOUT_SCHEMA,
  isPortableLayout,
  postImportLayout,
  type PortableLayout,
} from "../layoutPortable";
import type { NoticeTone } from "./NoticeChip";

export interface LayoutImportDeps {
  switchFromChrome: (wsId: string) => Promise<boolean>;
  refreshFactoryInputs: () => void;
  refreshWorkspaces: () => Promise<void>;
  showNotice: (message: string, tone?: NoticeTone) => void;
  localHost: LocalHostInfo | null;
}

export type ParsedLayoutFile = { layout: PortableLayout } | { problem: string };

export function parseLayoutFile(text: unknown): ParsedLayoutFile {
  if (typeof text !== "string") return { problem: "Couldn't read the selected file." };
  let parsed: unknown;
  try {
    parsed = JSON.parse(text);
  } catch {
    return { problem: "That file isn't valid JSON." };
  }
  if (!isPortableLayout(parsed)) {
    return { problem: `Not a SigmaShake terminal layout file (expected schema "${PORTABLE_LAYOUT_SCHEMA}").` };
  }
  return { layout: parsed };
}

function importedNotice(name: string, created: number): string {
  return `Imported "${name}" — ${created} session${created === 1 ? "" : "s"} created.`;
}

export async function importLayoutText(text: unknown, deps: LayoutImportDeps): Promise<void> {
  const parsed = parseLayoutFile(text);
  if ("problem" in parsed) {
    deps.showNotice(parsed.problem);
    return;
  }
  const layout = parsed.layout;
  const result = await postImportLayout(layout);
  if (result.kind !== "success") {
    deps.showNotice("Couldn't import the layout — try again.");
    return;
  }
  const switched = await deps.switchFromChrome(result.data.workspace.id);
  deps.refreshFactoryInputs();
  const baseNotice = importedNotice(layout.name, result.data.sessions_created);
  if (!switched) {
    void deps.refreshWorkspaces();
    deps.showNotice(`${baseNotice} Open it from the rail.`, "info");
    return;
  }
  deps.showNotice(originOsNotice(baseNotice, layout.origin_os, deps.localHost?.os), "info");
}

export function useWorkspaceLayoutImport(deps: LayoutImportDeps): (evt: ChangeEvent<HTMLInputElement>) => void {
  const { switchFromChrome, refreshFactoryInputs, refreshWorkspaces, showNotice, localHost } = deps;
  return useCallback(
    (evt: ChangeEvent<HTMLInputElement>) => {
      const file = evt.target.files?.[0];
      evt.target.value = "";
      if (!file) return;
      const reader = new FileReader();
      reader.onload = (e) => {
        void importLayoutText(e.target?.result, {
          switchFromChrome,
          refreshFactoryInputs,
          refreshWorkspaces,
          showNotice,
          localHost,
        });
      };
      reader.readAsText(file);
    },
    [showNotice, switchFromChrome, refreshFactoryInputs, refreshWorkspaces, localHost],
  );
}
