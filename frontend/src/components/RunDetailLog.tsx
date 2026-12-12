import { Button } from "@ui-sdk/solid/button";
import { Tabs, TabsList, TabsPanel, TabsTab } from "@ui-sdk/solid/tabs";
import { For, Show, createEffect, createMemo, createSignal, onCleanup } from "solid-js";

import {
  estimateLogTextWidth,
  formatLogEntryTextLines,
  formatLogTime,
  parseDetailLog,
} from "../lib/detailLog";
import type { LogLevel, ParsedLogEntry } from "../lib/detailLog";
import { tLang } from "../lib/i18n";
import type { Language } from "../types/kura";
import { CheckIcon, ChevronIcon, CopyIcon } from "./Icons";
import { VirtualList } from "./VirtualList";

export interface RunDetailLogProps {
  runId: string;
  detail: string;
  lang: Language;
  variant?: "default" | "compact";
}

type LogViewTab = "text" | "table" | "raw";

function levelBadgeClass(level: LogLevel): string {
  switch (level) {
    case "error": {
      return "badge err history-detail-log-badge";
    }
    case "warn": {
      return "badge warn history-detail-log-badge";
    }
    case "info": {
      return "badge running history-detail-log-badge";
    }
    case "debug": {
      return "badge mono history-detail-log-badge";
    }
    default: {
      return "badge history-detail-log-badge";
    }
  }
}

function writeToClipboard(text: string, onSuccess: () => void): void {
  let clipboard: Clipboard | undefined;
  try {
    clipboard = navigator.clipboard;
  } catch {
    return;
  }
  if (!clipboard?.writeText) {
    return;
  }
  try {
    void clipboard
      .writeText(text)
      .then(() => {
        onSuccess();
      })
      .catch(() => undefined);
  } catch {
    return;
  }
}

