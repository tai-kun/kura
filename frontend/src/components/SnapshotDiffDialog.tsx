import { Button } from "@ui-sdk/solid/button";
import {
  Dialog,
  DialogBackdrop,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogTitle,
} from "@ui-sdk/solid/dialog";
import { Input } from "@ui-sdk/solid/input";
import {
  Tree,
  TreeItem,
  TreeItemIndicator,
  TreeItemLabel,
  visibleTreeRows,
} from "@ui-sdk/solid/tree";
import type { TreeItemData } from "@ui-sdk/solid/tree";
import { For, Show, createEffect, createMemo, createSignal, onCleanup } from "solid-js";

import { formatDateTime } from "../lib/formatters";
import type { DiffEntry, Language, SnapshotInfo } from "../types/kura";
import { EmptyState } from "./FormControls";
import { CheckIcon, ChevronIcon, CopyIcon, ProfilesIcon } from "./Icons";

type DiffKind = "added" | "modified" | "removed" | "other";
type DiffFilter = "all" | DiffKind;

interface ClassifiedDiffItem {
  entry: DiffEntry;
  kind: DiffKind;
}

interface DiffCounts {
  added: number;
  modified: number;
  removed: number;
  other: number;
}

interface DiffFolderNode {
  type: "folder";
  id: string;
  name: string;
  counts: DiffCounts;
}

interface DiffFileNode {
  type: "file";
  id: string;
  name: string;
  entry: DiffEntry;
  kind: DiffKind;
}

type DiffTreeNode = DiffFolderNode | DiffFileNode;

const DIFF_ROW_HEIGHT = 27;
const DIFF_OVERSCAN = 6;
const DIFF_FALLBACK_VIEWPORT_HEIGHT = 480;

const SKELETON_ROWS = [
  { kind: "folder", level: 0, width: "22%" },
  { kind: "folder", level: 1, width: "28%" },
  { kind: "file", level: 2, width: "44%" },
  { kind: "file", level: 2, width: "52%" },
  { kind: "file", level: 2, width: "38%" },
  { kind: "folder", level: 1, width: "34%" },
  { kind: "file", level: 2, width: "46%" },
  { kind: "file", level: 2, width: "32%" },
  { kind: "folder", level: 1, width: "26%" },
  { kind: "file", level: 2, width: "50%" },
] as const;

function classifyDiffModifier(modifier: string): DiffKind {
  const m = modifier.trim().toUpperCase();
  if (m === "+" || m === "A") {
    return "added";
  }
  if (m === "-" || m === "D") {
    return "removed";
  }
  if (m.includes("M") || m.includes("C") || m.includes("T") || m.includes("U")) {
    return "modified";
  }
  return "other";
}

function addCount(counts: DiffCounts, kind: DiffKind): void {
  if (kind === "added") {
    counts.added += 1;
  } else if (kind === "modified") {
    counts.modified += 1;
  } else if (kind === "removed") {
    counts.removed += 1;
  } else {
    counts.other += 1;
  }
}

function mergeCounts(target: DiffCounts, source: DiffCounts): void {
  target.added += source.added;
  target.modified += source.modified;
  target.removed += source.removed;
  target.other += source.other;
}

