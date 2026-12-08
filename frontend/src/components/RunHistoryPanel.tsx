import { useCallback, useMemo, useRef, useState } from "react";
import { Button } from "@ui-sdk/react/button";
import { Collapsible, CollapsiblePanel, CollapsibleTrigger } from "@ui-sdk/react/collapsible";
import { Popover, PopoverContent, PopoverTrigger } from "@ui-sdk/react/popover";
import { Resizable, ResizableHandle, ResizablePanel } from "@ui-sdk/react/resizable";

import { formatDateTime } from "../lib/formatters";
import type { NormalizedRunRecord, TranslateFn } from "../state/kuraSelectors";
import type { Language, Profile, RunRecord } from "../types/kura";
import { EmptyState } from "./FormControls";
import { CheckIcon, ChevronIcon, CopyIcon } from "./Icons";
import { VirtualList } from "./VirtualList";

export interface RunHistoryFilterOption {
  value: string;
  label: string;
}

export interface RunHistoryPanelProps {
  runs: ReadonlyArray<NormalizedRunRecord>;
  profiles: ReadonlyArray<Profile>;
  lang: Language;
  t: TranslateFn;
  profileFilter: string;
  opFilter: string;
  statusFilter: string;
  selectedRunId: string | null;
  onProfileFilterChange: (value: string) => void;
  onOpFilterChange: (value: string) => void;
  onStatusFilterChange: (value: string) => void;
  onResetFilters: () => void;
  onSelectRun: (runId: string | null) => void;
  resolveProfileName: (profileId: string) => string;
  resolveTargetLabel: (profileId: string, targetId: string) => string;
  formatRunErrorDetail: (rec: RunRecord) => string | undefined;
  statusLabel: (status: string) => string;
  opLabel: (operation: string) => string;
  formatBytes: (bytes: number) => string;
}

function formatRunFinishedAt(rec: NormalizedRunRecord, lang: Language, t: TranslateFn): string {
  if (rec.finishedAt) {
    return formatDateTime(rec.finishedAt, lang);
  }
  if (rec.effectiveStatus === "running") {
    return t("diagnostics.status.running_ellipsis");
  }
  return "—";
}

function formatRunDuration(
  startedAt: string | undefined,
  finishedAt: string | undefined,
  lang: Language,
): string | null {
  if (!startedAt || !finishedAt) {
    return null;
  }
  const startMs = Date.parse(startedAt);
  const endMs = Date.parse(finishedAt);
  if (Number.isNaN(startMs) || Number.isNaN(endMs) || endMs < startMs) {
    return null;
  }
  const totalSec = Math.round((endMs - startMs) / 1000);
  const hours = Math.floor(totalSec / 3600);
  const minutes = Math.floor((totalSec % 3600) / 60);
  const seconds = totalSec % 60;
  if (lang === "ja") {
    if (hours > 0) {
      return `${hours}時間${minutes}分${seconds}秒`;
    }
    if (minutes > 0) {
      return `${minutes}分${seconds}秒`;
    }
    return `${seconds}秒`;
  }
  if (hours > 0) {
    return `${hours}h ${minutes}m ${seconds}s`;
  }
  if (minutes > 0) {
    return `${minutes}m ${seconds}s`;
  }
  return `${seconds}s`;
}

function statusBadgeClass(effectiveStatus: NormalizedRunRecord["effectiveStatus"]): string {
  switch (effectiveStatus) {
    case "success":
      return "badge ok";
    case "failed":
      return "badge err";
    case "running":
      return "badge running";
    case "canceled":
      return "badge";
    default:
      return "badge warn";
  }
}

