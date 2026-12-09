import type { JSX } from "@solidjs/web";
import { For, Match, Switch } from "solid-js";

type InlineNode =
  | { type: "text"; value: string }
  | { type: "code"; value: string }
  | { type: "strong"; children: Array<InlineNode> }
  | { type: "em"; children: Array<InlineNode> }
  | { type: "del"; children: Array<InlineNode> }
  | { type: "link"; label: string; href: string };

type BlockNode =
  | { type: "heading"; level: number; children: Array<InlineNode> }
  | { type: "paragraph"; children: Array<InlineNode> }
  | { type: "ul"; items: Array<Array<InlineNode>> }
  | { type: "ol"; items: Array<Array<InlineNode>> }
  | { type: "code"; code: string }
  | { type: "blockquote"; children: Array<Array<InlineNode>> }
  | { type: "hr" };

function isSafeHttpUrl(raw: string): boolean {
  try {
    const parsed = new URL(raw);
    return parsed.protocol === "https:" || parsed.protocol === "http:";
  } catch {
    return false;
  }
}

function parseInline(input: string, depth = 0): Array<InlineNode> {
  if (!input || depth > 4) {
    return input ? [{ type: "text", value: input }] : [];
  }

  const nodes: Array<InlineNode> = [];
  const pushText = (text: string) => {
    if (!text) {
      return;
    }
    const prev = nodes.at(-1);
    if (prev && prev.type === "text") {
      prev.value += text;
    } else {
      nodes.push({ type: "text", value: text });
    }
  };

  let i = 0;
  while (i < input.length) {
    const rest = input.slice(i);

    // Inline code: `...`
    if (rest.startsWith("`")) {
      const end = rest.indexOf("`", 1);
      if (end > 1) {
        nodes.push({ type: "code", value: rest.slice(1, end) });
        i += end + 1;
        continue;
      }
    }

    // Markdown link: [label](url)
    if (rest.startsWith("[")) {
      const linkMatch = /^\[([^\]]+)\]\(([^)\s]+)\)/.exec(rest);
      if (linkMatch) {
        const label = linkMatch[1] ?? "";
        const href = linkMatch[2] ?? "";
        if (isSafeHttpUrl(href)) {
          nodes.push({ type: "link", label, href });
        } else {
          pushText(label);
        }
        i += linkMatch[0].length;
        continue;
      }
    }

    // Bare HTTP(S) URL
    if (rest.startsWith("https://") || rest.startsWith("http://")) {
      const urlMatch = /^https?:\/\/[^\s<>()]+/.exec(rest);
      if (urlMatch) {
        let href = urlMatch[0];
        while (/[.,;:!?]$/.test(href)) {
          href = href.slice(0, -1);
        }
        if (isSafeHttpUrl(href)) {
          nodes.push({ type: "link", label: href, href });
          i += href.length;
          continue;
        }
      }
    }

    // Bold: **...** or __...__
    if (rest.startsWith("**") || rest.startsWith("__")) {
      const marker = rest.slice(0, 2);
      const end = rest.indexOf(marker, 2);
      if (end > 2) {
        nodes.push({
          type: "strong",
          children: parseInline(rest.slice(2, end), depth + 1),
        });
        i += end + 2;
        continue;
      }
    }

    // Strikethrough: ~~...~~
    if (rest.startsWith("~~")) {
      const end = rest.indexOf("~~", 2);
      if (end > 2) {
        nodes.push({
          type: "del",
          children: parseInline(rest.slice(2, end), depth + 1),
        });
        i += end + 2;
        continue;
      }
    }

    // Italic: *...* (single asterisk, not preceded/followed by space at delimiter)
    if (rest.startsWith("*") && !rest.startsWith("**") && rest[1] !== " ") {
      const end = rest.indexOf("*", 1);
      if (end > 1 && rest[end - 1] !== " ") {
        nodes.push({
          type: "em",
          children: parseInline(rest.slice(1, end), depth + 1),
        });
        i += end + 1;
        continue;
      }
    }

    // Italic: _..._ (only at non-alphanumeric boundary so snake_case stays intact)
    if (
      rest.startsWith("_") &&
      !rest.startsWith("__") &&
      rest[1] !== " " &&
      (i === 0 || !/[A-Za-z0-9]/.test(input[i - 1] ?? ""))
    ) {
      const end = rest.indexOf("_", 1);
      const afterChar = rest[end + 1] ?? "";
      if (end > 1 && rest[end - 1] !== " " && (!afterChar || !/[A-Za-z0-9]/.test(afterChar))) {
        nodes.push({
          type: "em",
          children: parseInline(rest.slice(1, end), depth + 1),
        });
        i += end + 1;
        continue;
      }
    }

    pushText(input[i] ?? "");
    i += 1;
  }

  return nodes;
}

