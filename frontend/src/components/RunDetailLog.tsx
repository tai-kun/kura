import { Button } from "@ui-sdk/solid/button";
import { Checkbox, CheckboxIndicator } from "@ui-sdk/solid/checkbox";
import { Popover, PopoverContent, PopoverTrigger } from "@ui-sdk/solid/popover";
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

const ALL_LOG_LEVELS: ReadonlyArray<LogLevel> = ["error", "warn", "info", "debug", "plain"];
const HORIZONTAL_SCROLL_BOTTOM_PADDING = 24;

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

  const [activeTab, setActiveTab] = createSignal<LogViewTab>("text");
  const [selectedLevels, setSelectedLevels] = createSignal<ReadonlySet<LogLevel>>(new Set());
  const [levelPopoverOpen, setLevelPopoverOpen] = createSignal(false);
  const [allExpanded, setAllExpanded] = createSignal(false);
  const [toggledIndices, setToggledIndices] = createSignal<ReadonlySet<number>>(new Set());
  const [copiedAll, setCopiedAll] = createSignal(false);
  const [copiedLineIndex, setCopiedLineIndex] = createSignal<number | null>(null);
  const [copyAnnouncement, setCopyAnnouncement] = createSignal("");

  const levelCounts = createMemo<Record<LogLevel, number>>(() => {
    const counts: Record<LogLevel, number> = {
      error: 0,
      warn: 0,
      info: 0,
      debug: 0,
      plain: 0,
    };
    for (const entry of parsed().entries) {
      counts[entry.level] += 1;
    }
    return counts;
  });

  const visibleFilterLevels = createMemo(() =>
    ALL_LOG_LEVELS.filter((lvl) => lvl !== "plain" || levelCounts().plain > 0),
  );

  const hasLevelFilter = () => selectedLevels().size > 0;

  const filteredEntries = createMemo(() => {
    const selected = selectedLevels();
    if (selected.size === 0) {
      return parsed().entries;
    }
    return parsed().entries.filter((entry) => selected.has(entry.level));
  });

  const textLines = createMemo(() => {
    const entries = filteredEntries();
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

  const filteredRawMaxLineLength = createMemo(() => {
    if (!hasLevelFilter()) {
      return parsed().maxLineLength;
    }
    let maxWidth = 0;
    for (const entry of filteredEntries()) {
      const width = estimateLogTextWidth(entry.raw);
      if (width > maxWidth) {
        maxWidth = width;
      }
    }
    return maxWidth;
  });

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
      setSelectedLevels(new Set<LogLevel>());
      setLevelPopoverOpen(false);
      setAllExpanded(false);
      setToggledIndices(new Set<number>());
      setCopiedAll(false);
      setCopiedLineIndex(null);
      setCopyAnnouncement("");
    },
  );

  const toggleLevel = (level: LogLevel) => {
    setSelectedLevels((prev) => {
      const next = new Set(prev);
      if (next.has(level)) {
        next.delete(level);
      } else {
        next.add(level);
      }
      return next;
    });
  };

  const clearLevelFilter = () => {
    setSelectedLevels(new Set<LogLevel>());
  };

  const isRowExpanded = (index: number): boolean =>
    allExpanded() ? !toggledIndices().has(index) : toggledIndices().has(index);

  const expandedCount = createMemo(() => {
    const entries = filteredEntries();
    if (entries.length === 0) {
      return 0;
    }
    const toggled = toggledIndices();
    let count = 0;
    if (allExpanded()) {
      for (const entry of entries) {
        if (!toggled.has(entry.index)) {
          count += 1;
        }
      }
      return count;
    }
    for (const entry of entries) {
      if (toggled.has(entry.index)) {
        count += 1;
      }
    }
    return count;
  });

  const isAllExpanded = createMemo(
    () => filteredEntries().length > 0 && expandedCount() === filteredEntries().length,
  );

  const hasAnyExpanded = createMemo(() => expandedCount() > 0);

  const gutterDigits = createMemo(() => Math.max(4, String(parsed().entries.length).length));
  const textContentMinWidth = createMemo(
    () => `${Math.min(400, Math.max(40, textLines().maxWidth + 10))}ch`,
  );
  const rawContentMinWidth = createMemo(
    () => `${Math.min(400, Math.max(40, filteredRawMaxLineLength() + 10))}ch`,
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
    const estimatedTotal = filteredEntries().reduce(
      (sum, entry) => sum + estimateTableRowHeight(entry, entry.index),
      32,
    );
    return Math.min(cap, Math.max(62, estimatedTotal));
  });
  const compactTextViewportHeight = createMemo(() =>
    Math.min(
      180,
      Math.max(72, textLines().lines.length * 20 + HORIZONTAL_SCROLL_BOTTOM_PADDING + 12),
    ),
  );
  const compactRawViewportHeight = createMemo(() =>
    Math.min(
      180,
      Math.max(72, filteredEntries().length * 20 + HORIZONTAL_SCROLL_BOTTOM_PADDING + 12),
    ),
  );

  const levelLabel = (level: LogLevel): string => t(`diagnostics.detail.log_level_${level}`);

  const levelFilterPill = createMemo(() => {
    const selected = selectedLevels();
    if (selected.size === 0) {
      return null;
    }
    if (selected.size === 1) {
      const [only] = selected;
      return only ? levelLabel(only) : null;
    }
    return formatCount(selected.size);
  });

  const levelFilterAriaLabel = () => {
    const base = t("diagnostics.detail.log_level_filter_label");
    const selected = [...selectedLevels()];
    if (selected.length === 0) {
      return base;
    }
    return `${base}: ${selected.map((lvl) => levelLabel(lvl)).join(", ")}`;
  };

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
        : hasLevelFilter()
          ? filteredEntries()
              .map((entry) => entry.raw)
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

  const renderFilterEmptyState = () =>
    hasLevelFilter() ? (
      <div class="history-detail-log-empty" data-testid="detail-log-filter-empty">
        <span>{t("diagnostics.detail.log_level_filter_empty")}</span>
        <Button type="button" class="btn-compact" onClick={clearLevelFilter}>
          {t("diagnostics.detail.log_level_filter_clear")}
        </Button>
      </div>
    ) : undefined;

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
            <Popover open={levelPopoverOpen()} onOpenChange={setLevelPopoverOpen}>
              <PopoverTrigger
                class="history-detail-log-level-trigger"
                data-active={hasLevelFilter() || undefined}
                data-testid="detail-log-level-filter"
                aria-label={levelFilterAriaLabel()}
              >
                <span class="history-col-filter-label">
                  {t("diagnostics.detail.log_col_level")}
                </span>
                <Show when={levelFilterPill()}>
                  {(pill) => <span class="history-col-filter-pill">{pill()}</span>}
                </Show>
                <ChevronIcon size={11} class="history-col-filter-chevron" />
              </PopoverTrigger>
              <PopoverContent
                class="history-filter-popover history-detail-log-level-popover"
                side="bottom"
                align="end"
                sideOffset={6}
              >
                <div
                  role="group"
                  aria-label={t("diagnostics.detail.log_level_filter_label")}
                  class="history-detail-log-level-menu"
                >
                  <For each={visibleFilterLevels()}>
                    {(lvl) => {
                      const checked = () => selectedLevels().has(lvl);
                      return (
                        <label
                          class="history-detail-log-level-option"
                          data-selected={checked() || undefined}
                        >
                          <Checkbox checked={checked()} onCheckedChange={() => toggleLevel(lvl)}>
                            <CheckboxIndicator>
                              <CheckIcon size={11} />
                            </CheckboxIndicator>
                          </Checkbox>
                          <span class={levelBadgeClass(lvl)}>{levelLabel(lvl)}</span>
                          <span class="history-detail-log-level-count mono">
                            {formatCount(levelCounts()[lvl])}
                          </span>
                        </label>
                      );
                    }}
                  </For>
                  <Show when={hasLevelFilter()}>
                    <div class="history-detail-log-level-footer">
                      <Button
                        type="button"
                        class="btn-compact history-detail-log-level-clear"
                        onClick={clearLevelFilter}
                      >
                        {t("diagnostics.detail.log_level_filter_clear")}
                      </Button>
                    </div>
                  </Show>
                </div>
              </PopoverContent>
            </Popover>
            <span class="history-detail-log-count" data-testid="detail-log-count">
              {hasLevelFilter()
                ? t("diagnostics.detail.log_lines_filtered_count", {
                    shown: formatCount(filteredEntries().length),
                    total: formatCount(parsed().entries.length),
                  })
                : t("diagnostics.detail.log_lines_count", {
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
              bottomPadding={HORIZONTAL_SCROLL_BOTTOM_PADDING}
              contentMinWidth={textContentMinWidth()}
              class="history-detail-log-raw-list history-detail-log-text-list"
              itemClass="history-detail-log-raw-item"
              resetScrollKey={currentRunId()}
              ariaLabel={t("diagnostics.detail.log_text_label")}
              emptyState={renderFilterEmptyState()}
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
              items={filteredEntries()}
              itemHeight={isCompact() ? 22 : 24}
              viewportHeight={isCompact() ? compactTableViewportHeight() : 260}
              overscan={6}
              fillHeight={!isCompact()}
              variableHeight
              bottomPadding={8}
              estimateItemHeight={estimateTableRowHeight}
              measureKey={(entry) =>
                `${currentRunId()}:t:${entry.index}:${isRowExpanded(entry.index) ? 1 : 0}`
              }
              class="history-detail-log-table-list"
              itemClass="history-detail-log-table-item"
              resetScrollKey={currentRunId()}
              ariaLabel={t("diagnostics.detail.log_table_label")}
              emptyState={renderFilterEmptyState()}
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
                    <Show when={filteredEntries().length > 0}>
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
                const formattedTime = () => formatLogTime(entry.time);
                const detailId = () => `detail-log-row-${currentRunId()}-${entry.index}`;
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
                        aria-controls={isExpanded() ? detailId() : undefined}
                        onClick={() => toggleRow(entry.index)}
                      >
                        <Show when={!isCompact()}>
                          <span
                            class="history-detail-log-cell-time mono truncate-text"
                            title={entry.time ?? ""}
                          >
                            {formattedTime() || "—"}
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
                        id={detailId()}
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
              items={filteredEntries()}
              itemHeight={isCompact() ? 20 : 22}
              viewportHeight={isCompact() ? compactRawViewportHeight() : 260}
              overscan={8}
              fillHeight={!isCompact()}
              horizontalScroll
              bottomPadding={HORIZONTAL_SCROLL_BOTTOM_PADDING}
              contentMinWidth={rawContentMinWidth()}
              class="history-detail-log-raw-list"
              itemClass="history-detail-log-raw-item"
              resetScrollKey={currentRunId()}
              ariaLabel={t("diagnostics.detail.log_raw_label")}
              emptyState={renderFilterEmptyState()}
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