function RunDetailLogCollapsible({ detail, lang }: { detail: string; lang: Language }) {
  const isJa = lang === "ja";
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

  const handleCopy = () => {
    if (!navigator.clipboard?.writeText) {
      return;
    }
    void navigator.clipboard
      .writeText(detail)
      .then(() => {
        setCopied(true);
        if (copyTimerRef.current !== null) {
          window.clearTimeout(copyTimerRef.current);
        }
        copyTimerRef.current = window.setTimeout(() => {
          copyTimerRef.current = null;
          setCopied(false);
        }, 2000);
      })
      .catch(() => undefined);
  };

  return (
    <div ref={rootRef} className="notif-detail-wrap">
      <Collapsible defaultOpen className="notif-detail-collapsible">
        <div className="notif-detail-actions">
          <CollapsibleTrigger className="notif-detail-toggle">
            {(state) =>
              state.open
                ? isJa
                  ? "詳細ログを隠す"
                  : "Hide detail log"
                : isJa
                  ? "詳細ログを表示"
                  : "Show detail log"
            }
          </CollapsibleTrigger>
          <Button
            type="button"
            className="notif-detail-copy"
            aria-label={isJa ? "詳細ログをコピー" : "Copy detail log"}
            onClick={handleCopy}
          >
            {copied ? <CheckIcon size={12} /> : <CopyIcon size={12} />}
            <span>{copied ? (isJa ? "コピー済み" : "Copied") : isJa ? "コピー" : "Copy"}</span>
          </Button>
        </div>
        <CollapsiblePanel className="notif-detail-panel">
          <pre className="notif-detail-pre">{detail}</pre>
        </CollapsiblePanel>
      </Collapsible>
    </div>
  );
}

function ColumnFilterHeader({
  label,
  value,
  options,
  align = "start",
  onChange,
}: {
  label: string;
  value: string;
  options: ReadonlyArray<RunHistoryFilterOption>;
  align?: "start" | "center";
  onChange: (value: string) => void;
}) {
  const [open, setOpen] = useState(false);
  const isActive = value.length > 0;
  const activeOption = isActive ? options.find((opt) => opt.value === value) : undefined;

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        className={`history-col-filter-trigger${align === "center" ? " is-centered" : ""}`}
        data-active={isActive || undefined}
        aria-label={activeOption ? `${label}: ${activeOption.label}` : label}
      >
        <span className="history-col-filter-label">{label}</span>
        {activeOption && <span className="history-col-filter-pill">{activeOption.label}</span>}
        <ChevronIcon size={12} className="history-col-filter-chevron" />
      </PopoverTrigger>
      <PopoverContent className="history-filter-popover" side="bottom" align="start" sideOffset={6}>
        <div role="radiogroup" aria-label={label} className="history-filter-menu">
          {options.map((opt) => {
            const checked = value === opt.value;
            return (
              <button
                key={opt.value || "__all__"}
                type="button"
                role="radio"
                aria-checked={checked}
                className="history-filter-option"
                data-selected={checked || undefined}
                onClick={() => {
                  onChange(opt.value);
                  setOpen(false);
                }}
              >
                <span className="truncate-text">{opt.label}</span>
                {checked && <CheckIcon size={13} className="history-filter-check" />}
              </button>
            );
          })}
        </div>
      </PopoverContent>
    </Popover>
  );
}