function isBlockStart(line: string): boolean {
  const trimmed = line.trim();
  if (!trimmed) {
    return true;
  }
  if (/^#{1,6}\s+/.test(trimmed)) {
    return true;
  }
  if (/^```/.test(trimmed)) {
    return true;
  }
  if (/^>\s?/.test(trimmed)) {
    return true;
  }
  if (/^([-*_])\1{2,}$/.test(trimmed.replaceAll(/\s+/g, ""))) {
    return true;
  }
  if (/^\s*[-*+]\s+/.test(line)) {
    return true;
  }
  if (/^\s*\d+\.\s+/.test(line)) {
    return true;
  }
  return false;
}

function parseMarkdown(source: string): Array<BlockNode> {
  const lines = source.replaceAll(/\r\n?/g, "\n").split("\n");
  const blocks: Array<BlockNode> = [];
  let i = 0;

  while (i < lines.length) {
    const line = lines[i] ?? "";
    const trimmed = line.trim();

    if (!trimmed) {
      i += 1;
      continue;
    }

    // Fenced code block
    if (/^```/.test(trimmed)) {
      const codeLines: Array<string> = [];
      i += 1;
      while (i < lines.length && !/^```/.test((lines[i] ?? "").trim())) {
        codeLines.push(lines[i] ?? "");
        i += 1;
      }
      if (i < lines.length) {
        i += 1;
      }
      blocks.push({ type: "code", code: codeLines.join("\n") });
      continue;
    }

    // Horizontal rule
    if (/^([-*_])\1{2,}$/.test(trimmed.replaceAll(/\s+/g, ""))) {
      blocks.push({ type: "hr" });
      i += 1;
      continue;
    }

    // Heading
    const headingMatch = /^(#{1,6})\s+(.+?)\s*#*$/.exec(trimmed);
    if (headingMatch) {
      blocks.push({
        type: "heading",
        level: Math.min((headingMatch[1] ?? "#").length, 4),
        children: parseInline(headingMatch[2] ?? ""),
      });
      i += 1;
      continue;
    }

    // Blockquote
    if (/^>\s?/.test(trimmed)) {
      const quoteLines: Array<Array<InlineNode>> = [];
      while (i < lines.length && /^>\s?/.test((lines[i] ?? "").trim())) {
        const content = (lines[i] ?? "").trim().replace(/^>\s?/, "");
        if (content) {
          quoteLines.push(parseInline(content));
        }
        i += 1;
      }
      if (quoteLines.length > 0) {
        blocks.push({ type: "blockquote", children: quoteLines });
      }
      continue;
    }

    // Unordered list
    if (/^\s*[-*+]\s+/.test(line)) {
      const items: Array<Array<InlineNode>> = [];
      while (i < lines.length && /^\s*[-*+]\s+/.test(lines[i] ?? "")) {
        const itemText = (lines[i] ?? "").replace(/^\s*[-*+]\s+/, "").trim();
        items.push(parseInline(itemText));
        i += 1;
      }
      blocks.push({ type: "ul", items });
      continue;
    }

    // Ordered list
    if (/^\s*\d+\.\s+/.test(line)) {
      const items: Array<Array<InlineNode>> = [];
      while (i < lines.length && /^\s*\d+\.\s+/.test(lines[i] ?? "")) {
        const itemText = (lines[i] ?? "").replace(/^\s*\d+\.\s+/, "").trim();
        items.push(parseInline(itemText));
        i += 1;
      }
      blocks.push({ type: "ol", items });
      continue;
    }

    // Paragraph
    const paraLines: Array<string> = [trimmed];
    i += 1;
    while (i < lines.length && !isBlockStart(lines[i] ?? "")) {
      paraLines.push((lines[i] ?? "").trim());
      i += 1;
    }
    blocks.push({ type: "paragraph", children: parseInline(paraLines.join(" ")) });
  }

  return blocks;
}

function renderInlineNodes(
  nodes: Array<InlineNode>,
  onOpenUrl?: (url: string) => void | Promise<void>,
): JSX.Element {
  return (
    <For each={nodes}>
      {(node) => (
        <Switch>
          <Match when={node.type === "text"}>{node.type === "text" ? node.value : ""}</Match>
          <Match when={node.type === "code"}>
            <code class="md-inline-code">{node.type === "code" ? node.value : ""}</code>
          </Match>
          <Match when={node.type === "strong"}>
            <strong>
              {node.type === "strong" ? renderInlineNodes(node.children, onOpenUrl) : null}
            </strong>
          </Match>
          <Match when={node.type === "em"}>
            <em>{node.type === "em" ? renderInlineNodes(node.children, onOpenUrl) : null}</em>
          </Match>
          <Match when={node.type === "del"}>
            <del>{node.type === "del" ? renderInlineNodes(node.children, onOpenUrl) : null}</del>
          </Match>
          <Match when={node.type === "link"}>
            {node.type === "link" ? (
              <a
                class="md-link"
                href={node.href}
                target="_blank"
                rel="noopener noreferrer"
                onClick={(e) => {
                  if (onOpenUrl) {
                    e.preventDefault();
                    void onOpenUrl(node.href);
                  }
                }}
              >
                {node.label}
              </a>
            ) : null}
          </Match>
        </Switch>
      )}
    </For>
  );
}

export function MarkdownContent(props: {
  source: string;
  class?: string;
  onOpenUrl?: (url: string) => void | Promise<void>;
}) {
  const blocks = () => parseMarkdown(props.source);

  return (
    <div class={props.class ? `md-content ${props.class}` : "md-content"}>
      <For each={blocks()}>
        {(block) => (
          <Switch>
            <Match when={block.type === "heading"}>
              {block.type === "heading" ? (
                <div
                  class={`md-heading md-h${block.level}`}
                  role="heading"
                  aria-level={block.level + 2}
                >
                  {renderInlineNodes(block.children, props.onOpenUrl)}
                </div>
              ) : null}
            </Match>
            <Match when={block.type === "paragraph"}>
              <p class="md-p">
                {block.type === "paragraph"
                  ? renderInlineNodes(block.children, props.onOpenUrl)
                  : null}
              </p>
            </Match>
            <Match when={block.type === "ul"}>
              <ul class="md-list">
                <For each={block.type === "ul" ? block.items : []}>
                  {(item) => <li>{renderInlineNodes(item, props.onOpenUrl)}</li>}
                </For>
              </ul>
            </Match>
            <Match when={block.type === "ol"}>
              <ol class="md-list">
                <For each={block.type === "ol" ? block.items : []}>
                  {(item) => <li>{renderInlineNodes(item, props.onOpenUrl)}</li>}
                </For>
              </ol>
            </Match>
            <Match when={block.type === "code"}>
              <pre class="md-code-block">
                <code>{block.type === "code" ? block.code : ""}</code>
              </pre>
            </Match>
            <Match when={block.type === "blockquote"}>
              <blockquote class="md-blockquote">
                <For each={block.type === "blockquote" ? block.children : []}>
                  {(line) => <p class="md-p">{renderInlineNodes(line, props.onOpenUrl)}</p>}
                </For>
              </blockquote>
            </Match>
            <Match when={block.type === "hr"}>
              <hr class="md-hr" />
            </Match>
          </Switch>
        )}
      </For>
    </div>
  );
}
