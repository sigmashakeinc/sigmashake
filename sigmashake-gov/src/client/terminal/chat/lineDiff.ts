export type DiffLine = { kind: "same" | "add" | "del"; text: string };

export const LINE_DIFF_MAX_LINES = 400;

type Step = DiffLine["kind"];

function splitLines(text: string): string[] {
  return text === "" ? [] : text.split("\n");
}

function cell(table: number[], width: number, i: number, j: number): number {
  return table[i * width + j] ?? 0;
}

function suffixTable(a: string[], b: string[]): number[] {
  const width = b.length + 1;
  const table: number[] = new Array((a.length + 1) * width).fill(0);
  for (let i = a.length - 1; i >= 0; i--) {
    for (let j = b.length - 1; j >= 0; j--) {
      const down = cell(table, width, i + 1, j);
      const right = cell(table, width, i, j + 1);
      table[i * width + j] = a[i] === b[j] ? cell(table, width, i + 1, j + 1) + 1 : Math.max(down, right);
    }
  }
  return table;
}

function nextStep(a: string[], b: string[], table: number[], i: number, j: number): Step {
  const width = b.length + 1;
  if (i >= a.length) return "add";
  if (j >= b.length) return "del";
  if (a[i] === b[j]) return "same";
  return cell(table, width, i + 1, j) >= cell(table, width, i, j + 1) ? "del" : "add";
}

function groupChanges(lines: DiffLine[]): DiffLine[] {
  const out: DiffLine[] = [];
  let dels: DiffLine[] = [];
  let adds: DiffLine[] = [];
  const flush = () => {
    out.push(...dels, ...adds);
    dels = [];
    adds = [];
  };
  for (const line of lines) {
    if (line.kind === "same") {
      flush();
      out.push(line);
    } else if (line.kind === "del") {
      dels.push(line);
    } else {
      adds.push(line);
    }
  }
  flush();
  return out;
}

function walk(a: string[], b: string[], table: number[]): DiffLine[] {
  const out: DiffLine[] = [];
  let i = 0;
  let j = 0;
  while (i < a.length || j < b.length) {
    const kind = nextStep(a, b, table, i, j);
    const text = kind === "add" ? (b[j] ?? "") : (a[i] ?? "");
    out.push({ kind, text });
    if (kind !== "add") i++;
    if (kind !== "del") j++;
  }
  return out;
}

function wholeChange(a: string[], b: string[]): DiffLine[] {
  return [
    ...a.map((text): DiffLine => ({ kind: "del", text })),
    ...b.map((text): DiffLine => ({ kind: "add", text })),
  ];
}

export function lineDiff(oldText: string, newText: string): DiffLine[] {
  const a = splitLines(oldText);
  const b = splitLines(newText);
  if (a.length > LINE_DIFF_MAX_LINES || b.length > LINE_DIFF_MAX_LINES) return wholeChange(a, b);
  return groupChanges(walk(a, b, suffixTable(a, b)));
}