/** Full-height run history table with sticky filterable column headers and a vertically resizable detail pane. */
export function RunHistoryPanel({
  runs,
  profiles,
  lang,
  t,
  profileFilter,
  opFilter,
  statusFilter,
  selectedRunId,
  onProfileFilterChange,
  onOpFilterChange,
  onStatusFilterChange,
  onResetFilters,
  onSelectRun,
  resolveProfileName,
  resolveTargetLabel,
  formatRunErrorDetail,
  statusLabel,
  opLabel,
  formatBytes,
}: RunHistoryPanelProps) {
  const isJa = lang === "ja";
  const hasActiveFilter = Boolean(profileFilter || opFilter || statusFilter);

  const profileOptions = useMemo<Array<RunHistoryFilterOption>>(() => {
    const seen = new Set<string>();
    const opts: Array<RunHistoryFilterOption> = [{ value: "", label: t("diagnostics.filter.all") }];
    for (const prof of profiles) {
      if (!seen.has(prof.id)) {
        seen.add(prof.id);
        opts.push({ value: prof.id, label: prof.name || prof.id });
      }
    }
    for (const run of runs) {
      if (!seen.has(run.profileId)) {
        seen.add(run.profileId);
        opts.push({ value: run.profileId, label: resolveProfileName(run.profileId) });
      }
    }
    return opts;
  }, [profiles, runs, resolveProfileName, t]);

  const opOptions = useMemo<Array<RunHistoryFilterOption>>(
    () => [
      { value: "", label: t("diagnostics.filter.all") },
      { value: "backup", label: opLabel("backup") },
      { value: "prune", label: opLabel("prune") },
      { value: "check", label: opLabel("check") },
      { value: "restore", label: opLabel("restore") },
    ],
    [opLabel, t],
  );

  const statusOptions = useMemo<Array<RunHistoryFilterOption>>(
    () => [
      { value: "", label: t("diagnostics.filter.all") },
      { value: "success", label: statusLabel("success") },
      { value: "warning", label: statusLabel("warning") },
      { value: "failed", label: statusLabel("failed") },
      { value: "skipped", label: statusLabel("skipped") },
      { value: "canceled", label: statusLabel("canceled") },
      { value: "running", label: statusLabel("running") },
      { value: "stale_running", label: t("dashboard.status.interrupted") },
    ],
    [statusLabel, t],
  );

  const filteredRuns = useMemo(
    () =>
      runs.filter(
        (r) =>
          (!profileFilter || r.profileId === profileFilter) &&
          (!opFilter || r.operation === opFilter) &&
          (!statusFilter || r.effectiveStatus === statusFilter),
      ),
    [runs, profileFilter, opFilter, statusFilter],
  );

  const selectedRun = selectedRunId
    ? (filteredRuns.find((r) => r.id === selectedRunId) ?? null)
    : null;

  const selectedDuration = selectedRun
    ? formatRunDuration(selectedRun.startedAt, selectedRun.finishedAt, lang)
    : null;

  const stickyHeader = (
    <div className="history-grid history-header-row" role="presentation">
      <span className="history-col-label">{t("diagnostics.col.started_at")}</span>
      <span className="history-col-label">{t("diagnostics.col.finished_at")}</span>
      <ColumnFilterHeader
        label={t("diagnostics.col.target")}
        value={profileFilter}
        options={profileOptions}
        onChange={onProfileFilterChange}
      />
      <ColumnFilterHeader
        label={t("diagnostics.col.operation")}
        value={opFilter}
        options={opOptions}
        onChange={onOpFilterChange}
      />
      <ColumnFilterHeader
        label={t("diagnostics.col.status")}
        value={statusFilter}
        options={statusOptions}
        align="center"
        onChange={onStatusFilterChange}
      />
      <span className="history-col-label history-col-numeric">{t("diagnostics.col.skipped")}</span>
    </div>
  );

  return (
    <div className="card history-card">
      <div className="history-header">
        <div className="row-compact">
          <h3 style={{ margin: 0 }}>{t("diagnostics.history")}</h3>
          <span className="badge" data-testid="history-count">
            {t("diagnostics.filter.count", { shown: filteredRuns.length, total: runs.length })}
          </span>
        </div>
        {hasActiveFilter && (
          <Button className="btn-compact" onClick={onResetFilters}>
            {t("diagnostics.filter.reset")}
          </Button>
        )}
      </div>

      <Resizable orientation="vertical" className="history-resizable">
        <ResizablePanel
          id="history-list"
          defaultSize={60}
          minSize={25}
          className="history-list-pane"
        >
          <VirtualList
            items={filteredRuns}
            itemHeight={40}
            viewportHeight={320}
            fillHeight
            stickyHeader={stickyHeader}
            emptyState={
              <EmptyState
                title={hasActiveFilter ? t("diagnostics.filter.empty") : t("diagnostics.history")}
                description={hasActiveFilter ? undefined : t("dashboard.never")}
              >
                {hasActiveFilter && (
                  <Button className="btn-compact" onClick={onResetFilters}>
                    {t("diagnostics.filter.reset")}
                  </Button>
                )}
              </EmptyState>
            }
            ariaLabel={t("diagnostics.history")}
            getKey={(r) => r.id}
            renderItem={(r) => {
              const profName = resolveProfileName(r.profileId);
              const tgtLabel = resolveTargetLabel(r.profileId, r.targetId);
              const startedText = formatDateTime(r.startedAt, lang);
              const finishedText = formatRunFinishedAt(r, lang, t);
              const targetText = `${profName} / ${tgtLabel}`;
              const operationText = opLabel(r.operation);
              const resultText =
                r.effectiveStatus === "stale_running"
                  ? t("dashboard.status.interrupted")
                  : statusLabel(r.effectiveStatus);
              const isSelected = selectedRunId === r.id;

              return (
                <button
                  type="button"
                  className="history-grid history-row history-row-btn"
                  aria-expanded={isSelected}
                  data-selected={isSelected || undefined}
                  onClick={() => onSelectRun(isSelected ? null : r.id)}
                >
                  <span className="truncate-text" title={startedText}>
                    {startedText}
                  </span>
                  <span className="truncate-text" title={finishedText}>
                    {finishedText}
                  </span>
                  <span className="truncate-text" title={targetText}>
                    {targetText}
                  </span>
                  <span className="truncate-text" title={operationText}>
                    {operationText}
                  </span>
                  <span className={statusBadgeClass(r.effectiveStatus)}>{resultText}</span>
                  <span className="history-col-numeric">{r.skippedCount}</span>
                </button>
              );
            }}
          />
        </ResizablePanel>

        <ResizableHandle
          className="history-resize-handle"
          aria-label={t("diagnostics.detail.resize_label")}
        >
          <div className="history-resize-grip" aria-hidden="true" />
        </ResizableHandle>

        <ResizablePanel
          id="history-detail"
          defaultSize={40}
          minSize={18}
          className="history-detail-pane"
        >
          {selectedRun ? (
            <div className="history-detail-scroll">
              <div className="row-between history-detail-head">
                <div className="row-compact" style={{ minWidth: 0 }}>
                  <strong className="truncate-text">
                    {resolveProfileName(selectedRun.profileId)} /{" "}
                    {resolveTargetLabel(selectedRun.profileId, selectedRun.targetId)}
                  </strong>
                  <span className={statusBadgeClass(selectedRun.effectiveStatus)}>
                    {selectedRun.effectiveStatus === "stale_running"
                      ? t("dashboard.status.interrupted")
                      : statusLabel(selectedRun.effectiveStatus)}
                  </span>
                </div>
                <Button className="btn-compact" onClick={() => onSelectRun(null)}>
                  {isJa ? "閉じる" : "Close"}
                </Button>
              </div>
              <dl className="detail-grid" style={{ marginTop: 0 }}>
                <dt>{t("diagnostics.col.started_at")}</dt>
                <dd>{formatDateTime(selectedRun.startedAt, lang)}</dd>
                <dt>{t("diagnostics.col.finished_at")}</dt>
                <dd>{formatRunFinishedAt(selectedRun, lang, t)}</dd>
                {selectedDuration && (
                  <>
                    <dt>{t("diagnostics.detail.duration")}</dt>
                    <dd>{selectedDuration}</dd>
                  </>
                )}
                <dt>{t("diagnostics.col.operation")}</dt>
                <dd>{opLabel(selectedRun.operation)}</dd>
                <dt>{isJa ? "ファイル内訳" : "Files"}</dt>
                <dd>
                  {isJa
                    ? `新規 ${selectedRun.filesNew} / 変更 ${selectedRun.filesChanged} / 未変更 ${selectedRun.filesUnmodified}`
                    : `new ${selectedRun.filesNew} / changed ${selectedRun.filesChanged} / unmodified ${selectedRun.filesUnmodified}`}
                </dd>
                <dt>{isJa ? "データ量" : "Bytes"}</dt>
                <dd>
                  {isJa
                    ? `増分 ${formatBytes(selectedRun.bytesAdded)} / 合計 ${formatBytes(selectedRun.bytesProcessed)}`
                    : `added ${formatBytes(selectedRun.bytesAdded)} / processed ${formatBytes(selectedRun.bytesProcessed)}`}
                </dd>
                {selectedRun.errorCode && (
                  <>
                    <dt>{isJa ? "エラー内容" : "Error summary"}</dt>
                    <dd>{formatRunErrorDetail(selectedRun)}</dd>
                    <dt>{isJa ? "エラーコード" : "Error code"}</dt>
                    <dd>{selectedRun.errorCode}</dd>
                  </>
                )}
              </dl>
              {selectedRun.detailLog && (
                <RunDetailLogCollapsible detail={selectedRun.detailLog} lang={lang} />
              )}
            </div>
          ) : (
            <div className="history-detail-empty" data-testid="history-detail-empty">
              <span>{t("diagnostics.detail.empty")}</span>
            </div>
          )}
        </ResizablePanel>
      </Resizable>
    </div>
  );
}
