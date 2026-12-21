import type { CSSProperties } from "react";

const problemStyle: CSSProperties = {
  fontSize: 11,
  color: "var(--ds-text-primary)",
  borderLeft: "2px solid var(--color-hig-red)",
  paddingLeft: 6,
};

const rowProblemStyle: CSSProperties = { ...problemStyle, marginTop: 4 };

export function ProblemLine({ id, text, inRow = false }: { id: string; text: string; inRow?: boolean }) {
  return (
    <div
      id={id}
      role="alert"
      {...(inRow ? { "data-problem": "" } : {})}
      style={inRow ? rowProblemStyle : problemStyle}
    >
      {text}
    </div>
  );
}