/** Tabbed and virtualized viewer for run detail logs (plain text, structured table, and raw JSONL). */
export function RunDetailLog(props: RunDetailLogProps) {
  const t = (key: string, params?: Record<string, string | number>) =>
    tLang(props.lang, key, params);

  const isCompact = () => props.variant === "compact";
  const numberFormatter = createMemo(() => new Intl.NumberFormat(props.lang));
  const formatCount = (value: number) => numberFormatter().format(value);

  const currentRunId = createMemo(() => props.runId);
  const currentDetail = createMemo(() => props.detail);
  const parsed = createMemo(() => parseDetailLog(currentDetail()));
  const textLines = createMemo(() => {
    const entries = parsed().entries;
    const lines: Array<{
      entry: ParsedLogEntry;
      text: string;
      subIndex: number;
      showLineNumber: boolean;
    }> = [];
    let maxWidth = 0;
    for (const entry of entries) {
      const formattedLines = formatLogEntryTextLines(entry);
      for (let subIndex = 0; subIndex < formattedLines.length; subIndex += 1) {
        const text = formattedLines[subIndex] ?? "";
        const width = estimateLogTextWidth(text);
        if (width > maxWidth) {
          maxWidth = width;
        }
        lines.push({
          entry,
          text,
          subIndex,
          showLineNumber: subIndex === 0,
        });
      }
    }
    return { lines, maxWidth };
  });

  const [activeTab, setActiveTab] = createSignal<LogViewTab>("text");
  const [allExpanded, setAllExpanded] = createSignal(false);
  const [toggledIndices, setToggledIndices] = createSignal<ReadonlySet<number>>(new Set());
  const [copiedAll, setCopiedAll] = createSignal(false);
  const [copiedLineIndex, setCopiedLineIndex] = createSignal<number | null>(null);
  const [copyAnnouncement, setCopyAnnouncement] = createSignal("");

  let copyAllTimer: number | null = null;
  let copyLineTimer: number | null = null;
  let copyAllGen = 0;
  let copyLineGen = 0;
  let disposed = false;
  let rootEl: HTMLDivElement | undefined;
  let hasRunId = false;
  let lastRunId: string | undefined;

  const clearCopyTimers = () => {
    if (copyAllTimer !== null) {
      window.clearTimeout(copyAllTimer);
      copyAllTimer = null;
    }
    if (copyLineTimer !== null) {
      window.clearTimeout(copyLineTimer);
      copyLineTimer = null;
    }
  };

  onCleanup(() => {
    disposed = true;
    copyAllGen += 1;
    copyLineGen += 1;
    clearCopyTimers();
    rootEl?.removeEventListener("keydown", handleKeyDown);
  });

  createEffect(
    () => currentRunId(),
    (nextRunId) => {
      if (!hasRunId) {
        hasRunId = true;
        lastRunId = nextRunId;
        return;
      }
      if (nextRunId === lastRunId) {
        return;
      }
      lastRunId = nextRunId;
      copyAllGen += 1;
      copyLineGen += 1;
      clearCopyTimers();
      setAllExpanded(false);
      setToggledIndices(new Set<number>());
      setCopiedAll(false);
      setCopiedLineIndex(null);
      setCopyAnnouncement("");
    },
  );

  const isRowExpanded = (index: number): boolean =>
    allExpanded() ? !toggledIndices().has(index) : toggledIndices().has(index);

  const expandedCount = createMemo(() => {
    const total = parsed().entries.length;
    if (total === 0) {
      return 0;
    }
    const overrides = toggledIndices().size;
    return allExpanded() ? Math.max(0, total - overrides) : Math.min(total, overrides);
  });

  const isAllExpanded = createMemo(
    () => parsed().entries.length > 0 && expandedCount() === parsed().entries.length,
  );

  const hasAnyExpanded = createMemo(() => expandedCount() > 0);

  const gutterDigits = createMemo(() => Math.max(4, String(parsed().entries.length).length));
  const textContentMinWidth = createMemo(
    () => `${Math.min(400, Math.max(40, textLines().maxWidth + 10))}ch`,
  );
  const rawContentMinWidth = createMemo(
    () => `${Math.min(400, Math.max(40, parsed().maxLineLength + 10))}ch`,
  );

  const estimateTableRowHeight = (entry: ParsedLogEntry, index: number): number => {
    const base = isCompact() ? 22 : 24;
    if (!isRowExpanded(index)) {
      return base;
    }
    const charsPerLine = isCompact() ? 42 : 76;
    const msgLines = Math.max(1, Math.ceil(entry.msg.length / charsPerLine));
    const fieldsHeight = entry.extraFields.length > 0 ? 28 + entry.extraFields.length * 19 : 0;
    return base + 44 + msgLines * 18 + fieldsHeight;
  };

  const compactTableViewportHeight = createMemo(() => {
    const cap = hasAnyExpanded() ? 240 : 180;
    const estimatedTotal = parsed().entries.reduce(
      (sum, entry) => sum + estimateTableRowHeight(entry, entry.index),
      24,
    );
    return Math.min(cap, Math.max(62, estimatedTotal));
  });
  const compactTextViewportHeight = createMemo(() =>
    Math.min(180, Math.max(72, textLines().lines.length * 20 + 16)),
  );
  const compactRawViewportHeight = createMemo(() =>
    Math.min(180, Math.max(72, parsed().entries.length * 20 + 16)),
  );

  const levelLabel = (level: LogLevel): string => t(`diagnostics.detail.log_level_${level}`);

  const toggleAllLabel = () =>
    isAllExpanded()
      ? t("diagnostics.detail.log_collapse_all")
      : t("diagnostics.detail.log_expand_all");

  const copyAllLabel = () =>
    copiedAll()
      ? t("common.copied")
      : isCompact()
        ? t("common.copy")
        : t("diagnostics.detail.copy_log");

  const handleCopyAll = () => {
    const gen = ++copyAllGen;
    const payload =
      activeTab() === "text"
        ? textLines()
            .lines.map((line) => line.text)
            .join("\n")
        : currentDetail();
    writeToClipboard(payload, () => {
      if (disposed || gen !== copyAllGen) {
        return;
      }
      setCopiedAll(true);
      setCopyAnnouncement(t("common.copied_done"));
      if (copyAllTimer !== null) {
        window.clearTimeout(copyAllTimer);
      }
      copyAllTimer = window.setTimeout(() => {
        copyAllTimer = null;
        if (disposed || gen !== copyAllGen) {
          return;
        }
        setCopiedAll(false);
        setCopyAnnouncement("");
      }, 2000);
    });
  };

  const handleCopyLine = (entry: ParsedLogEntry) => {
    const gen = ++copyLineGen;
    writeToClipboard(entry.raw, () => {
      if (disposed || gen !== copyLineGen) {
        return;
      }
      setCopiedLineIndex(entry.index);
      setCopyAnnouncement(`${t("common.copied_done")} (#${formatCount(entry.lineNumber)})`);
      if (copyLineTimer !== null) {
        window.clearTimeout(copyLineTimer);
      }
      copyLineTimer = window.setTimeout(() => {
        copyLineTimer = null;
        if (disposed || gen !== copyLineGen) {
          return;
        }
        setCopiedLineIndex(null);
        setCopyAnnouncement("");
      }, 2000);
    });
  };

  const toggleRow = (index: number) => {
    setToggledIndices((prev) => {
      const next = new Set(prev);
      if (next.has(index)) {
        next.delete(index);
      } else {
        next.add(index);
      }
      return next;
    });
  };

  const toggleAllRows = () => {
    setAllExpanded(!isAllExpanded());
    setToggledIndices(new Set<number>());
  };

  const handleKeyDown = (e: KeyboardEvent) => {
    if (e.key === "Escape" && hasAnyExpanded()) {
      e.preventDefault();
      e.stopPropagation();
      setAllExpanded(false);
      setToggledIndices(new Set<number>());
    }
  };

  return (
    <div
      class={isCompact() ? "history-detail-log history-detail-log-compact" : "history-detail-log"}
      data-variant={props.variant ?? "default"}
      ref={(el) => {
        rootEl?.removeEventListener("keydown", handleKeyDown);
        rootEl = el;
        el.addEventListener("keydown", handleKeyDown);
      }}
    >
      <Tabs
        value={activeTab()}
        onValueChange={(next) => {
          if (next === "text" || next === "table" || next === "raw") {
            setActiveTab(next);
          }
        }}
        class="history-detail-log-tabs-root"
      >
        <span class="sr-only" role="status" aria-live="polite" data-testid="detail-log-copy-status">
          {copyAnnouncement()}
        </span>
        <div class="history-detail-log-toolbar">
          <TabsList
            class="history-detail-log-tabs"
            aria-label={t("diagnostics.detail.log_view_label")}
          >
            <TabsTab value="text">{t("diagnostics.detail.log_tab_text")}</TabsTab>
            <TabsTab value="table">{t("diagnostics.detail.log_tab_table")}</TabsTab>
            <TabsTab value="raw">{t("diagnostics.detail.log_tab_raw")}</TabsTab>
          </TabsList>
          <div class="history-detail-log-actions">
            <span class="history-detail-log-count" data-testid="detail-log-count">
              {t("diagnostics.detail.log_lines_count", {
                count: formatCount(parsed().entries.length),
              })}
            </span>
            <Button type="button" class="notif-detail-copy" onClick={handleCopyAll}>
              <Show when={copiedAll()} fallback={<CopyIcon size={12} />}>
                <CheckIcon size={12} />
              </Show>
              <span>{copyAllLabel()}</span>
            </Button>
          </div>
        </div>

        <TabsPanel value="text" class="history-detail-log-panel">
          <div
            class="history-detail-log-viewport"
            data-testid="detail-log-text-viewport"
            style={{ "--log-gutter-width": `calc(${gutterDigits()}ch + 18px)` }}
          >
            <VirtualList
              items={textLines().lines}
              itemHeight={isCompact() ? 20 : 22}
              viewportHeight={isCompact() ? compactTextViewportHeight() : 260}
              overscan={8}
              fillHeight={!isCompact()}
              horizontalScroll
              contentMinWidth={textContentMinWidth()}
              class="history-detail-log-raw-list history-detail-log-text-list"
              itemClass="history-detail-log-raw-item"
              resetScrollKey={currentRunId()}
              ariaLabel={t("diagnostics.detail.log_text_label")}
              getKey={(item) => `${currentRunId()}:x:${item.entry.index}:${item.subIndex}`}
              renderItem={(item) => (
                <div
                  class="history-detail-log-raw-row"
                  data-level={item.entry.level}
                  data-continuation={!item.showLineNumber || undefined}
                >
                  <span class="history-detail-log-gutter" aria-hidden="true">
                    {item.showLineNumber ? item.entry.lineNumber : ""}
                  </span>
                  <span class="history-detail-log-raw-text">{item.text}</span>
                </div>
              )}
            />
          </div>
        </TabsPanel>

        <TabsPanel value="table" class="history-detail-log-panel">
          <div class="history-detail-log-viewport">
            <VirtualList
              items={parsed().entries}
              itemHeight={isCompact() ? 22 : 24}
              viewportHeight={isCompact() ? compactTableViewportHeight() : 260}
              overscan={6}
              fillHeight={!isCompact()}
              variableHeight
              estimateItemHeight={estimateTableRowHeight}
              measureKey={(entry) =>
                `${currentRunId()}:t:${entry.index}:${isRowExpanded(entry.index) ? 1 : 0}`
              }
              class="history-detail-log-table-list"
              itemClass="history-detail-log-table-item"
              resetScrollKey={currentRunId()}
              ariaLabel={t("diagnostics.detail.log_table_label")}
              getKey={(entry) => `${currentRunId()}:t:${entry.index}`}
              stickyHeader={
                <div class="history-detail-log-header" role="presentation">
                  <Show when={!isCompact()}>
                    <span>{t("diagnostics.detail.log_col_time")}</span>
                  </Show>
                  <span>{t("diagnostics.detail.log_col_level")}</span>
                  <Show when={!isCompact()}>
                    <span>{t("diagnostics.detail.log_col_source")}</span>
                  </Show>
                  <div class="history-detail-log-col-message">
                    <span>{t("diagnostics.detail.log_col_message")}</span>
                    <Show when={parsed().entries.length > 0}>
                      <button
                        type="button"
                        class="history-detail-log-header-toggle"
                        aria-label={toggleAllLabel()}
                        title={toggleAllLabel()}
                        aria-expanded={isAllExpanded() ? "true" : "false"}
                        data-testid="detail-log-toggle-all"
                        onClick={toggleAllRows}
                      >
                        <ChevronIcon size={11} />
                      </button>
                    </Show>
                  </div>
                  <span class="history-detail-log-col-actions">
                    {t("diagnostics.detail.log_col_actions")}
                  </span>
                </div>
              }
              renderItem={(entry) => {
                const isExpanded = () => isRowExpanded(entry.index);
                const isCopied = () => copiedLineIndex() === entry.index;
                const formattedTime = formatLogTime(entry.time);
                const detailId = `detail-log-row-${currentRunId()}-${entry.index}`;
                const copyLineLabel = () =>
                  isCopied()
                    ? `${t("common.copied")} (#${formatCount(entry.lineNumber)})`
                    : `${t("diagnostics.detail.log_copy_line")} (#${formatCount(entry.lineNumber)})`;

                return (
                  <div
                    class="history-detail-log-row-group"
                    data-level={entry.level}
                    data-expanded={isExpanded() || undefined}
                  >
                    <div class="history-detail-log-row">
                      <button
                        type="button"
                        class="history-detail-log-row-main"
                        aria-expanded={isExpanded() ? "true" : "false"}
                        aria-controls={isExpanded() ? detailId : undefined}
                        onClick={() => toggleRow(entry.index)}
                      >
                        <Show when={!isCompact()}>
                          <span
                            class="history-detail-log-cell-time mono truncate-text"
                            title={entry.time ?? ""}
                          >
                            {formattedTime || "—"}
                          </span>
                        </Show>
                        <span class="history-detail-log-cell-level">
                          <span class={levelBadgeClass(entry.level)}>
                            {levelLabel(entry.level)}
                          </span>
                        </span>
                        <Show when={!isCompact()}>
                          <span
                            class="history-detail-log-cell-source mono truncate-text"
                            title={entry.source ?? ""}
                          >
                            {entry.source || "—"}
                          </span>
                        </Show>
                        <span class="history-detail-log-cell-msg">
                          <span class="truncate-text" title={entry.msg}>
                            {entry.msg}
                          </span>
                          <Show when={entry.extraFields.length > 0}>
                            <span class="history-detail-log-extra-pill">
                              +{entry.extraFields.length}
                            </span>
                          </Show>
                          <span class="history-detail-log-expand-icon" aria-hidden="true">
                            <ChevronIcon size={11} />
                          </span>
                        </span>
                      </button>
                      <div class="history-detail-log-row-actions">
                        <button
                          type="button"
                          class="history-detail-log-icon-btn"
                          aria-label={copyLineLabel()}
                          title={copyLineLabel()}
                          onClick={() => handleCopyLine(entry)}
                        >
                          <Show when={isCopied()} fallback={<CopyIcon size={11} />}>
                            <CheckIcon size={11} />
                          </Show>
                        </button>
                      </div>
                    </div>

                    <Show when={isExpanded()}>
                      <div
                        id={detailId}
                        class="history-detail-log-inline-detail"
                        role="region"
                        aria-label={t("diagnostics.detail.log_inspector_title", {
                          line: entry.lineNumber,
                        })}
                        data-testid={`detail-log-row-detail-${entry.index}`}
                      >
                        <div class="history-detail-log-inline-meta">
                          <span class="history-detail-log-inspector-line mono">
                            #{entry.lineNumber}
                          </span>
                          <span class={levelBadgeClass(entry.level)}>
                            {levelLabel(entry.level)}
                          </span>
                          <Show when={entry.source}>
                            {(src) => <span class="badge mono">{src()}</span>}
                          </Show>
                          <Show when={entry.time}>
                            {(ts) => (
                              <span class="history-detail-log-inspector-time mono">{ts()}</span>
                            )}
                          </Show>
                        </div>
                        <div class="history-detail-log-inspector-msg">{entry.msg}</div>
                        <Show when={entry.extraFields.length > 0}>
                          <div class="history-detail-log-inspector-fields-wrap">
                            <div class="history-detail-log-inspector-fields-label">
                              {t("diagnostics.detail.log_inspector_fields")}
                            </div>
                            <dl class="history-detail-log-inspector-fields">
                              <For each={entry.extraFields}>
                                {([key, value]) => (
                                  <>
                                    <dt class="mono">{key}</dt>
                                    <dd class="mono">{value}</dd>
                                  </>
                                )}
                              </For>
                            </dl>
                          </div>
                        </Show>
                      </div>
                    </Show>
                  </div>
                );
              }}
            />
          </div>
        </TabsPanel>

        <TabsPanel value="raw" class="history-detail-log-panel">
          <div
            class="history-detail-log-viewport"
            data-testid="detail-log-raw-viewport"
            style={{ "--log-gutter-width": `calc(${gutterDigits()}ch + 18px)` }}
          >
            <VirtualList
              items={parsed().entries}
              itemHeight={isCompact() ? 20 : 22}
              viewportHeight={isCompact() ? compactRawViewportHeight() : 260}
              overscan={8}
              fillHeight={!isCompact()}
              horizontalScroll
              contentMinWidth={rawContentMinWidth()}
              class="history-detail-log-raw-list"
              itemClass="history-detail-log-raw-item"
              resetScrollKey={currentRunId()}
              ariaLabel={t("diagnostics.detail.log_raw_label")}
              getKey={(entry) => `${currentRunId()}:r:${entry.index}`}
              renderItem={(entry) => (
                <div class="history-detail-log-raw-row">
                  <span class="history-detail-log-gutter" aria-hidden="true">
                    {entry.lineNumber}
                  </span>
                  <span class="history-detail-log-raw-text">{entry.raw}</span>
                </div>
              )}
            />
          </div>
        </TabsPanel>
      </Tabs>
    </div>
  );
}
