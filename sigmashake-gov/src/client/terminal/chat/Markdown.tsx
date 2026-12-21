import { useMemo, type CSSProperties, type JSX, type ReactNode } from "react";
import { CodeBlock } from "./CodeBlock";
import { parseMarkdown, type MdBlock, type MdInline, type MdTableAlign } from "./markdownParse";

const HEADING_TAG = { 1: "h3", 2: "h3", 3: "h4", 4: "h5", 5: "h6", 6: "h6" } as const;
const HEADING_SIZE = { 1: 18, 2: 16, 3: 14, 4: 13, 5: 13, 6: 12 } as const;

function renderInline(nodes: MdInline[]): ReactNode[] {
  return nodes.map((node, i) => {
    switch (node.t) {
      case "text":
        return node.text;
      case "code":
        return (
          <code key={i} style={INLINE_CODE}>
            {node.text}
          </code>
        );
      case "strong":
        return <strong key={i}>{renderInline(node.children)}</strong>;
      case "em":
        return <em key={i}>{renderInline(node.children)}</em>;
      case "link":
        return (
          <a key={i} href={node.href} target="_blank" rel="noopener noreferrer">
            {renderInline(node.children)}
          </a>
        );
    }
  });
}

function renderItem(blocks: MdBlock[]): ReactNode {
  const [head, ...rest] = blocks;
  if (head?.t === "paragraph") {
    return (
      <>
        {renderInline(head.children)}
        {rest.length > 0 ? <div style={ITEM_BODY}>{rest.map(renderBlock)}</div> : null}
      </>
    );
  }
  return blocks.length > 0 ? <div style={ITEM_BODY}>{blocks.map(renderBlock)}</div> : null;
}

function renderBlock(block: MdBlock, i: number): ReactNode {
  switch (block.t) {
    case "heading": {
      const Tag = HEADING_TAG[block.level];
      return (
        <Tag key={i} style={headingStyle(block.level)}>
          {renderInline(block.children)}
        </Tag>
      );
    }
    case "paragraph":
      return (
        <p key={i} style={PARAGRAPH}>
          {renderInline(block.children)}
        </p>
      );
    case "code":
      return <CodeBlock key={i} text={block.text} lang={block.lang} />;
    case "list": {
      const items = block.items.map((item, j) => <li key={j}>{renderItem(item)}</li>);
      return block.ordered ? (
        <ol key={i} start={block.start} style={ORDERED}>
          {items}
        </ol>
      ) : (
        <ul key={i} style={BULLETED}>
          {items}
        </ul>
      );
    }
    case "quote":
      return (
        <blockquote key={i} style={QUOTE}>
          {block.children.map(renderBlock)}
        </blockquote>
      );
    case "table":
      return (
        <div key={i} style={TABLE_WRAP}>
          <table style={TABLE}>
            <thead>
              <tr>
                {block.head.map((cell, j) => (
                  <th key={j} style={headCell(block.align[j] ?? null)}>
                    {renderInline(cell)}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {block.rows.map((row, r) => (
                <tr key={r}>
                  {row.map((cell, c) => (
                    <td key={c} style={bodyCell(block.align[c] ?? null)}>
                      {renderInline(cell)}
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      );
    case "rule":
      return <hr key={i} style={RULE} />;
  }
}

function headingStyle(level: 1 | 2 | 3 | 4 | 5 | 6): CSSProperties {
  return { margin: level <= 2 ? "8px 0 0" : "4px 0 0", fontSize: HEADING_SIZE[level], fontWeight: 600, lineHeight: 1.3 };
}

function headCell(align: MdTableAlign): CSSProperties {
  return { ...CELL, textAlign: align ?? "left", fontWeight: 600, background: "var(--ds-bg-subtle)" };
}

function bodyCell(align: MdTableAlign): CSSProperties {
  return { ...CELL, textAlign: align ?? "left" };
}

export function Markdown(props: { text: string }): JSX.Element {
  const blocks = useMemo(() => parseMarkdown(props.text), [props.text]);
  return <div style={ROOT}>{blocks.map(renderBlock)}</div>;
}

const ROOT: CSSProperties = { display: "flex", flexDirection: "column", gap: 6, minWidth: 0 };
const PARAGRAPH: CSSProperties = { margin: 0, whiteSpace: "pre-wrap" };
const LIST: CSSProperties = { margin: 0, paddingLeft: 22 };
const ORDERED: CSSProperties = { ...LIST, listStyleType: "decimal" };
const BULLETED: CSSProperties = { ...LIST, listStyleType: "disc" };
const ITEM_BODY: CSSProperties = { display: "flex", flexDirection: "column", gap: 4, marginTop: 4, minWidth: 0 };
const QUOTE: CSSProperties = {
  margin: 0,
  paddingLeft: 10,
  display: "flex",
  flexDirection: "column",
  gap: 6,
  borderLeft: "3px solid var(--ds-border-strong)",
  color: "var(--ds-text-secondary)",
};
const TABLE_WRAP: CSSProperties = { overflowX: "auto" };
const TABLE: CSSProperties = { borderCollapse: "collapse" };
const CELL: CSSProperties = { border: "1px solid var(--ds-border-subtle)", padding: "4px 8px" };
const RULE: CSSProperties = { width: "100%", border: 0, borderTop: "1px solid var(--ds-border-subtle)", margin: "4px 0" };
const INLINE_CODE: CSSProperties = {
  padding: "1px 4px",
  fontFamily: "var(--ss-font-code)",
  fontSize: 12,
  background: "var(--ds-bg-canvas)",
  borderRadius: 4,
};
