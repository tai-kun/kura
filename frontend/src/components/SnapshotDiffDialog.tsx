import { useCallback, useMemo, useRef, useState } from "react";
import { Button } from "@ui-sdk/react/button";
import {
  Dialog,
  DialogBackdrop,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogTitle,
} from "@ui-sdk/react/dialog";
import { Input } from "@ui-sdk/react/input";
import {
  Tree,
  TreeItem,
  TreeItemIndicator,
  TreeItemLabel,
  visibleTreeRows,
} from "@ui-sdk/react/tree";
import type { TreeItemData } from "@ui-sdk/react/tree";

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

function VirtualizedDiffTree({
  items,
  nodeMap,
  initialExpanded,
  lang,
  kindLabel,
  ui,
}: {
  items: Array<TreeItemData>;
  nodeMap: ReadonlyMap<string, DiffTreeNode>;
  initialExpanded: Array<string>;
  lang: Language;
  kindLabel: (kind: DiffKind) => string;
  ui: (ja: string, en: string) => string;
}) {
  const scrollerNodeRef = useRef<HTMLDivElement | null>(null);
  const rafRef = useRef<number | null>(null);
  const pendingTopRef = useRef(0);
  const [scrollTop, setScrollTop] = useState(0);
  const [measuredHeight, setMeasuredHeight] = useState(0);
  const [expanded, setExpanded] = useState<Array<string>>(() => initialExpanded);

  const scrollerRef = useCallback((node: HTMLDivElement | null) => {
    scrollerNodeRef.current = node;
    let observer: ResizeObserver | null = null;
    if (node) {
      const updateHeight = (h: number) => {
        const rounded = Math.round(h);
        if (rounded > 0) {
          setMeasuredHeight((prev) => (prev === rounded ? prev : rounded));
        }
      };
      if (node.clientHeight > 0) {
        updateHeight(node.clientHeight);
      }
      if (typeof ResizeObserver !== "undefined") {
        observer = new ResizeObserver((entries) => {
          const entry = entries[0];
          if (entry) {
            updateHeight(entry.contentRect.height);
          }
        });
        observer.observe(node);
      }
    }
    return () => {
      observer?.disconnect();
      scrollerNodeRef.current = null;
      if (rafRef.current !== null) {
        cancelAnimationFrame(rafRef.current);
        rafRef.current = null;
      }
    };
  }, []);

  const rows = useMemo(() => visibleTreeRows(items, expanded), [items, expanded]);
  const totalHeight = rows.length * DIFF_ROW_HEIGHT;
  const viewportHeight = measuredHeight > 0 ? measuredHeight : DIFF_FALLBACK_VIEWPORT_HEIGHT;
  const maxScrollTop = Math.max(0, totalHeight - viewportHeight);
  const effectiveScrollTop = Math.min(scrollTop, maxScrollTop);
  const start = Math.max(0, Math.floor(effectiveScrollTop / DIFF_ROW_HEIGHT) - DIFF_OVERSCAN);
  const end = Math.min(
    rows.length,
    Math.ceil((effectiveScrollTop + viewportHeight) / DIFF_ROW_HEIGHT) + DIFF_OVERSCAN,
  );

  const handleScroll = useCallback((e: React.UIEvent<HTMLDivElement>) => {
    pendingTopRef.current = e.currentTarget.scrollTop;
    if (rafRef.current !== null) {
      return;
    }
    rafRef.current = requestAnimationFrame(() => {
      rafRef.current = null;
      setScrollTop(pendingTopRef.current);
    });
  }, []);

  return (
    <div ref={scrollerRef} className="restore-diff-tree-container" onScroll={handleScroll}>
      <Tree
        className="restore-diff-tree"
        data-lang={lang}
        aria-label={ui("差分ツリー", "Diff tree")}
        items={items}
        expanded={expanded}
        onExpandedChange={setExpanded}
        expandOnPress
        onHighlight={(_value, { index }) => {
          const el = scrollerNodeRef.current;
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
        style={{ height: totalHeight }}
      >
        {rows.slice(start, end).map(({ item, index }) => {
          const node = nodeMap.get(item.value);
          if (!node) {
            return null;
          }
          if (node.type === "folder") {
            return (
              <TreeItem key={node.id} value={node.id} style={{ top: index * DIFF_ROW_HEIGHT }}>
                <TreeItemLabel className="restore-diff-tree-folder">
                  <TreeItemIndicator>
                    <ChevronIcon size={13} />
                  </TreeItemIndicator>
                  <ProfilesIcon size={14} className="restore-diff-folder-icon" />
                  <span className="restore-diff-folder-name" title={node.name}>
                    {node.name}
                  </span>
                  <span className="restore-diff-folder-badges">
                    {node.counts.added > 0 && (
                      <span
                        className="restore-diff-folder-badge is-added"
                        title={ui(`追加: ${node.counts.added}`, `Added: ${node.counts.added}`)}
                      >
                        {node.counts.added}
                      </span>
                    )}
                    {node.counts.modified > 0 && (
                      <span
                        className="restore-diff-folder-badge is-modified"
                        title={ui(
                          `変更: ${node.counts.modified}`,
                          `Modified: ${node.counts.modified}`,
                        )}
                      >
                        {node.counts.modified}
                      </span>
                    )}
                    {node.counts.removed > 0 && (
                      <span
                        className="restore-diff-folder-badge is-removed"
                        title={ui(
                          `削除: ${node.counts.removed}`,
                          `Removed: ${node.counts.removed}`,
                        )}
                      >
                        {node.counts.removed}
                      </span>
                    )}
                    {node.counts.other > 0 && (
                      <span
                        className="restore-diff-folder-badge is-other"
                        title={ui(`その他: ${node.counts.other}`, `Other: ${node.counts.other}`)}
                      >
                        {node.counts.other}
                      </span>
                    )}
                  </span>
                </TreeItemLabel>
              </TreeItem>
            );
          }
          return (
            <TreeItem key={node.id} value={node.id} style={{ top: index * DIFF_ROW_HEIGHT }}>
              <TreeItemLabel
                className={`restore-diff-tree-file is-${node.kind}`}
                title={node.entry.path}
              >
                <span className={`restore-diff-pill is-${node.kind}`}>{kindLabel(node.kind)}</span>
                <span className="restore-diff-name">{node.name}</span>
                {typeof node.entry.sizeDiff === "number" && node.entry.sizeDiff !== 0 && (
                  <span
                    className={`restore-diff-size ${node.entry.sizeDiff > 0 ? "is-pos" : "is-neg"}`}
                  >
                    {formatSizeDelta(node.entry.sizeDiff)}
                  </span>
                )}
              </TreeItemLabel>
            </TreeItem>
          );
        })}
      </Tree>
    </div>
  );
}

export function SnapshotDiffDialog({
  open,
  onOpenChange,
  title,
  snapshotA,
  snapshotB,
  entries,
  loading,
  lang,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  snapshotA?: SnapshotInfo;
  snapshotB?: SnapshotInfo;
  entries: ReadonlyArray<DiffEntry>;
  loading: boolean;
  lang: Language;
}) {
  const isJa = lang === "ja";
  const ui = (ja: string, en: string) => (isJa ? ja : en);
  const [kindFilter, setKindFilter] = useState<DiffFilter>("all");
  const [query, setQuery] = useState("");
  const [copied, setCopied] = useState(false);
  const copyTimerRef = useRef<number | null>(null);

  const rootRef = useCallback((_node: HTMLDivElement | null) => {
    return () => {
      if (copyTimerRef.current !== null) {
        window.clearTimeout(copyTimerRef.current);
        copyTimerRef.current = null;
      }
    };
  }, []);

  const classified = useMemo<Array<ClassifiedDiffItem>>(
    () =>
      entries.map((entry) => ({
        entry,
        kind: classifyDiffModifier(entry.modifier),
      })),
    [entries],
  );

  const counts = useMemo(() => {
    const c: DiffCounts = { added: 0, modified: 0, removed: 0, other: 0 };
    for (const item of classified) {
      addCount(c, item.kind);
    }
    return { total: classified.length, ...c };
  }, [classified]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    return classified.filter((item) => {
      if (kindFilter !== "all" && item.kind !== kindFilter) {
        return false;
      }
      if (q && !item.entry.path.toLowerCase().includes(q)) {
        return false;
      }
      return true;
    });
  }, [classified, kindFilter, query]);

  const treeData = useMemo(() => buildDiffTree(filtered), [filtered]);
  const treeKey = `${kindFilter}:${query.trim()}:${counts.total}`;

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
    if (!navigator.clipboard?.writeText || filtered.length === 0) {
      return;
    }
    const text = filtered.map((item) => `${item.entry.modifier}  ${item.entry.path}`).join("\n");
    void navigator.clipboard
      .writeText(text)
      .then(() => {
        setCopied(true);
        if (copyTimerRef.current !== null) {
          window.clearTimeout(copyTimerRef.current);
        }
        copyTimerRef.current = window.setTimeout(() => {
          copyTimerRef.current = null;
          setCopied(false);
        }, 1600);
      })
      .catch(() => {
        // Ignore clipboard errors in headless/unfocused environments.
      });
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogBackdrop />
      <DialogContent className="restore-diff-dialog">
        <div ref={rootRef} className="restore-diff-inner">
          <div className="row-between restore-diff-header">
            <div className="row-compact">
              <DialogTitle>{title}</DialogTitle>
              {!loading && (
                <span className="badge restore-diff-total-badge">
                  {ui(`${counts.total} 件の変更`, `${counts.total} changes`)}
                </span>
              )}
            </div>
          </div>

          {snapshotA && snapshotB && (
            <>
              <DialogDescription className="sr-only">
                {`${snapshotA.shortId} → ${snapshotB.shortId}`}
              </DialogDescription>
              <div className="restore-diff-compare-cards">
                <div className="restore-diff-snap-card">
                  <span className="restore-diff-num-badge">1</span>
                  <div className="restore-diff-snap-meta">
                    <div className="row-compact">
                      <code>{snapshotA.shortId}</code>
                      <span className="restore-diff-snap-size">
                        {formatBytesCompact(snapshotA.size ?? 0)}
                      </span>
                    </div>
                    <span className="restore-diff-snap-time">
                      {formatDateTime(snapshotA.time, lang)}
                    </span>
                  </div>
                </div>
                <span className="restore-diff-arrow" aria-hidden="true">
                  →
                </span>
                <div className="restore-diff-snap-card">
                  <span className="restore-diff-num-badge">2</span>
                  <div className="restore-diff-snap-meta">
                    <div className="row-compact">
                      <code>{snapshotB.shortId}</code>
                      <span className="restore-diff-snap-size">
                        {formatBytesCompact(snapshotB.size ?? 0)}
                      </span>
                    </div>
                    <span className="restore-diff-snap-time">
                      {formatDateTime(snapshotB.time, lang)}
                    </span>
                  </div>
                </div>
              </div>
            </>
          )}

          {loading ? (
            <>
              <div
                className="restore-diff-stat-bar restore-diff-stat-bar-skeleton"
                aria-hidden="true"
              />

              <div className="restore-diff-toolbar">
                <div
                  className="restore-diff-chips"
                  role="group"
                  aria-label={ui("変更種別フィルタ", "Filter by change type")}
                >
                  <button type="button" className="restore-diff-chip" disabled>
                    <span>{ui("すべて", "All")}</span>
                  </button>
                  <button type="button" className="restore-diff-chip is-added" disabled>
                    <span className="restore-diff-dot is-added" aria-hidden="true" />
                    <span>{ui("追加", "Added")}</span>
                  </button>
                  <button type="button" className="restore-diff-chip is-modified" disabled>
                    <span className="restore-diff-dot is-modified" aria-hidden="true" />
                    <span>{ui("変更", "Modified")}</span>
                  </button>
                  <button type="button" className="restore-diff-chip is-removed" disabled>
                    <span className="restore-diff-dot is-removed" aria-hidden="true" />
                    <span>{ui("削除", "Removed")}</span>
                  </button>
                </div>

                <Input
                  className="restore-diff-search"
                  aria-label={ui("差分をパスで絞り込み", "Filter diff by path")}
                  placeholder={ui("パスで絞り込み", "Filter by path")}
                  value=""
                  disabled
                  readOnly
                />
              </div>

              <div
                className="restore-diff-tree-container restore-diff-skeleton-tree"
                aria-busy="true"
              >
                {[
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
                ].map((row, idx) => (
                  <div
                    key={idx}
                    className={`restore-diff-skeleton-row is-${row.kind}`}
                    style={{
                      paddingInlineStart: `calc(var(--diff-gutter, 50px) + ${row.level * 18 + 8}px)`,
                    }}
                  >
                    {row.kind === "file" && (
                      <span className="skeleton-pill restore-diff-skeleton-pill" />
                    )}
                    <span
                      className="skeleton-line restore-diff-skeleton-name"
                      style={{ width: row.width }}
                    />
                    <span className="skeleton-line restore-diff-skeleton-meta" />
                  </div>
                ))}
              </div>
            </>
          ) : counts.total === 0 ? (
            <EmptyState
              icon={false}
              compact
              description={ui(
                "2つの履歴の間に差分はありません",
                "No differences between the two snapshots",
              )}
            />
          ) : (
            <>
              <div className="restore-diff-stat-bar" aria-hidden="true">
                {counts.added > 0 && (
                  <span
                    className="restore-diff-bar-seg is-added"
                    style={{ flexGrow: counts.added }}
                  />
                )}
                {counts.modified > 0 && (
                  <span
                    className="restore-diff-bar-seg is-modified"
                    style={{ flexGrow: counts.modified }}
                  />
                )}
                {counts.removed > 0 && (
                  <span
                    className="restore-diff-bar-seg is-removed"
                    style={{ flexGrow: counts.removed }}
                  />
                )}
                {counts.other > 0 && (
                  <span
                    className="restore-diff-bar-seg is-other"
                    style={{ flexGrow: counts.other }}
                  />
                )}
              </div>

              <div className="restore-diff-toolbar">
                <div
                  className="restore-diff-chips"
                  role="group"
                  aria-label={ui("変更種別フィルタ", "Filter by change type")}
                >
                  <button
                    type="button"
                    className="restore-diff-chip"
                    data-active={kindFilter === "all" || undefined}
                    onClick={() => setKindFilter("all")}
                  >
                    <span>{ui("すべて", "All")}</span>
                    <span className="restore-diff-chip-count">{counts.total}</span>
                  </button>
                  <button
                    type="button"
                    className="restore-diff-chip is-added"
                    data-active={kindFilter === "added" || undefined}
                    disabled={counts.added === 0}
                    onClick={() => setKindFilter(kindFilter === "added" ? "all" : "added")}
                  >
                    <span className="restore-diff-dot is-added" aria-hidden="true" />
                    <span>{ui("追加", "Added")}</span>
                    <span className="restore-diff-chip-count">{counts.added}</span>
                  </button>
                  <button
                    type="button"
                    className="restore-diff-chip is-modified"
                    data-active={kindFilter === "modified" || undefined}
                    disabled={counts.modified === 0}
                    onClick={() => setKindFilter(kindFilter === "modified" ? "all" : "modified")}
                  >
                    <span className="restore-diff-dot is-modified" aria-hidden="true" />
                    <span>{ui("変更", "Modified")}</span>
                    <span className="restore-diff-chip-count">{counts.modified}</span>
                  </button>
                  <button
                    type="button"
                    className="restore-diff-chip is-removed"
                    data-active={kindFilter === "removed" || undefined}
                    disabled={counts.removed === 0}
                    onClick={() => setKindFilter(kindFilter === "removed" ? "all" : "removed")}
                  >
                    <span className="restore-diff-dot is-removed" aria-hidden="true" />
                    <span>{ui("削除", "Removed")}</span>
                    <span className="restore-diff-chip-count">{counts.removed}</span>
                  </button>
                  {counts.other > 0 && (
                    <button
                      type="button"
                      className="restore-diff-chip is-other"
                      data-active={kindFilter === "other" || undefined}
                      onClick={() => setKindFilter(kindFilter === "other" ? "all" : "other")}
                    >
                      <span className="restore-diff-dot is-other" aria-hidden="true" />
                      <span>{ui("その他", "Other")}</span>
                      <span className="restore-diff-chip-count">{counts.other}</span>
                    </button>
                  )}
                </div>

                <Input
                  className="restore-diff-search"
                  aria-label={ui("差分をパスで絞り込み", "Filter diff by path")}
                  placeholder={ui("パスで絞り込み", "Filter by path")}
                  value={query}
                  onChange={(e) => setQuery(e.target.value)}
                />
              </div>

              {filtered.length === 0 ? (
                <div className="restore-diff-tree-container">
                  <EmptyState
                    icon={false}
                    compact
                    description={ui(
                      "条件に一致する差分はありません",
                      "No diff entries match the current filter",
                    )}
                  >
                    <Button
                      className="btn-compact"
                      onClick={() => {
                        setKindFilter("all");
                        setQuery("");
                      }}
                    >
                      {ui("絞り込みを解除", "Clear filter")}
                    </Button>
                  </EmptyState>
                </div>
              ) : (
                <VirtualizedDiffTree
                  key={treeKey}
                  items={treeData.items}
                  nodeMap={treeData.nodeMap}
                  initialExpanded={treeData.folderIds}
                  lang={lang}
                  kindLabel={kindLabel}
                  ui={ui}
                />
              )}
            </>
          )}

          <div className="row-between restore-diff-footer">
            <div className="row-compact">
              {loading ? (
                <>
                  <span className="skeleton-line" style={{ width: 88, height: 14 }} />
                  <Button type="button" className="btn-compact" disabled>
                    <CopyIcon size={13} />
                    {ui("差分をコピー", "Copy diff")}
                  </Button>
                </>
              ) : (
                counts.total > 0 && (
                  <>
                    <span className="restore-diff-footer-count">
                      {filtered.length === counts.total
                        ? ui(`${counts.total} 件を表示中`, `Showing ${counts.total}`)
                        : ui(
                            `${counts.total} 件中 ${filtered.length} 件を表示`,
                            `Showing ${filtered.length} of ${counts.total}`,
                          )}
                    </span>
                    <Button
                      type="button"
                      className="btn-compact"
                      disabled={filtered.length === 0}
                      onClick={handleCopy}
                    >
                      {copied ? <CheckIcon size={13} /> : <CopyIcon size={13} />}
                      {copied ? ui("コピーしました", "Copied") : ui("差分をコピー", "Copy diff")}
                    </Button>
                  </>
                )
              )}
            </div>
            <DialogClose>{ui("閉じる", "Close")}</DialogClose>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}