function buildDiffTree(items: ReadonlyArray<ClassifiedDiffItem>) {
  interface MutableDir {
    name: string;
    path: string;
    dirs: Map<string, MutableDir>;
    files: Array<DiffFileNode>;
  }

  const root: MutableDir = { name: "", path: "", dirs: new Map(), files: [] };

  items.forEach((item, idx) => {
    const normalized = item.entry.path.replaceAll("\\", "/").replaceAll(/\/+/g, "/");
    const rawSegments = normalized.split("/").filter((seg) => seg.length > 0);
    const segments = rawSegments.length > 0 ? rawSegments : [normalized];
    let cur = root;
    for (let i = 0; i < segments.length - 1; i++) {
      const seg = segments[i] ?? "";
      const nextPath = cur.path ? `${cur.path}/${seg}` : seg;
      let child = cur.dirs.get(seg);
      if (!child) {
        child = { name: seg, path: nextPath, dirs: new Map(), files: [] };
        cur.dirs.set(seg, child);
      }
      cur = child;
    }
    const fileName = segments.at(-1) ?? normalized;
    cur.files.push({
      type: "file",
      id: `file:${item.entry.modifier}:${item.entry.path}:${idx}`,
      name: fileName,
      entry: item.entry,
      kind: item.kind,
    });
  });

  const folderIds: Array<string> = [];
  const nodeMap = new Map<string, DiffTreeNode>();

  type FinalizedDir = {
    item: TreeItemData;
    counts: DiffCounts;
    name: string;
  };

  const finalizeDir = (dir: MutableDir): FinalizedDir => {
    // Compact single-child directory chains (e.g. Projects/kura/docs) for concise browsing
    let current = dir;
    let label = dir.name;
    while (current.files.length === 0 && current.dirs.size === 1) {
      const onlyChild = current.dirs.values().next().value;
      if (!onlyChild) {
        break;
      }
      label = `${label}/${onlyChild.name}`;
      current = onlyChild;
    }

    const childFolders = Array.from(current.dirs.values())
      .map(finalizeDir)
      .sort((a, b) => a.name.localeCompare(b.name));
    const childFiles = [...current.files].sort((a, b) => a.name.localeCompare(b.name));

    const counts: DiffCounts = { added: 0, modified: 0, removed: 0, other: 0 };
    for (const folder of childFolders) {
      mergeCounts(counts, folder.counts);
    }
    for (const file of childFiles) {
      addCount(counts, file.kind);
      nodeMap.set(file.id, file);
    }

    const id = `dir:${current.path}`;
    folderIds.push(id);
    nodeMap.set(id, {
      type: "folder",
      id,
      name: label,
      counts,
    });

    const treeItem: TreeItemData = {
      value: id,
      label,
      children: [
        ...childFolders.map((f) => f.item),
        ...childFiles.map((f): TreeItemData => ({ value: f.id, label: f.name })),
      ],
    };
    return { item: treeItem, counts, name: label };
  };

  const rootFolders = Array.from(root.dirs.values())
    .map(finalizeDir)
    .sort((a, b) => a.name.localeCompare(b.name));
  const rootFiles = [...root.files].sort((a, b) => a.name.localeCompare(b.name));
  for (const file of rootFiles) {
    nodeMap.set(file.id, file);
  }

  const treeItems: Array<TreeItemData> = [
    ...rootFolders.map((f) => f.item),
    ...rootFiles.map((f): TreeItemData => ({ value: f.id, label: f.name })),
  ];

  return {
    items: treeItems,
    nodeMap,
    folderIds,
  };
}

function formatSizeDelta(bytes: number): string {
  const sign = bytes > 0 ? "+" : "-";
  const abs = Math.abs(bytes);
  if (abs < 1024) {
    return `${sign}${abs} B`;
  }
  const units = ["KiB", "MiB", "GiB", "TiB"];
  let value = abs / 1024;
  let unitIdx = 0;
  while (value >= 1024 && unitIdx < units.length - 1) {
    value /= 1024;
    unitIdx += 1;
  }
  return `${sign}${value.toFixed(1)} ${units[unitIdx] ?? "KiB"}`;
}

function formatBytesCompact(bytes: number): string {
  if (bytes < 1024) {
    return `${bytes} B`;
  }
  const units = ["KiB", "MiB", "GiB", "TiB"];
  let value = bytes / 1024;
  let unitIdx = 0;
  while (value >= 1024 && unitIdx < units.length - 1) {
    value /= 1024;
    unitIdx += 1;
  }
  return `${value.toFixed(1)} ${units[unitIdx] ?? "KiB"}`;
}

