import { isValidElement, type ReactElement, type ReactNode } from "react";

function walk(node: ReactNode, visit: (el: ReactElement) => void): void {
  if (Array.isArray(node)) {
    for (const n of node) walk(n, visit);
    return;
  }
  if (!isValidElement(node)) return;
  if (typeof node.type === "function") {
    walk((node.type as (p: unknown) => ReactNode)(node.props), visit);
    return;
  }
  visit(node);
  walk((node.props as { children?: ReactNode }).children, visit);
}

export function textOf(node: ReactNode): string {
  if (typeof node === "string" || typeof node === "number") return String(node);
  if (Array.isArray(node)) return node.map(textOf).join("");
  if (!isValidElement(node)) return "";
  if (typeof node.type === "function") return textOf((node.type as (p: unknown) => ReactNode)(node.props));
  return textOf((node.props as { children?: ReactNode }).children);
}

export interface Btn {
  label: string;
  name: string;
  describedBy: string | undefined;
  click: () => void;
}

export function buttonsOf(node: ReactNode): Btn[] {
  const out: Btn[] = [];
  walk(node, (el) => {
    if (el.type !== "button") return;
    const p = el.props as { "aria-label"?: string; "aria-describedby"?: string; onClick: () => void; children?: ReactNode };
    out.push({ label: textOf(p.children), name: p["aria-label"] ?? "", describedBy: p["aria-describedby"], click: p.onClick });
  });
  return out;
}

export function button(node: ReactNode, label: string): Btn {
  const b = buttonsOf(node).find((x) => x.label === label);
  if (b === undefined) throw new Error(`no button ${label}`);
  return b;
}

export function elementsWithProp(node: ReactNode, name: string, value: unknown): ReactElement[] {
  const out: ReactElement[] = [];
  walk(node, (el) => {
    if ((el.props as Record<string, unknown>)[name] === value) out.push(el);
  });
  return out;
}

export function textById(node: ReactNode, id: string): string | null {
  const hit = elementsWithProp(node, "id", id)[0];
  return hit === undefined ? null : textOf(hit);
}

export function liveRegions(node: ReactNode): ReactElement[] {
  const out: ReactElement[] = [];
  walk(node, (el) => {
    if ((el.props as Record<string, unknown>)["aria-live"] !== undefined) out.push(el);
  });
  return out;
}
