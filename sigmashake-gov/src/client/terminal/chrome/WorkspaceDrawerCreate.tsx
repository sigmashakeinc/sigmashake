import type { CSSProperties, RefObject } from "react";
import { WorkspaceCreateForm, type WorkspaceFormDone } from "./WorkspaceCreateForm";

const areaStyle: CSSProperties = {
  borderTop: "1px solid var(--color-line-0)",
  padding: "10px 16px",
  display: "flex",
  flexDirection: "column",
  gap: 8,
};
const titleStyle: CSSProperties = { fontSize: 11, color: "var(--color-fg-3)", fontWeight: 500 };
const noteStyle: CSSProperties = { fontSize: 10, color: "var(--color-fg-3)" };

export interface CreateAreaProps {
  initialName: string;
  nameRef: RefObject<HTMLInputElement | null>;
  onDone: (done: WorkspaceFormDone) => void;
}

export function CreateArea({ initialName, nameRef, onDone }: CreateAreaProps) {
  return (
    <div style={areaStyle}>
      <div style={titleStyle}>New workspace</div>
      <WorkspaceCreateForm
        key={initialName}
        mode={{ kind: "create" }}
        initialName={initialName}
        nameRef={nameRef}
        onDone={onDone}
      />
      <div style={noteStyle}>Layouts auto-save every 750 ms when the tree changes.</div>
    </div>
  );
}