function VirtualizedDiffTree(props: {
  items: Array<TreeItemData>;
  nodeMap: ReadonlyMap<string, DiffTreeNode>;
  initialExpanded: Array<string>;
  lang: Language;
  kindLabel: (kind: DiffKind) => string;
  ui: (ja: string, en: string) => string;
}) {
  const [scrollerEl, setScrollerEl] = createSignal<HTMLDivElement | null>(null);
  let rafId: number | null = null;
  let pendingTop = 0;
  const [scrollTop, setScrollTop] = createSignal(0);
  const [measuredHeight, setMeasuredHeight] = createSignal(0);
  const [expanded, setExpanded] = createSignal<Array<string>>(() => props.initialExpanded);

  onCleanup(() => {
    if (rafId !== null) {
      cancelAnimationFrame(rafId);
      rafId = null;
    }
  });

  const updateHeight = (h: number) => {
    const rounded = Math.round(h);
    if (rounded > 0) {
      setMeasuredHeight((prev) => (prev === rounded ? prev : rounded));
    }
  };

  createEffect(
    () => scrollerEl(),
    (node) => {
      if (!node) {
        return;
      }
      if (node.clientHeight > 0) {
        updateHeight(node.clientHeight);
      }
      if (typeof ResizeObserver === "undefined") {
        return;
      }
      const observer = new ResizeObserver((entries) => {
        const entry = entries[0];
        if (entry) {
          updateHeight(entry.contentRect.height);
        }
      });
      observer.observe(node);
      return () => {
        observer.disconnect();
      };
    },
  );

  const rows = createMemo(() => visibleTreeRows(props.items, expanded()));
  const totalHeight = createMemo(() => rows().length * DIFF_ROW_HEIGHT);
  const viewportHeight = createMemo(() =>
    measuredHeight() > 0 ? measuredHeight() : DIFF_FALLBACK_VIEWPORT_HEIGHT,
  );
  const maxScrollTop = createMemo(() => Math.max(0, totalHeight() - viewportHeight()));
  const effectiveScrollTop = createMemo(() => Math.min(scrollTop(), maxScrollTop()));
  const start = createMemo(() =>
    Math.max(0, Math.floor(effectiveScrollTop() / DIFF_ROW_HEIGHT) - DIFF_OVERSCAN),
  );
  const end = createMemo(() =>
    Math.min(
      rows().length,
      Math.ceil((effectiveScrollTop() + viewportHeight()) / DIFF_ROW_HEIGHT) + DIFF_OVERSCAN,
    ),
  );
  const visibleRows = createMemo(() => rows().slice(start(), end()));

  const handleScroll = (e: Event & { currentTarget: HTMLDivElement }) => {
    pendingTop = e.currentTarget.scrollTop;
    if (rafId !== null) {
      return;
    }
    rafId = requestAnimationFrame(() => {
      rafId = null;
      setScrollTop(pendingTop);
    });
  };

  return (
    <div ref={setScrollerEl} class="restore-diff-tree-container" onScroll={handleScroll}>
      <Tree
        class="restore-diff-tree"
        data-lang={props.lang}
        aria-label={props.ui("差分ツリー", "Diff tree")}
        items={props.items}
        expanded={expanded()}
        onExpandedChange={setExpanded}
        expandOnPress
        onHighlight={(_value, { index }) => {
          const el = scrollerEl();
          if (!el) {
            return;
          }
          const top = index * DIFF_ROW_HEIGHT;
          if (top < el.scrollTop) {
            el.scrollTop = top;
            setScrollTop(el.scrollTop);
          } else if (top + DIFF_ROW_HEIGHT > el.scrollTop + el.clientHeight) {
            el.scrollTop = Math.max(0, top + DIFF_ROW_HEIGHT - el.clientHeight);
            setScrollTop(el.scrollTop);
          }
        }}
        style={{ height: `${totalHeight()}px` }}
      >
        <For each={visibleRows()}>
          {(row) => {
            const node = () => props.nodeMap.get(row.item.value);
            return (
              <Show when={node()}>
                {(resolved) => {
                  const asFolder = () => {
                    const cur = resolved();
                    return cur.type === "folder" ? cur : undefined;
                  };
                  const asFile = () => {
                    const cur = resolved();
                    return cur.type === "file" ? cur : undefined;
                  };
                  return (
                    <Show
                      when={asFolder()}
                      fallback={
                        <Show when={asFile()}>
                          {(fileNode) => (
                            <TreeItem
                              value={fileNode().id}
                              style={{ top: `${row.index * DIFF_ROW_HEIGHT}px` }}
                            >
                              <TreeItemLabel
                                class={`restore-diff-tree-file is-${fileNode().kind}`}
                                title={fileNode().entry.path}
                              >
                                <span class={`restore-diff-pill is-${fileNode().kind}`}>
                                  {props.kindLabel(fileNode().kind)}
                                </span>
                                <span class="restore-diff-name">{fileNode().name}</span>
                                <Show
                                  when={
                                    typeof fileNode().entry.sizeDiff === "number" &&
                                    fileNode().entry.sizeDiff !== 0
                                  }
                                >
                                  <span
                                    class={`restore-diff-size ${(fileNode().entry.sizeDiff ?? 0) > 0 ? "is-pos" : "is-neg"}`}
                                  >
                                    {formatSizeDelta(fileNode().entry.sizeDiff ?? 0)}
                                  </span>
                                </Show>
                              </TreeItemLabel>
                            </TreeItem>
                          )}
                        </Show>
                      }
                    >
                      {(folderNode) => (
                        <TreeItem
                          value={folderNode().id}
                          style={{ top: `${row.index * DIFF_ROW_HEIGHT}px` }}
                        >
                          <TreeItemLabel class="restore-diff-tree-folder">
                            <TreeItemIndicator>
                              <ChevronIcon size={13} />
                            </TreeItemIndicator>
                            <ProfilesIcon size={14} class="restore-diff-folder-icon" />
                            <span class="restore-diff-folder-name" title={folderNode().name}>
                              {folderNode().name}
                            </span>
                            <span class="restore-diff-folder-badges">
                              <Show when={folderNode().counts.added > 0}>
                                <span
                                  class="restore-diff-folder-badge is-added"
                                  title={props.ui(
                                    `追加: ${folderNode().counts.added}`,
                                    `Added: ${folderNode().counts.added}`,
                                  )}
                                >
                                  {folderNode().counts.added}
                                </span>
                              </Show>
                              <Show when={folderNode().counts.modified > 0}>
                                <span
                                  class="restore-diff-folder-badge is-modified"
                                  title={props.ui(
                                    `変更: ${folderNode().counts.modified}`,
                                    `Modified: ${folderNode().counts.modified}`,
                                  )}
                                >
                                  {folderNode().counts.modified}
                                </span>
                              </Show>
                              <Show when={folderNode().counts.removed > 0}>
                                <span
                                  class="restore-diff-folder-badge is-removed"
                                  title={props.ui(
                                    `削除: ${folderNode().counts.removed}`,
                                    `Removed: ${folderNode().counts.removed}`,
                                  )}
                                >
                                  {folderNode().counts.removed}
                                </span>
                              </Show>
                              <Show when={folderNode().counts.other > 0}>
                                <span
                                  class="restore-diff-folder-badge is-other"
                                  title={props.ui(
                                    `その他: ${folderNode().counts.other}`,
                                    `Other: ${folderNode().counts.other}`,
                                  )}
                                >
                                  {folderNode().counts.other}
                                </span>
                              </Show>
                            </span>
                          </TreeItemLabel>
                        </TreeItem>
                      )}
                    </Show>
                  );
                }}
              </Show>
            );
          }}
        </For>
      </Tree>
    </div>
  );
}

