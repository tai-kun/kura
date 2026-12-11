import { Button } from "@ui-sdk/solid/button";
import { Tabs, TabsList, TabsPanel, TabsTab } from "@ui-sdk/solid/tabs";
import { For, Show, createEffect, createMemo, createSignal, onCleanup } from "solid-js";

import { formatLogTime, parseDetailLog } from "../lib/detailLog";
import type { LogLevel, ParsedLogEntry } from "../lib/detailLog";
import { tLang } from "../lib/i18n";
import type { Language } from "../types/kura";
import { CheckIcon, ChevronIcon, CopyIcon, XIcon } from "./Icons";
import { VirtualList } from "./VirtualList";

export interface RunDetailLogProps {
  runId: string;
  detail: string;
  lang: Language;
}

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

/** Tabbed and virtualized viewer for run detail logs (structured table + raw JSONL). */
export function RunDetailLog(props: RunDetailLogProps) {
  const t = (key: string, params?: Record<string, string | number>) =>
    tLang(props.lang, key, params);

  const parsed = createMemo(() => parseDetailLog(props.detail));
  const [selectedIndex, setSelectedIndex] = createSignal<number | null>(null);
  const [copiedAll, setCopiedAll] = createSignal(false);
  const [copiedLineIndex, setCopiedLineIndex] = createSignal<number | null>(null);

  let copyAllTimer: number | null = null;
  let copyLineTimer: number | null = null;

  onCleanup(() => {
    if (copyAllTimer !== null) {
      window.clearTimeout(copyAllTimer);
      copyAllTimer = null;
    }
    if (copyLineTimer !== null) {
      window.clearTimeout(copyLineTimer);
      copyLineTimer = null;
    }
  });

  createEffect(
    () => props.runId,
    () => {
      setSelectedIndex(null);
      setCopiedLineIndex(null);
    },
  );

  const selectedEntry = createMemo<ParsedLogEntry | null>(() => {
    const idx = selectedIndex();
    if (idx === null) {
      return null;
    }
    return parsed().entries[idx] ?? null;
  });

  const rawContentMinWidth = createMemo(() => `${Math.max(40, parsed().maxLineLength + 10)}ch`);

  const levelLabel = (level: LogLevel): string => t(`diagnostics.detail.log_level_${level}`);

  const handleCopyAll = () => {
    if (!navigator.clipboard?.writeText) {
      return;
    }
    void navigator.clipboard
      .writeText(props.detail)
      .then(() => {
        setCopiedAll(true);
        if (copyAllTimer !== null) {
          window.clearTimeout(copyAllTimer);
        }
        copyAllTimer = window.setTimeout(() => {
          copyAllTimer = null;
          setCopiedAll(false);
        }, 2000);
      })
      .catch(() => undefined);
  };

  const handleCopyLine = (entry: ParsedLogEntry) => {
    if (!navigator.clipboard?.writeText) {
      return;
    }
    void navigator.clipboard
      .writeText(entry.raw)
      .then(() => {
        setCopiedLineIndex(entry.index);
        if (copyLineTimer !== null) {
          window.clearTimeout(copyLineTimer);
        }
        copyLineTimer = window.setTimeout(() => {
          copyLineTimer = null;
          setCopiedLineIndex(null);
        }, 2000);
      })
      .catch(() => undefined);
  };

  const toggleSelectRow = (index: number) => {
    setSelectedIndex((prev) => (prev === index ? null : index));
  };

  return (
    <Tabs defaultValue="table" class="history-detail-log">
      <div class="history-detail-log-toolbar">
        <TabsList
          class="history-detail-log-tabs"
          aria-label={t("diagnostics.detail.log_view_label")}
        >
          <TabsTab value="table">{t("diagnostics.detail.log_tab_table")}</TabsTab>
          <TabsTab value="raw">{t("diagnostics.detail.log_tab_raw")}</TabsTab>
        </TabsList>
        <div class="history-detail-log-actions">
          <span class="history-detail-log-count" data-testid="detail-log-count">
            {t("diagnostics.detail.log_lines_count", { count: parsed().entries.length })}
          </span>
          <Button
            type="button"
            class="notif-detail-copy"
            aria-label={t("diagnostics.detail.copy_log")}
            onClick={handleCopyAll}
          >
            <Show when={copiedAll()} fallback={<CopyIcon size={12} />}>
              <CheckIcon size={12} />
            </Show>
            <span>{copiedAll() ? t("common.copied") : t("diagnostics.detail.copy_log")}</span>
          </Button>
        </div>
      </div>

      <TabsPanel value="table" class="history-detail-log-panel">
        <div class="history-detail-log-viewport">
          <VirtualList
            items={parsed().entries}
            itemHeight={32}
            viewportHeight={260}
            overscan={6}
            fillHeight
            class="history-detail-log-table-list"
            itemClass="history-detail-log-table-item"
            resetScrollKey={props.runId}
            ariaLabel={t("diagnostics.detail.log_table_label")}
            getKey={(entry) => `${props.runId}:t:${entry.index}`}
            stickyHeader={
              <div class="history-detail-log-header" role="presentation">
                <span>{t("diagnostics.detail.log_col_time")}</span>
                <span>{t("diagnostics.detail.log_col_level")}</span>
                <span>{t("diagnostics.detail.log_col_source")}</span>
                <span>{t("diagnostics.detail.log_col_message")}</span>
                <span class="history-detail-log-col-actions">
                  {t("diagnostics.detail.log_col_actions")}
                </span>
              </div>
            }
            renderItem={(entry) => {
              const isSelected = () => selectedIndex() === entry.index;
              const isCopied = () => copiedLineIndex() === entry.index;
              const formattedTime = formatLogTime(entry.time);

              return (
                <div
                  class="history-detail-log-row"
                  data-level={entry.level}
                  data-selected={isSelected() || undefined}
                >
                  <button
                    type="button"
                    class="history-detail-log-row-main"
                    aria-expanded={isSelected() ? "true" : "false"}
                    onClick={() => toggleSelectRow(entry.index)}
                  >
                    <span
                      class="history-detail-log-cell-time mono truncate-text"
                      title={entry.time ?? ""}
                    >
                      {formattedTime || "—"}
                    </span>
                    <span class="history-detail-log-cell-level">
                      <span class={levelBadgeClass(entry.level)}>{levelLabel(entry.level)}</span>
                    </span>
                    <span
                      class="history-detail-log-cell-source mono truncate-text"
                      title={entry.source ?? ""}
                    >
                      {entry.source || "—"}
                    </span>
                    <span class="history-detail-log-cell-msg">
                      <span class="truncate-text" title={entry.msg}>
                        {entry.msg}
                      </span>
                      <Show when={entry.extraFields.length > 0}>
                        <span class="history-detail-log-extra-pill">
                          +{entry.extraFields.length}
                        </span>
                      </Show>
                    </span>
                  </button>
                  <div class="history-detail-log-row-actions">
                    <button
                      type="button"
                      class="history-detail-log-icon-btn"
                      aria-label={t("diagnostics.detail.log_copy_line")}
                      title={t("diagnostics.detail.log_copy_line")}
                      onClick={() => handleCopyLine(entry)}
                    >
                      <Show when={isCopied()} fallback={<CopyIcon size={12} />}>
                        <CheckIcon size={12} />
                      </Show>
                    </button>
                    <button
                      type="button"
                      class="history-detail-log-icon-btn history-detail-log-expand-btn"
                      aria-expanded={isSelected() ? "true" : "false"}
                      aria-label={
                        isSelected()
                          ? t("diagnostics.detail.log_collapse_line")
                          : t("diagnostics.detail.log_inspect_line")
                      }
                      title={
                        isSelected()
                          ? t("diagnostics.detail.log_collapse_line")
                          : t("diagnostics.detail.log_inspect_line")
                      }
                      onClick={() => toggleSelectRow(entry.index)}
                    >
                      <ChevronIcon size={12} />
                    </button>
                  </div>
                </div>
              );
            }}
          />
        </div>

        <Show when={selectedEntry()}>
          {(entry) => {
            const isCopied = () => copiedLineIndex() === entry().index;
            return (
              <div
                class="history-detail-log-inspector"
                role="region"
                aria-label={t("diagnostics.detail.log_inspector_title", {
                  line: entry().lineNumber,
                })}
                data-testid="detail-log-inspector"
              >
                <div class="history-detail-log-inspector-head">
                  <div class="history-detail-log-inspector-meta">
                    <span class="history-detail-log-inspector-line mono">
                      #{entry().lineNumber}
                    </span>
                    <span class={levelBadgeClass(entry().level)}>{levelLabel(entry().level)}</span>
                    <Show when={entry().source}>
                      {(src) => <span class="badge mono">{src()}</span>}
                    </Show>
                    <Show when={entry().time}>
                      {(ts) => <span class="history-detail-log-inspector-time mono">{ts()}</span>}
                    </Show>
                  </div>
                  <div class="history-detail-log-inspector-actions">
                    <Button
                      type="button"
                      class="notif-detail-copy"
                      aria-label={t("diagnostics.detail.log_copy_line")}
                      onClick={() => handleCopyLine(entry())}
                    >
                      <Show when={isCopied()} fallback={<CopyIcon size={12} />}>
                        <CheckIcon size={12} />
                      </Show>
                      <span>
                        {isCopied() ? t("common.copied") : t("diagnostics.detail.log_copy_line")}
                      </span>
                    </Button>
                    <button
                      type="button"
                      class="history-detail-log-icon-btn"
                      aria-label={t("common.close")}
                      title={t("common.close")}
                      onClick={() => setSelectedIndex(null)}
                    >
                      <XIcon size={13} />
                    </button>
                  </div>
                </div>
                <div class="history-detail-log-inspector-msg">{entry().msg}</div>
                <Show when={entry().extraFields.length > 0}>
                  <div class="history-detail-log-inspector-fields-wrap">
                    <div class="history-detail-log-inspector-fields-label">
                      {t("diagnostics.detail.log_inspector_fields")}
                    </div>
                    <dl class="history-detail-log-inspector-fields">
                      <For each={entry().extraFields}>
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
            );
          }}
        </Show>
      </TabsPanel>

      <TabsPanel value="raw" class="history-detail-log-panel">
        <div class="history-detail-log-viewport">
          <VirtualList
            items={parsed().entries}
            itemHeight={22}
            viewportHeight={260}
            overscan={8}
            fillHeight
            horizontalScroll
            contentMinWidth={rawContentMinWidth()}
            class="history-detail-log-raw-list"
            itemClass="history-detail-log-raw-item"
            resetScrollKey={props.runId}
            ariaLabel={t("diagnostics.detail.log_raw_label")}
            getKey={(entry) => `${props.runId}:r:${entry.index}`}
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
  );
}
