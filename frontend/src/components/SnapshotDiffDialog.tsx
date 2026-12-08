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

import { formatDateTime } from "../lib/formatters";
import type { DiffEntry, Language, SnapshotInfo } from "../types/kura";
import { EmptyState } from "./FormControls";
import { CheckIcon, CopyIcon } from "./Icons";

type DiffKind = "added" | "modified" | "removed" | "other";
type DiffFilter = "all" | DiffKind;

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

function splitPathParts(fullPath: string) {
  const normalized = fullPath.replaceAll("\\", "/");
  const idx = normalized.lastIndexOf("/");
  if (idx === -1) {
    return { dir: "", name: normalized };
  }
  return {
    dir: normalized.slice(0, idx + 1),
    name: normalized.slice(idx + 1),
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

  const classified = useMemo(
    () =>
      entries.map((entry) => ({
        entry,
        kind: classifyDiffModifier(entry.modifier),
        parts: splitPathParts(entry.path),
      })),
    [entries],
  );

  const counts = useMemo(() => {
    let added = 0;
    let modified = 0;
    let removed = 0;
    let other = 0;
    for (const item of classified) {
      if (item.kind === "added") {
        added += 1;
      } else if (item.kind === "modified") {
        modified += 1;
      } else if (item.kind === "removed") {
        removed += 1;
      } else {
        other += 1;
      }
    }
    return { total: classified.length, added, modified, removed, other };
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
            <div className="restore-diff-loading">
              <div className="skeleton skeleton-line" style={{ width: "65%" }} />
              <div className="skeleton skeleton-line" style={{ width: "88%" }} />
              <div className="skeleton skeleton-line" style={{ width: "72%" }} />
            </div>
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

              <div
                className="restore-diff-list"
                role="list"
                aria-label={ui("差分一覧", "Diff list")}
              >
                {filtered.length === 0 ? (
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
                ) : (
                  filtered.map((item, idx) => (
                    <div
                      key={`${item.entry.modifier}:${item.entry.path}:${idx}`}
                      className={`restore-diff-row is-${item.kind}`}
                      role="listitem"
                    >
                      <span className={`restore-diff-pill is-${item.kind}`}>
                        <span className="restore-diff-pill-sym" aria-hidden="true">
                          {item.entry.modifier}
                        </span>
                        <span>{kindLabel(item.kind)}</span>
                      </span>
                      <span className="restore-diff-path" title={item.entry.path}>
                        {item.parts.dir && (
                          <span className="restore-diff-dir">{item.parts.dir}</span>
                        )}
                        <span className="restore-diff-name">{item.parts.name}</span>
                      </span>
                      {typeof item.entry.sizeDiff === "number" && item.entry.sizeDiff !== 0 && (
                        <span
                          className={`restore-diff-size ${
                            item.entry.sizeDiff > 0 ? "is-pos" : "is-neg"
                          }`}
                        >
                          {formatSizeDelta(item.entry.sizeDiff)}
                        </span>
                      )}
                    </div>
                  ))
                )}
              </div>
            </>
          )}

          <div className="row-between restore-diff-footer">
            <div className="row-compact">
              {!loading && counts.total > 0 && (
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
              )}
            </div>
            <DialogClose>{ui("閉じる", "Close")}</DialogClose>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}