export function SnapshotDiffDialog(props: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  snapshotA?: SnapshotInfo;
  snapshotB?: SnapshotInfo;
  entries: ReadonlyArray<DiffEntry>;
  loading: boolean;
  lang: Language;
}) {
  const ui = (ja: string, en: string) => (props.lang === "ja" ? ja : en);
  const [kindFilter, setKindFilter] = createSignal<DiffFilter>("all");
  const [query, setQuery] = createSignal("");
  const [copied, setCopied] = createSignal(false);
  let copyTimer: number | null = null;

  onCleanup(() => {
    if (copyTimer !== null) {
      window.clearTimeout(copyTimer);
      copyTimer = null;
    }
  });

  const classified = createMemo<Array<ClassifiedDiffItem>>(() =>
    props.entries.map((entry) => ({
      entry,
      kind: classifyDiffModifier(entry.modifier),
    })),
  );

  const counts = createMemo(() => {
    const c: DiffCounts = { added: 0, modified: 0, removed: 0, other: 0 };
    for (const item of classified()) {
      addCount(c, item.kind);
    }
    return { total: classified().length, ...c };
  });

  const filtered = createMemo(() => {
    const q = query().trim().toLowerCase();
    const kf = kindFilter();
    return classified().filter((item) => {
      if (kf !== "all" && item.kind !== kf) {
        return false;
      }
      if (q && !item.entry.path.toLowerCase().includes(q)) {
        return false;
      }
      return true;
    });
  });

  const treeData = createMemo(() => buildDiffTree(filtered()));

  const kindLabel = (kind: DiffKind): string => {
    switch (kind) {
      case "added":
        return ui("追加", "Added");
      case "modified":
        return ui("変更", "Modified");
      case "removed":
        return ui("削除", "Removed");
      default:
        return ui("その他", "Other");
    }
  };

  const handleCopy = () => {
    const current = filtered();
    if (!navigator.clipboard?.writeText || current.length === 0) {
      return;
    }
    const text = current.map((item) => `${item.entry.modifier}  ${item.entry.path}`).join("\n");
    void navigator.clipboard
      .writeText(text)
      .then(() => {
        setCopied(true);
        if (copyTimer !== null) {
          window.clearTimeout(copyTimer);
        }
        copyTimer = window.setTimeout(() => {
          copyTimer = null;
          setCopied(false);
        }, 1600);
      })
      .catch(() => {
        // Ignore clipboard errors in headless/unfocused environments.
      });
  };

  return (
    <Dialog open={props.open} onOpenChange={props.onOpenChange}>
      <DialogBackdrop />
      <DialogContent class="restore-diff-dialog">
        <div class="restore-diff-inner">
          <div class="row-between restore-diff-header">
            <div class="row-compact">
              <DialogTitle>{props.title}</DialogTitle>
              <Show when={!props.loading}>
                <span class="badge restore-diff-total-badge">
                  {ui(`${counts().total} 件の変更`, `${counts().total} changes`)}
                </span>
              </Show>
            </div>
          </div>

          <Show when={props.snapshotA && props.snapshotB}>
            <DialogDescription class="sr-only">
              {`${props.snapshotA?.shortId ?? ""} → ${props.snapshotB?.shortId ?? ""}`}
            </DialogDescription>
            <div class="restore-diff-compare-cards">
              <div class="restore-diff-snap-card">
                <span class="restore-diff-num-badge">1</span>
                <div class="restore-diff-snap-meta">
                  <div class="row-compact">
                    <code>{props.snapshotA?.shortId}</code>
                    <span class="restore-diff-snap-size">
                      {formatBytesCompact(props.snapshotA?.size ?? 0)}
                    </span>
                  </div>
                  <span class="restore-diff-snap-time">
                    {formatDateTime(props.snapshotA?.time ?? "", props.lang)}
                  </span>
                </div>
              </div>
              <span class="restore-diff-arrow" aria-hidden="true">
                →
              </span>
              <div class="restore-diff-snap-card">
                <span class="restore-diff-num-badge">2</span>
                <div class="restore-diff-snap-meta">
                  <div class="row-compact">
                    <code>{props.snapshotB?.shortId}</code>
                    <span class="restore-diff-snap-size">
                      {formatBytesCompact(props.snapshotB?.size ?? 0)}
                    </span>
                  </div>
                  <span class="restore-diff-snap-time">
                    {formatDateTime(props.snapshotB?.time ?? "", props.lang)}
                  </span>
                </div>
              </div>
            </div>
          </Show>

          <Show
            when={!props.loading}
            fallback={
              <>
                <div
                  class="restore-diff-stat-bar restore-diff-stat-bar-skeleton"
                  aria-hidden="true"
                />

                <div class="restore-diff-toolbar">
                  <div
                    class="restore-diff-chips"
                    role="group"
                    aria-label={ui("変更種別フィルタ", "Filter by change type")}
                  >
                    <button type="button" class="restore-diff-chip" disabled>
                      <span>{ui("すべて", "All")}</span>
                    </button>
                    <button type="button" class="restore-diff-chip is-added" disabled>
                      <span class="restore-diff-dot is-added" aria-hidden="true" />
                      <span>{ui("追加", "Added")}</span>
                    </button>
                    <button type="button" class="restore-diff-chip is-modified" disabled>
                      <span class="restore-diff-dot is-modified" aria-hidden="true" />
                      <span>{ui("変更", "Modified")}</span>
                    </button>
                    <button type="button" class="restore-diff-chip is-removed" disabled>
                      <span class="restore-diff-dot is-removed" aria-hidden="true" />
                      <span>{ui("削除", "Removed")}</span>
                    </button>
                  </div>

                  <Input
                    class="restore-diff-search"
                    aria-label={ui("差分をパスで絞り込み", "Filter diff by path")}
                    placeholder={ui("パスで絞り込み", "Filter by path")}
                    value=""
                    disabled
                    readonly
                  />
                </div>

                <div
                  class="restore-diff-tree-container restore-diff-skeleton-tree"
                  aria-busy="true"
                >
                  <For each={SKELETON_ROWS}>
                    {(row) => (
                      <div
                        class={`restore-diff-skeleton-row is-${row.kind}`}
                        style={{
                          "padding-inline-start": `calc(var(--diff-gutter, 50px) + ${row.level * 18 + 8}px)`,
                        }}
                      >
                        <Show when={row.kind === "file"}>
                          <span class="skeleton-pill restore-diff-skeleton-pill" />
                        </Show>
                        <span
                          class="skeleton-line restore-diff-skeleton-name"
                          style={{ width: row.width }}
                        />
                        <span class="skeleton-line restore-diff-skeleton-meta" />
                      </div>
                    )}
                  </For>
                </div>
              </>
            }
          >
            <Show
              when={counts().total > 0}
              fallback={
                <EmptyState
                  icon={false}
                  compact
                  description={ui(
                    "2つの履歴の間に差分はありません",
                    "No differences between the two snapshots",
                  )}
                />
              }
            >
              <div class="restore-diff-stat-bar" aria-hidden="true">
                <Show when={counts().added > 0}>
                  <span
                    class="restore-diff-bar-seg is-added"
                    style={{ "flex-grow": counts().added }}
                  />
                </Show>
                <Show when={counts().modified > 0}>
                  <span
                    class="restore-diff-bar-seg is-modified"
                    style={{ "flex-grow": counts().modified }}
                  />
                </Show>
                <Show when={counts().removed > 0}>
                  <span
                    class="restore-diff-bar-seg is-removed"
                    style={{ "flex-grow": counts().removed }}
                  />
                </Show>
                <Show when={counts().other > 0}>
                  <span
                    class="restore-diff-bar-seg is-other"
                    style={{ "flex-grow": counts().other }}
                  />
                </Show>
              </div>

              <div class="restore-diff-toolbar">
                <div
                  class="restore-diff-chips"
                  role="group"
                  aria-label={ui("変更種別フィルタ", "Filter by change type")}
                >
                  <button
                    type="button"
                    class="restore-diff-chip"
                    data-active={kindFilter() === "all" || undefined}
                    onClick={() => setKindFilter("all")}
                  >
                    <span>{ui("すべて", "All")}</span>
                    <span class="restore-diff-chip-count">{counts().total}</span>
                  </button>
                  <button
                    type="button"
                    class="restore-diff-chip is-added"
                    data-active={kindFilter() === "added" || undefined}
                    disabled={counts().added === 0}
                    onClick={() => setKindFilter(kindFilter() === "added" ? "all" : "added")}
                  >
                    <span class="restore-diff-dot is-added" aria-hidden="true" />
                    <span>{ui("追加", "Added")}</span>
                    <span class="restore-diff-chip-count">{counts().added}</span>
                  </button>
                  <button
                    type="button"
                    class="restore-diff-chip is-modified"
                    data-active={kindFilter() === "modified" || undefined}
                    disabled={counts().modified === 0}
                    onClick={() => setKindFilter(kindFilter() === "modified" ? "all" : "modified")}
                  >
                    <span class="restore-diff-dot is-modified" aria-hidden="true" />
                    <span>{ui("変更", "Modified")}</span>
                    <span class="restore-diff-chip-count">{counts().modified}</span>
                  </button>
                  <button
                    type="button"
                    class="restore-diff-chip is-removed"
                    data-active={kindFilter() === "removed" || undefined}
                    disabled={counts().removed === 0}
                    onClick={() => setKindFilter(kindFilter() === "removed" ? "all" : "removed")}
                  >
                    <span class="restore-diff-dot is-removed" aria-hidden="true" />
                    <span>{ui("削除", "Removed")}</span>
                    <span class="restore-diff-chip-count">{counts().removed}</span>
                  </button>
                  <Show when={counts().other > 0}>
                    <button
                      type="button"
                      class="restore-diff-chip is-other"
                      data-active={kindFilter() === "other" || undefined}
                      onClick={() => setKindFilter(kindFilter() === "other" ? "all" : "other")}
                    >
                      <span class="restore-diff-dot is-other" aria-hidden="true" />
                      <span>{ui("その他", "Other")}</span>
                      <span class="restore-diff-chip-count">{counts().other}</span>
                    </button>
                  </Show>
                </div>

                <Input
                  class="restore-diff-search"
                  aria-label={ui("差分をパスで絞り込み", "Filter diff by path")}
                  placeholder={ui("パスで絞り込み", "Filter by path")}
                  value={query()}
                  onInput={(e) => setQuery(e.currentTarget.value)}
                  onChange={(e) => setQuery(e.currentTarget.value)}
                />
              </div>

              <Show
                when={filtered().length > 0}
                fallback={
                  <div class="restore-diff-tree-container">
                    <EmptyState
                      icon={false}
                      compact
                      description={ui(
                        "条件に一致する差分はありません",
                        "No diff entries match the current filter",
                      )}
                    >
                      <Button
                        class="btn-compact"
                        onClick={() => {
                          setKindFilter("all");
                          setQuery("");
                        }}
                      >
                        {ui("絞り込みを解除", "Clear filter")}
                      </Button>
                    </EmptyState>
                  </div>
                }
              >
                <VirtualizedDiffTree
                  items={treeData().items}
                  nodeMap={treeData().nodeMap}
                  initialExpanded={treeData().folderIds}
                  lang={props.lang}
                  kindLabel={kindLabel}
                  ui={ui}
                />
              </Show>
            </Show>
          </Show>

          <div class="row-between restore-diff-footer">
            <div class="row-compact">
              <Show
                when={!props.loading}
                fallback={
                  <>
                    <span class="skeleton-line" style={{ width: "88px", height: "14px" }} />
                    <Button type="button" class="btn-compact" disabled>
                      <CopyIcon size={13} />
                      {ui("差分をコピー", "Copy diff")}
                    </Button>
                  </>
                }
              >
                <Show when={counts().total > 0}>
                  <span class="restore-diff-footer-count">
                    {filtered().length === counts().total
                      ? ui(`${counts().total} 件を表示中`, `Showing ${counts().total}`)
                      : ui(
                          `${counts().total} 件中 ${filtered().length} 件を表示`,
                          `Showing ${filtered().length} of ${counts().total}`,
                        )}
                  </span>
                  <Button
                    type="button"
                    class="btn-compact"
                    disabled={filtered().length === 0}
                    onClick={handleCopy}
                  >
                    <Show when={copied()} fallback={<CopyIcon size={13} />}>
                      <CheckIcon size={13} />
                    </Show>
                    {copied() ? ui("コピーしました", "Copied") : ui("差分をコピー", "Copy diff")}
                  </Button>
                </Show>
              </Show>
            </div>
            <DialogClose>{ui("閉じる", "Close")}</DialogClose>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}
