import { useCallback, useMemo, useRef, useState } from "react";
import { Button } from "@ui-sdk/react/button";
import {
  Calendar,
  CalendarDay,
  CalendarGrid,
  CalendarHeading,
  CalendarNext,
  CalendarPrevious,
  CalendarWeekday,
  CalendarWeekdays,
  CalendarWeeks,
} from "@ui-sdk/react/calendar";
import type { ISOMonth } from "@ui-sdk/react/calendar";
import { Checkbox, CheckboxIndicator } from "@ui-sdk/react/checkbox";
import { Popover, PopoverContent, PopoverTrigger } from "@ui-sdk/react/popover";
import { Resizable, ResizableHandle, ResizablePanel } from "@ui-sdk/react/resizable";

import { formatDateTime } from "../lib/formatters";
import type { NormalizedRunRecord, TranslateFn } from "../state/kuraSelectors";
import type { Language, Profile, RunRecord } from "../types/kura";
import { ConfirmDialog, EmptyState } from "./FormControls";
import {
  CheckIcon,
  ChevronIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
  CopyIcon,
  MinusIcon,
} from "./Icons";
import { VirtualList } from "./VirtualList";

export interface RunHistoryFilterOption {
  value: string;
  label: string;
}

export interface DateRangeFilter {
  start: string;
  end: string | null;
}

export interface RunHistoryPanelProps {
  runs: ReadonlyArray<NormalizedRunRecord>;
  profiles: ReadonlyArray<Profile>;
  lang: Language;
  t: TranslateFn;
  startedAtFilter: DateRangeFilter | null;
  finishedAtFilter: DateRangeFilter | null;
  profileFilter: string;
  opFilter: string;
  statusFilter: string;
  selectedRunId: string | null;
  onStartedAtFilterChange: (value: DateRangeFilter | null) => void;
  onFinishedAtFilterChange: (value: DateRangeFilter | null) => void;
  onProfileFilterChange: (value: string) => void;
  onOpFilterChange: (value: string) => void;
  onStatusFilterChange: (value: string) => void;
  onResetFilters: () => void;
  onSelectRun: (runId: string | null) => void;
  onDeleteRuns: (ids: ReadonlyArray<string>) => Promise<number>;
  resolveProfileName: (profileId: string) => string;
  resolveTargetLabel: (profileId: string, targetId: string) => string;
  formatRunErrorDetail: (rec: RunRecord) => string | undefined;
  statusLabel: (status: string) => string;
  opLabel: (operation: string) => string;
  formatBytes: (bytes: number) => string;
}

function parseLocalDateBoundary(ymd: string, endOfDay: boolean): number {
  const parts = ymd.split("-").map((part) => Number.parseInt(part, 10));
  const year = parts[0];
  const month = parts[1];
  const day = parts[2];
  if (!year || !month || !day) {
    return Number.NaN;
  }
  return endOfDay
    ? new Date(year, month - 1, day, 23, 59, 59, 999).getTime()
    : new Date(year, month - 1, day, 0, 0, 0, 0).getTime();
}

function matchesDateRange(iso: string | undefined, range: DateRangeFilter | null): boolean {
  if (!range) {
    return true;
  }
  if (!iso) {
    return false;
  }
  const ts = Date.parse(iso);
  if (Number.isNaN(ts)) {
    return false;
  }
  const endYmd = range.end ?? range.start;
  const [minYmd, maxYmd] = range.start <= endYmd ? [range.start, endYmd] : [endYmd, range.start];
  const minMs = parseLocalDateBoundary(minYmd, false);
  const maxMs = parseLocalDateBoundary(maxYmd, true);
  if (Number.isNaN(minMs) || Number.isNaN(maxMs)) {
    return true;
  }
  return ts >= minMs && ts <= maxMs;
}

function toIsoMonth(ymd: string | undefined): ISOMonth | undefined {
  if (!ymd) {
    return undefined;
  }
  const match = /^(\d{4}-\d{2})/.exec(ymd);
  return match?.[1];
}

function currentIsoMonth(): ISOMonth {
  const now = new Date();
  const year = now.getFullYear();
  const month = String(now.getMonth() + 1).padStart(2, "0");
  return `${year}-${month}`;
}

function previousIsoMonth(isoMonth: ISOMonth): ISOMonth {
  const match = /^(\d{4})-(\d{2})$/.exec(isoMonth);
  if (!match) {
    return isoMonth;
  }
  let year = Number.parseInt(match[1] ?? "0", 10);
  let month = Number.parseInt(match[2] ?? "0", 10) - 1;
  if (month < 1) {
    month = 12;
    year -= 1;
  }
  return `${String(year).padStart(4, "0")}-${String(month).padStart(2, "0")}`;
}

function formatCompactDate(ymd: string): string {
  const parts = ymd.split("-");
  if (parts.length !== 3) {
    return ymd;
  }
  return `${Number.parseInt(parts[1] ?? "0", 10)}/${Number.parseInt(parts[2] ?? "0", 10)}`;
}

function formatDateRangePill(range: DateRangeFilter): string {
  if (!range.end || range.end === range.start) {
    return formatCompactDate(range.start);
  }
  return `${formatCompactDate(range.start)}–${formatCompactDate(range.end)}`;
}

function formatDateRangeSummary(range: DateRangeFilter | null, t: TranslateFn): string {
  if (!range) {
    return t("diagnostics.date_filter.placeholder");
  }
  if (!range.end || range.end === range.start) {
    return range.start;
  }
  return `${range.start} – ${range.end}`;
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

function RunDetailLog({ detail, lang }: { detail: string; lang: Language }) {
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
    <div ref={rootRef} className="history-detail-log">
      <div className="history-detail-log-actions">
        <Button
          type="button"
          className="notif-detail-copy"
          aria-label={isJa ? "詳細ログをコピー" : "Copy detail log"}
          onClick={handleCopy}
        >
          {copied ? <CheckIcon size={12} /> : <CopyIcon size={12} />}
          <span>
            {copied
              ? isJa
                ? "コピー済み"
                : "Copied"
              : isJa
                ? "詳細ログをコピー"
                : "Copy detail log"}
          </span>
        </Button>
      </div>
      <pre className="history-detail-log-pre">{detail}</pre>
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

function DateRangeFilterHeader({
  label,
  value,
  defaultMonthHint,
  lang,
  t,
  compact = false,
  onChange,
}: {
  label: string;
  value: DateRangeFilter | null;
  defaultMonthHint: ISOMonth | undefined;
  lang: Language;
  t: TranslateFn;
  compact?: boolean;
  onChange: (value: DateRangeFilter | null) => void;
}) {
  const [open, setOpen] = useState(false);
  const [resetSeq, setResetSeq] = useState(0);
  const isActive = value !== null;
  const [prevActive, setPrevActive] = useState(isActive);
  if (prevActive !== isActive) {
    setPrevActive(isActive);
    if (!isActive) {
      setResetSeq((seq) => seq + 1);
    }
  }
  const pill = value ? formatDateRangePill(value) : null;
  const calendarValue: [string, string] | null =
    value && value.end ? [value.start, value.end] : null;
  const rightMonth =
    toIsoMonth(value?.end ?? value?.start) ?? defaultMonthHint ?? currentIsoMonth();
  const defaultMonth = previousIsoMonth(rightMonth);
  const baseAriaLabel = compact ? `${label} (${t("diagnostics.date_filter.placeholder")})` : label;

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        className={`history-col-filter-trigger${compact ? " is-compact" : ""}`}
        data-active={isActive || undefined}
        aria-label={pill ? `${baseAriaLabel}: ${pill}` : baseAriaLabel}
      >
        <span className="history-col-filter-label">{label}</span>
        {pill && <span className="history-col-filter-pill">{pill}</span>}
        <ChevronIcon size={12} className="history-col-filter-chevron" />
      </PopoverTrigger>
      <PopoverContent className="history-date-popover" side="bottom" align="start" sideOffset={6}>
        <div className="row-between history-date-popover-head">
          <span className="history-date-summary" data-testid="date-range-summary">
            {formatDateRangeSummary(value, t)}
          </span>
          <Button
            type="button"
            className="btn-compact"
            disabled={!isActive}
            onClick={() => {
              setResetSeq((seq) => seq + 1);
              onChange(null);
            }}
          >
            {t("diagnostics.date_filter.clear")}
          </Button>
        </div>
        <Calendar
          key={resetSeq}
          mode="range"
          months={2}
          locale={lang === "ja" ? "ja-JP" : "en-US"}
          value={calendarValue}
          defaultMonth={defaultMonth}
          onAnchorChange={(anchor, details) => {
            if (typeof anchor === "string") {
              onChange({ start: anchor, end: null });
            } else if (details.reason === "escape-key" && value && !value.end) {
              onChange(null);
            }
          }}
          onValueChange={(next) => {
            if (
              Array.isArray(next) &&
              next.length === 2 &&
              typeof next[0] === "string" &&
              typeof next[1] === "string"
            ) {
              onChange({ start: next[0], end: next[1] });
            } else if (next === null) {
              onChange(null);
            }
          }}
        >
          <CalendarPrevious aria-label={t("diagnostics.date_filter.prev_month")}>
            <ChevronLeftIcon size={14} />
          </CalendarPrevious>
          <CalendarHeading />
          <CalendarNext aria-label={t("diagnostics.date_filter.next_month")}>
            <ChevronRightIcon size={14} />
          </CalendarNext>
          <div className="history-calendar-months">
            {[0, 1].map((offset) => (
              <CalendarGrid key={offset} offset={offset}>
                {(gridState) => (
                  <>
                    <caption className="history-calendar-caption">{gridState.label}</caption>
                    <CalendarWeekdays>
                      {(index) => <CalendarWeekday index={index} />}
                    </CalendarWeekdays>
                    <CalendarWeeks>
                      {(cell) => (
                        <CalendarDay value={cell.date}>
                          {Number.parseInt(cell.date.slice(8, 10), 10)}
                        </CalendarDay>
                      )}
                    </CalendarWeeks>
                  </>
                )}
              </CalendarGrid>
            ))}
          </div>
        </Calendar>
      </PopoverContent>
    </Popover>
  );
}

/** Full-height run history table with sticky filterable column headers, row checkboxes, and a vertically resizable detail pane. */
export function RunHistoryPanel({
  runs,
  profiles,
  lang,
  t,
  startedAtFilter,
  finishedAtFilter,
  profileFilter,
  opFilter,
  statusFilter,
  selectedRunId,
  onStartedAtFilterChange,
  onFinishedAtFilterChange,
  onProfileFilterChange,
  onOpFilterChange,
  onStatusFilterChange,
  onResetFilters,
  onSelectRun,
  onDeleteRuns,
  resolveProfileName,
  resolveTargetLabel,
  formatRunErrorDetail,
  statusLabel,
  opLabel,
  formatBytes,
}: RunHistoryPanelProps) {
  const isJa = lang === "ja";
  const [checkedIds, setCheckedIds] = useState<ReadonlySet<string>>(() => new Set());
  const [confirmDeleteOpen, setConfirmDeleteOpen] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const listPaneNodeRef = useRef<HTMLDivElement | null>(null);
  const footerScrollRafRef = useRef<number | null>(null);

  const listPaneRef = useCallback((node: HTMLDivElement | null) => {
    listPaneNodeRef.current = node;
    return () => {
      listPaneNodeRef.current = null;
      if (footerScrollRafRef.current !== null) {
        cancelAnimationFrame(footerScrollRafRef.current);
        footerScrollRafRef.current = null;
      }
    };
  }, []);

  const hasActiveFilter = Boolean(
    startedAtFilter || finishedAtFilter || profileFilter || opFilter || statusFilter,
  );

  const defaultMonthHint = useMemo(() => {
    const first = runs[0]?.startedAt;
    if (!first) {
      return undefined;
    }
    const dt = new Date(first);
    if (Number.isNaN(dt.getTime())) {
      return undefined;
    }
    const year = dt.getFullYear();
    const month = String(dt.getMonth() + 1).padStart(2, "0");
    return `${year}-${month}`;
  }, [runs]);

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
          matchesDateRange(r.startedAt, startedAtFilter) &&
          matchesDateRange(r.finishedAt, finishedAtFilter) &&
          (!profileFilter || r.profileId === profileFilter) &&
          (!opFilter || r.operation === opFilter) &&
          (!statusFilter || r.effectiveStatus === statusFilter),
      ),
    [runs, startedAtFilter, finishedAtFilter, profileFilter, opFilter, statusFilter],
  );

  const deletableRunIdSet = useMemo(() => {
    const set = new Set<string>();
    for (const r of runs) {
      if (r.effectiveStatus !== "running") {
        set.add(r.id);
      }
    }
    return set;
  }, [runs]);

  const validCheckedIds = useMemo(
    () => [...checkedIds].filter((id) => deletableRunIdSet.has(id)),
    [checkedIds, deletableRunIdSet],
  );

  const deletableFilteredIds = useMemo(
    () => filteredRuns.filter((r) => r.effectiveStatus !== "running").map((r) => r.id),
    [filteredRuns],
  );

  const visibleCheckedCount = useMemo(
    () => deletableFilteredIds.filter((id) => checkedIds.has(id)).length,
    [deletableFilteredIds, checkedIds],
  );

  const allVisibleChecked =
    deletableFilteredIds.length > 0 && visibleCheckedCount === deletableFilteredIds.length;
  const someVisibleChecked = visibleCheckedCount > 0 && !allVisibleChecked;
  const headerCheckedState: boolean | "indeterminate" = allVisibleChecked
    ? true
    : someVisibleChecked
      ? "indeterminate"
      : false;

  const toggleAllVisible = () => {
    setCheckedIds((prev) => {
      const next = new Set(prev);
      if (allVisibleChecked) {
        for (const id of deletableFilteredIds) {
          next.delete(id);
        }
      } else {
        for (const id of deletableFilteredIds) {
          next.add(id);
        }
      }
      return next;
    });
  };

  const toggleRowChecked = (runId: string, nextChecked: boolean) => {
    const willRevealFooter = nextChecked && validCheckedIds.length === 0;
    setCheckedIds((prev) => {
      const next = new Set(prev);
      if (nextChecked) {
        next.add(runId);
      } else {
        next.delete(runId);
      }
      return next;
    });
    if (willRevealFooter) {
      if (footerScrollRafRef.current !== null) {
        cancelAnimationFrame(footerScrollRafRef.current);
      }
      footerScrollRafRef.current = requestAnimationFrame(() => {
        footerScrollRafRef.current = null;
        const listEl = listPaneNodeRef.current?.querySelector<HTMLElement>('[role="list"]');
        if (!listEl) {
          return;
        }
        const rowEl = [...listEl.querySelectorAll<HTMLElement>("[data-run-id]")].find(
          (el) => el.dataset.runId === runId,
        );
        if (!rowEl) {
          return;
        }
        const rowRect = rowEl.getBoundingClientRect();
        const listRect = listEl.getBoundingClientRect();
        if (rowRect.bottom > listRect.bottom) {
          listEl.scrollTop += Math.ceil(rowRect.bottom - listRect.bottom);
        }
      });
    }
  };

  const handleConfirmDelete = async () => {
    if (deleting || validCheckedIds.length === 0) {
      return;
    }
    const targetIds = [...validCheckedIds];
    setDeleting(true);
    try {
      const deleted = await onDeleteRuns(targetIds);
      if (deleted > 0) {
        setCheckedIds(new Set());
        if (selectedRunId && targetIds.includes(selectedRunId)) {
          onSelectRun(null);
        }
      }
    } finally {
      setDeleting(false);
    }
  };

  const selectedRun = selectedRunId
    ? (filteredRuns.find((r) => r.id === selectedRunId) ?? null)
    : null;

  const selectedDuration = selectedRun
    ? formatRunDuration(selectedRun.startedAt, selectedRun.finishedAt, lang)
    : null;

  const stickyHeader = (
    <div className="history-header-wrap" role="presentation">
      <div className="history-checkbox-cell">
        <Checkbox
          aria-label={t("diagnostics.select_all")}
          disabled={deletableFilteredIds.length === 0}
          checked={headerCheckedState}
          onCheckedChange={toggleAllVisible}
        >
          <CheckboxIndicator>
            {(state) => (state.indeterminate ? <MinusIcon size={12} /> : <CheckIcon size={12} />)}
          </CheckboxIndicator>
        </Checkbox>
      </div>
      <div className="history-grid history-header-row" role="presentation">
        <DateRangeFilterHeader
          label={t("diagnostics.col.started_at")}
          value={startedAtFilter}
          defaultMonthHint={defaultMonthHint}
          lang={lang}
          t={t}
          onChange={onStartedAtFilterChange}
        />
        <DateRangeFilterHeader
          label={t("diagnostics.col.finished_at")}
          value={finishedAtFilter}
          defaultMonthHint={defaultMonthHint}
          lang={lang}
          t={t}
          onChange={onFinishedAtFilterChange}
        />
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
        <span className="history-col-label history-col-numeric">
          {t("diagnostics.col.skipped")}
        </span>
      </div>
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
        <div className="row-compact">
          <div className="history-compact-date-filters">
            <DateRangeFilterHeader
              label={t("diagnostics.col.started_at")}
              value={startedAtFilter}
              defaultMonthHint={defaultMonthHint}
              lang={lang}
              t={t}
              compact
              onChange={onStartedAtFilterChange}
            />
            <DateRangeFilterHeader
              label={t("diagnostics.col.finished_at")}
              value={finishedAtFilter}
              defaultMonthHint={defaultMonthHint}
              lang={lang}
              t={t}
              compact
              onChange={onFinishedAtFilterChange}
            />
          </div>
          {hasActiveFilter && (
            <Button className="btn-compact" onClick={onResetFilters}>
              {t("diagnostics.filter.reset")}
            </Button>
          )}
        </div>
      </div>

      <Resizable
        orientation="vertical"
        autoSaveId="kura-run-history-split"
        className="history-resizable"
      >
        <ResizablePanel
          ref={listPaneRef}
          id="history-list"
          defaultSize={60}
          minSize="160px"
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
              const isRunningRow = r.effectiveStatus === "running";
              const isChecked = !isRunningRow && checkedIds.has(r.id);

              return (
                <div
                  className="history-row-wrap"
                  data-run-id={r.id}
                  data-selected={isSelected || undefined}
                  data-checked={isChecked || undefined}
                >
                  <div
                    className="history-checkbox-cell"
                    onClick={(e) => e.stopPropagation()}
                    onKeyDown={(e) => e.stopPropagation()}
                  >
                    <Checkbox
                      aria-label={`${t("diagnostics.select_row")}: ${targetText} (${startedText})`}
                      disabled={isRunningRow}
                      checked={isChecked}
                      onCheckedChange={(next) => toggleRowChecked(r.id, next === true)}
                    >
                      <CheckboxIndicator>
                        <CheckIcon size={12} />
                      </CheckboxIndicator>
                    </Checkbox>
                  </div>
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
                </div>
              );
            }}
          />

          {validCheckedIds.length > 0 && (
            <div
              className="history-selection-footer"
              role="region"
              aria-label={t("diagnostics.selection.count", { count: validCheckedIds.length })}
              data-testid="history-selection-footer"
            >
              <span className="history-selection-count" data-testid="history-selection-count">
                {t("diagnostics.selection.count", { count: validCheckedIds.length })}
              </span>
              <div className="row-compact">
                <Button
                  type="button"
                  className="btn-compact"
                  disabled={deleting}
                  onClick={() => setCheckedIds(new Set())}
                >
                  {t("diagnostics.selection.clear")}
                </Button>
                <Button
                  type="button"
                  data-variant="solid"
                  className="btn-compact btn-danger-solid"
                  disabled={deleting}
                  onClick={() => setConfirmDeleteOpen(true)}
                >
                  {deleting
                    ? t("diagnostics.selection.deleting")
                    : t("diagnostics.selection.delete")}
                </Button>
              </div>
            </div>
          )}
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
          minSize="140px"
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
                    <dd className="mono">{selectedRun.errorCode}</dd>
                  </>
                )}
              </dl>
              {selectedRun.detailLog && <RunDetailLog detail={selectedRun.detailLog} lang={lang} />}
            </div>
          ) : (
            <div className="history-detail-empty" data-testid="history-detail-empty">
              <span>{t("diagnostics.detail.empty")}</span>
            </div>
          )}
        </ResizablePanel>
      </Resizable>

      <ConfirmDialog
        open={confirmDeleteOpen}
        onOpenChange={setConfirmDeleteOpen}
        title={t("diagnostics.selection.delete_confirm_title")}
        description={t("diagnostics.selection.delete_confirm_desc", {
          count: validCheckedIds.length,
        })}
        cancelLabel={t("dashboard.cancel")}
        confirmLabel={t("diagnostics.selection.delete")}
        onConfirm={() => {
          setConfirmDeleteOpen(false);
          void handleConfirmDelete();
        }}
      />
    </div>
  );
}
