import { Button } from "@ui-sdk/solid/button";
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
} from "@ui-sdk/solid/calendar";
import type { ISOMonth } from "@ui-sdk/solid/calendar";
import { Checkbox, CheckboxIndicator } from "@ui-sdk/solid/checkbox";
import { Popover, PopoverContent, PopoverTrigger } from "@ui-sdk/solid/popover";
import { Resizable, ResizableHandle, ResizablePanel } from "@ui-sdk/solid/resizable";
import { For, Show, createEffect, createMemo, createSignal, onCleanup } from "solid-js";

import { formatDateTime } from "../lib/formatters";
import { intlLocale, tLang } from "../lib/i18n";
import type { NormalizedRunRecord, TranslateFn } from "../state/kuraSelectors";
import type { Language, Profile, RunRecord } from "../types/kura";
import { ConfirmDialog, EmptyState } from "./FormControls";
import { CheckIcon, ChevronIcon, ChevronLeftIcon, ChevronRightIcon, MinusIcon } from "./Icons";
import { RunDetailLog } from "./RunDetailLog";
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
  if (hours > 0) {
    return tLang(lang, "duration.hms", { hours, minutes, seconds });
  }
  if (minutes > 0) {
    return tLang(lang, "duration.ms", { minutes, seconds });
  }
  return tLang(lang, "duration.s", { seconds });
}

function isWarningOrSkippedStatus(
  effectiveStatus: NormalizedRunRecord["effectiveStatus"],
): boolean {
  return effectiveStatus === "warning" || effectiveStatus === "skipped";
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

function ColumnFilterHeader(props: {
  label: string;
  value: string;
  options: ReadonlyArray<RunHistoryFilterOption>;
  align?: "start" | "center";
  onChange: (value: string) => void;
  onOpenChange?: (open: boolean) => void;
}) {
  const [open, setOpen] = createSignal(false);
  const handleOpenChange = (next: boolean) => {
    if (open() !== next) {
      setOpen(next);
      props.onOpenChange?.(next);
    }
  };
  const isActive = () => props.value.length > 0;
  const activeOption = createMemo(() =>
    isActive() ? props.options.find((opt) => opt.value === props.value) : undefined,
  );

  return (
    <Popover open={open()} onOpenChange={handleOpenChange}>
      <PopoverTrigger
        class={`history-col-filter-trigger${props.align === "center" ? " is-centered" : ""}`}
        data-active={isActive() || undefined}
        aria-label={activeOption() ? `${props.label}: ${activeOption()?.label ?? ""}` : props.label}
      >
        <span class="history-col-filter-label">{props.label}</span>
        <Show when={activeOption()}>
          {(opt) => <span class="history-col-filter-pill">{opt().label}</span>}
        </Show>
        <ChevronIcon size={12} class="history-col-filter-chevron" />
      </PopoverTrigger>
      <PopoverContent class="history-filter-popover" side="bottom" align="start" sideOffset={6}>
        <div role="radiogroup" aria-label={props.label} class="history-filter-menu">
          <For each={props.options}>
            {(opt) => {
              const checked = () => props.value === opt.value;
              return (
                <button
                  type="button"
                  role="radio"
                  aria-checked={checked() ? "true" : "false"}
                  class="history-filter-option"
                  data-selected={checked() || undefined}
                  onClick={() => {
                    props.onChange(opt.value);
                    handleOpenChange(false);
                  }}
                >
                  <span class="truncate-text">{opt.label}</span>
                  <Show when={checked()}>
                    <CheckIcon size={13} class="history-filter-check" />
                  </Show>
                </button>
              );
            }}
          </For>
        </div>
      </PopoverContent>
    </Popover>
  );
}

function DateRangeFilterHeader(props: {
  label: string;
  value: DateRangeFilter | null;
  defaultMonthHint: ISOMonth | undefined;
  lang: Language;
  t: TranslateFn;
  compact?: boolean;
  onChange: (value: DateRangeFilter | null) => void;
  onOpenChange?: (open: boolean) => void;
}) {
  const [open, setOpen] = createSignal(false);
  const handleOpenChange = (next: boolean) => {
    if (open() !== next) {
      setOpen(next);
      props.onOpenChange?.(next);
    }
  };
  const [resetSeq, setResetSeq] = createSignal(0);
  const isActive = createMemo(() => props.value !== null);
  let wasActive = false;

  createEffect(
    () => isActive(),
    (active) => {
      if (wasActive && !active) {
        setResetSeq((seq) => seq + 1);
      }
      wasActive = active;
    },
  );

  const pill = createMemo(() => (props.value ? formatDateRangePill(props.value) : null));
  const calendarValue = createMemo<[string, string] | null>(() =>
    props.value && props.value.end ? [props.value.start, props.value.end] : null,
  );
  const defaultMonth = createMemo(() => {
    const rightMonth =
      toIsoMonth(props.value?.end ?? props.value?.start) ??
      props.defaultMonthHint ??
      currentIsoMonth();
    return previousIsoMonth(rightMonth);
  });
  const baseAriaLabel = () =>
    props.compact
      ? `${props.label} (${props.t("diagnostics.date_filter.placeholder")})`
      : props.label;

  return (
    <Popover open={open()} onOpenChange={handleOpenChange}>
      <PopoverTrigger
        class={`history-col-filter-trigger${props.compact ? " is-compact" : ""}`}
        data-active={isActive() || undefined}
        aria-label={pill() ? `${baseAriaLabel()}: ${pill() ?? ""}` : baseAriaLabel()}
      >
        <span class="history-col-filter-label">{props.label}</span>
        <Show when={pill()}>{(p) => <span class="history-col-filter-pill">{p()}</span>}</Show>
        <ChevronIcon size={12} class="history-col-filter-chevron" />
      </PopoverTrigger>
      <PopoverContent class="history-date-popover" side="bottom" align="start" sideOffset={6}>
        <div class="row-between history-date-popover-head">
          <span class="history-date-summary" data-testid="date-range-summary">
            {formatDateRangeSummary(props.value, props.t)}
          </span>
          <Button
            type="button"
            class="btn-compact"
            disabled={!isActive()}
            onClick={() => {
              setResetSeq((seq) => seq + 1);
              props.onChange(null);
            }}
          >
            {props.t("diagnostics.date_filter.clear")}
          </Button>
        </div>
        <For each={[resetSeq()]}>
          {() => (
            <Calendar
              mode="range"
              months={2}
              locale={intlLocale(props.lang)}
              value={calendarValue()}
              defaultMonth={defaultMonth()}
              onAnchorChange={(anchor, details) => {
                if (typeof anchor === "string") {
                  props.onChange({ start: anchor, end: null });
                } else if (details.reason === "escape-key" && props.value && !props.value.end) {
                  props.onChange(null);
                }
              }}
              onValueChange={(next) => {
                if (
                  Array.isArray(next) &&
                  next.length === 2 &&
                  typeof next[0] === "string" &&
                  typeof next[1] === "string"
                ) {
                  props.onChange({ start: next[0], end: next[1] });
                } else if (next === null) {
                  props.onChange(null);
                }
              }}
            >
              <CalendarPrevious aria-label={props.t("diagnostics.date_filter.prev_month")}>
                <ChevronLeftIcon size={14} />
              </CalendarPrevious>
              <CalendarHeading />
              <CalendarNext aria-label={props.t("diagnostics.date_filter.next_month")}>
                <ChevronRightIcon size={14} />
              </CalendarNext>
              <div class="history-calendar-months">
                <For each={[0, 1]}>
                  {(offset) => (
                    <CalendarGrid offset={offset}>
                      {(gridState) => (
                        <>
                          <caption class="history-calendar-caption">{gridState.label}</caption>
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
                  )}
                </For>
              </div>
            </Calendar>
          )}
        </For>
      </PopoverContent>
    </Popover>
  );
}

/** Full-height run history table with sticky filterable column headers, row checkboxes, and a vertically resizable detail pane. */
export function RunHistoryPanel(props: RunHistoryPanelProps) {
  const [checkedIds, setCheckedIds] = createSignal<ReadonlySet<string>>(new Set());
  const [confirmDeleteOpen, setConfirmDeleteOpen] = createSignal(false);
  const [deleting, setDeleting] = createSignal(false);
  const [openPopoverCount, setOpenPopoverCount] = createSignal(0);
  const handleFilterPopoverOpenChange = (isOpen: boolean) => {
    setOpenPopoverCount((count) => Math.max(0, count + (isOpen ? 1 : -1)));
  };
  let listPaneNode: HTMLDivElement | null = null;
  let footerScrollRaf: number | null = null;

  onCleanup(() => {
    listPaneNode = null;
    if (footerScrollRaf !== null) {
      cancelAnimationFrame(footerScrollRaf);
      footerScrollRaf = null;
    }
  });

  const hasActiveFilter = createMemo(() =>
    Boolean(
      props.startedAtFilter ||
      props.finishedAtFilter ||
      props.profileFilter ||
      props.opFilter ||
      props.statusFilter,
    ),
  );

  const defaultMonthHint = createMemo(() => {
    const first = props.runs[0]?.startedAt;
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
  });

  const profileOptions = createMemo<Array<RunHistoryFilterOption>>(() => {
    const seen = new Set<string>();
    const opts: Array<RunHistoryFilterOption> = [
      { value: "", label: props.t("diagnostics.filter.all") },
    ];
    for (const prof of props.profiles) {
      if (!seen.has(prof.id)) {
        seen.add(prof.id);
        opts.push({ value: prof.id, label: prof.name || prof.id });
      }
    }
    for (const run of props.runs) {
      if (!seen.has(run.profileId)) {
        seen.add(run.profileId);
        opts.push({ value: run.profileId, label: props.resolveProfileName(run.profileId) });
      }
    }
    return opts;
  });

  const opOptions = createMemo<Array<RunHistoryFilterOption>>(() => [
    { value: "", label: props.t("diagnostics.filter.all") },
    { value: "backup", label: props.opLabel("backup") },
    { value: "sync", label: props.opLabel("sync") },
    { value: "pull", label: props.opLabel("pull") },
    { value: "prune", label: props.opLabel("prune") },
    { value: "check", label: props.opLabel("check") },
    { value: "restore", label: props.opLabel("restore") },
    { value: "unlock", label: props.opLabel("unlock") },
  ]);

  const statusOptions = createMemo<Array<RunHistoryFilterOption>>(() => [
    { value: "", label: props.t("diagnostics.filter.all") },
    { value: "success", label: props.statusLabel("success") },
    { value: "warning", label: props.statusLabel("warning") },
    { value: "failed", label: props.statusLabel("failed") },
    { value: "skipped", label: props.statusLabel("skipped") },
    { value: "canceled", label: props.statusLabel("canceled") },
    { value: "running", label: props.statusLabel("running") },
    { value: "stale_running", label: props.t("dashboard.status.interrupted") },
  ]);

  const filteredRuns = createMemo(() =>
    props.runs.filter(
      (r) =>
        matchesDateRange(r.startedAt, props.startedAtFilter) &&
        matchesDateRange(r.finishedAt, props.finishedAtFilter) &&
        (!props.profileFilter || r.profileId === props.profileFilter) &&
        (!props.opFilter || r.operation === props.opFilter) &&
        (!props.statusFilter || r.effectiveStatus === props.statusFilter),
    ),
  );

  const deletableRunIdSet = createMemo(() => {
    const set = new Set<string>();
    for (const r of props.runs) {
      if (r.effectiveStatus !== "running") {
        set.add(r.id);
      }
    }
    return set;
  });

  const validCheckedIds = createMemo(() =>
    [...checkedIds()].filter((id) => deletableRunIdSet().has(id)),
  );

  const deletableFilteredIds = createMemo(() =>
    filteredRuns()
      .filter((r) => r.effectiveStatus !== "running")
      .map((r) => r.id),
  );

  const visibleCheckedCount = createMemo(() => {
    const checked = checkedIds();
    return deletableFilteredIds().filter((id) => checked.has(id)).length;
  });

  const allVisibleChecked = createMemo(
    () =>
      deletableFilteredIds().length > 0 && visibleCheckedCount() === deletableFilteredIds().length,
  );
  const someVisibleChecked = createMemo(() => visibleCheckedCount() > 0 && !allVisibleChecked());
  const headerCheckedState = createMemo<boolean | "indeterminate">(() =>
    allVisibleChecked() ? true : someVisibleChecked() ? "indeterminate" : false,
  );

  const toggleAllVisible = () => {
    const shouldUncheck = allVisibleChecked();
    const ids = deletableFilteredIds();
    setCheckedIds((prev) => {
      const next = new Set(prev);
      if (shouldUncheck) {
        for (const id of ids) {
          next.delete(id);
        }
      } else {
        for (const id of ids) {
          next.add(id);
        }
      }
      return next;
    });
  };

  const toggleRowChecked = (runId: string, nextChecked: boolean) => {
    const willRevealFooter = nextChecked && validCheckedIds().length === 0;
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
      if (footerScrollRaf !== null) {
        cancelAnimationFrame(footerScrollRaf);
      }
      footerScrollRaf = requestAnimationFrame(() => {
        footerScrollRaf = null;
        const listEl = listPaneNode?.querySelector<HTMLElement>('[role="list"]');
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
    const targetIds = [...validCheckedIds()];
    if (deleting() || targetIds.length === 0) {
      return;
    }
    setDeleting(true);
    try {
      const deleted = await props.onDeleteRuns(targetIds);
      if (deleted > 0) {
        setCheckedIds(new Set<string>());
        if (props.selectedRunId && targetIds.includes(props.selectedRunId)) {
          props.onSelectRun(null);
        }
      }
    } finally {
      setDeleting(false);
    }
  };

  const selectedRun = createMemo(() =>
    props.selectedRunId ? (filteredRuns().find((r) => r.id === props.selectedRunId) ?? null) : null,
  );

  const isGDriveRun = (rec: NormalizedRunRecord): boolean => {
    if (rec.operation === "sync") {
      return true;
    }
    const prof = props.profiles.find((p) => p.id === rec.profileId);
    const tgt = prof?.targets.find((t) => t.id === rec.targetId);
    return tgt?.type === "gdrive";
  };

  const selectedDuration = createMemo(() => {
    const rec = selectedRun();
    return rec ? formatRunDuration(rec.startedAt, rec.finishedAt, props.lang) : null;
  });

  const selectedRunSummary = createMemo(() => {
    const rec = selectedRun();
    if (!rec) {
      return undefined;
    }
    const formatted = props.formatRunErrorDetail(rec);
    if (formatted) {
      return formatted;
    }
    if (rec.effectiveStatus === "warning") {
      if (rec.skippedCount > 0) {
        return props.t("error.backup.partial_skipped", { count: rec.skippedCount });
      }
      if (!rec.detailLog) {
        return props.t("diagnostics.detail.warning_no_detail");
      }
    }
    return undefined;
  });

  return (
    <div class="card history-card">
      <div class="history-header">
        <div class="row-compact">
          <h3 style={{ margin: 0 }}>{props.t("diagnostics.history")}</h3>
          <span class="badge" data-testid="history-count">
            {props.t("diagnostics.filter.count", {
              shown: filteredRuns().length,
              total: props.runs.length,
            })}
          </span>
        </div>
        <div class="row-compact">
          <div class="history-compact-date-filters">
            <DateRangeFilterHeader
              label={props.t("diagnostics.col.started_at")}
              value={props.startedAtFilter}
              defaultMonthHint={defaultMonthHint()}
              lang={props.lang}
              t={props.t}
              compact
              onChange={props.onStartedAtFilterChange}
              onOpenChange={handleFilterPopoverOpenChange}
            />
            <DateRangeFilterHeader
              label={props.t("diagnostics.col.finished_at")}
              value={props.finishedAtFilter}
              defaultMonthHint={defaultMonthHint()}
              lang={props.lang}
              t={props.t}
              compact
              onChange={props.onFinishedAtFilterChange}
              onOpenChange={handleFilterPopoverOpenChange}
            />
          </div>
          <Show when={hasActiveFilter()}>
            <Button class="btn-compact" onClick={props.onResetFilters}>
              {props.t("diagnostics.filter.reset")}
            </Button>
          </Show>
        </div>
      </div>

      <Resizable
        orientation="vertical"
        autoSaveId="kura-run-history-split"
        class="history-resizable"
      >
        <ResizablePanel
          ref={(el) => {
            listPaneNode = el;
          }}
          id="history-list"
          defaultSize={60}
          minSize="160px"
          class="history-list-pane"
        >
          <VirtualList
            items={filteredRuns()}
            itemHeight={40}
            viewportHeight={320}
            fillHeight
            stickyHeader={
              <div class="history-header-wrap" role="presentation">
                <div class="history-checkbox-cell">
                  <Checkbox
                    aria-label={props.t("diagnostics.select_all")}
                    disabled={deletableFilteredIds().length === 0}
                    checked={headerCheckedState()}
                    onCheckedChange={toggleAllVisible}
                  >
                    <CheckboxIndicator>
                      {(state) =>
                        state.indeterminate ? <MinusIcon size={12} /> : <CheckIcon size={12} />
                      }
                    </CheckboxIndicator>
                  </Checkbox>
                </div>
                <div class="history-grid history-header-row" role="presentation">
                  <DateRangeFilterHeader
                    label={props.t("diagnostics.col.started_at")}
                    value={props.startedAtFilter}
                    defaultMonthHint={defaultMonthHint()}
                    lang={props.lang}
                    t={props.t}
                    onChange={props.onStartedAtFilterChange}
                    onOpenChange={handleFilterPopoverOpenChange}
                  />
                  <DateRangeFilterHeader
                    label={props.t("diagnostics.col.finished_at")}
                    value={props.finishedAtFilter}
                    defaultMonthHint={defaultMonthHint()}
                    lang={props.lang}
                    t={props.t}
                    onChange={props.onFinishedAtFilterChange}
                    onOpenChange={handleFilterPopoverOpenChange}
                  />
                  <ColumnFilterHeader
                    label={props.t("diagnostics.col.target")}
                    value={props.profileFilter}
                    options={profileOptions()}
                    onChange={props.onProfileFilterChange}
                    onOpenChange={handleFilterPopoverOpenChange}
                  />
                  <ColumnFilterHeader
                    label={props.t("diagnostics.col.operation")}
                    value={props.opFilter}
                    options={opOptions()}
                    onChange={props.onOpFilterChange}
                    onOpenChange={handleFilterPopoverOpenChange}
                  />
                  <ColumnFilterHeader
                    label={props.t("diagnostics.col.status")}
                    value={props.statusFilter}
                    options={statusOptions()}
                    align="center"
                    onChange={props.onStatusFilterChange}
                    onOpenChange={handleFilterPopoverOpenChange}
                  />
                  <span class="history-col-label history-col-numeric">
                    {props.t("diagnostics.col.skipped")}
                  </span>
                </div>
              </div>
            }
            emptyState={
              <EmptyState
                title={
                  hasActiveFilter()
                    ? props.t("diagnostics.filter.empty")
                    : props.t("diagnostics.history")
                }
                description={hasActiveFilter() ? undefined : props.t("dashboard.never")}
              >
                <Show when={hasActiveFilter()}>
                  <Button class="btn-compact" onClick={props.onResetFilters}>
                    {props.t("diagnostics.filter.reset")}
                  </Button>
                </Show>
              </EmptyState>
            }
            ariaLabel={props.t("diagnostics.history")}
            getKey={(r) => r.id}
            renderItem={(r) => {
              const profName = () => props.resolveProfileName(r.profileId);
              const tgtLabel = () => props.resolveTargetLabel(r.profileId, r.targetId);
              const startedText = () => formatDateTime(r.startedAt, props.lang);
              const finishedText = () => formatRunFinishedAt(r, props.lang, props.t);
              const targetText = () => `${profName()} / ${tgtLabel()}`;
              const operationText = () => props.opLabel(r.operation);
              const resultText = () =>
                r.effectiveStatus === "stale_running"
                  ? props.t("dashboard.status.interrupted")
                  : props.statusLabel(r.effectiveStatus);
              const isSelected = () => props.selectedRunId === r.id;
              const isRunningRow = () => r.effectiveStatus === "running";
              const isChecked = () => !isRunningRow() && checkedIds().has(r.id);

              return (
                <div
                  class="history-row-wrap"
                  data-run-id={r.id}
                  data-selected={isSelected() || undefined}
                  data-checked={isChecked() || undefined}
                >
                  <div
                    class="history-checkbox-cell"
                    onClick={(e) => e.stopPropagation()}
                    onKeyDown={(e) => e.stopPropagation()}
                  >
                    <Checkbox
                      aria-label={`${props.t("diagnostics.select_row")}: ${targetText()} (${startedText()})`}
                      disabled={isRunningRow()}
                      checked={isChecked()}
                      onCheckedChange={(next) => toggleRowChecked(r.id, next === true)}
                    >
                      <CheckboxIndicator>
                        <CheckIcon size={12} />
                      </CheckboxIndicator>
                    </Checkbox>
                  </div>
                  <button
                    type="button"
                    class="history-grid history-row history-row-btn"
                    aria-expanded={isSelected() ? "true" : "false"}
                    data-selected={isSelected() || undefined}
                    onClick={() => props.onSelectRun(isSelected() ? null : r.id)}
                  >
                    <span class="truncate-text" title={startedText()}>
                      {startedText()}
                    </span>
                    <span class="truncate-text" title={finishedText()}>
                      {finishedText()}
                    </span>
                    <span class="truncate-text" title={targetText()}>
                      {targetText()}
                    </span>
                    <span class="truncate-text" title={operationText()}>
                      {operationText()}
                    </span>
                    <span class={statusBadgeClass(r.effectiveStatus)}>{resultText()}</span>
                    <span class="history-col-numeric">{r.skippedCount}</span>
                  </button>
                </div>
              );
            }}
          />

          <Show when={validCheckedIds().length > 0}>
            <div
              class="history-selection-footer"
              role="region"
              aria-label={props.t("diagnostics.selection.count", {
                count: validCheckedIds().length,
              })}
              data-testid="history-selection-footer"
            >
              <span class="history-selection-count" data-testid="history-selection-count">
                {props.t("diagnostics.selection.count", { count: validCheckedIds().length })}
              </span>
              <div class="row-compact">
                <Button
                  type="button"
                  class="btn-compact"
                  disabled={deleting()}
                  onClick={() => setCheckedIds(new Set())}
                >
                  {props.t("diagnostics.selection.clear")}
                </Button>
                <Button
                  type="button"
                  data-variant="solid"
                  class="btn-compact btn-danger-solid"
                  disabled={deleting()}
                  onClick={() => setConfirmDeleteOpen(true)}
                >
                  {deleting()
                    ? props.t("diagnostics.selection.deleting")
                    : props.t("diagnostics.selection.delete")}
                </Button>
              </div>
            </div>
          </Show>
        </ResizablePanel>

        <ResizableHandle
          class="history-resize-handle"
          disabled={openPopoverCount() > 0}
          aria-label={props.t("diagnostics.detail.resize_label")}
        >
          <div class="history-resize-grip" aria-hidden="true" />
        </ResizableHandle>

        <ResizablePanel
          id="history-detail"
          defaultSize={40}
          minSize="140px"
          class="history-detail-pane"
        >
          <Show
            when={selectedRun()}
            fallback={
              <div class="history-detail-empty" data-testid="history-detail-empty">
                <span>{props.t("diagnostics.detail.empty")}</span>
              </div>
            }
          >
            {(run) => (
              <div class="history-detail-scroll">
                <div class="row-between history-detail-head">
                  <div class="row-compact" style={{ "min-width": 0 }}>
                    <strong class="truncate-text">
                      {props.resolveProfileName(run().profileId)} /{" "}
                      {props.resolveTargetLabel(run().profileId, run().targetId)}
                    </strong>
                    <span class={statusBadgeClass(run().effectiveStatus)}>
                      {run().effectiveStatus === "stale_running"
                        ? props.t("dashboard.status.interrupted")
                        : props.statusLabel(run().effectiveStatus)}
                    </span>
                  </div>
                  <Button class="btn-compact" onClick={() => props.onSelectRun(null)}>
                    {props.t("common.close")}
                  </Button>
                </div>
                <dl class="detail-grid history-detail-meta" style={{ "margin-top": 0 }}>
                  <dt>{props.t("diagnostics.col.started_at")}</dt>
                  <dd>{formatDateTime(run().startedAt, props.lang)}</dd>
                  <dt>{props.t("diagnostics.detail.operation_label")}</dt>
                  <dd>{props.opLabel(run().operation)}</dd>
                  <dt>{props.t("diagnostics.col.finished_at")}</dt>
                  <dd>{formatRunFinishedAt(run(), props.lang, props.t)}</dd>
                  <dt>{props.t("diagnostics.detail.files_label")}</dt>
                  <dd>
                    {props.t("diagnostics.detail.files_value", {
                      new: run().filesNew,
                      changed: run().filesChanged,
                      unmodified: run().filesUnmodified,
                    })}
                  </dd>
                  <dt>{props.t("diagnostics.detail.duration")}</dt>
                  <dd>{selectedDuration() ?? "—"}</dd>
                  <dt>{props.t("diagnostics.detail.bytes_label")}</dt>
                  <dd>
                    {isGDriveRun(run())
                      ? props.t("diagnostics.detail.bytes_value_added_only", {
                          added: props.formatBytes(run().bytesAdded),
                        })
                      : props.t("diagnostics.detail.bytes_value", {
                          added: props.formatBytes(run().bytesAdded),
                          processed: props.formatBytes(run().bytesProcessed),
                        })}
                  </dd>
                  <Show when={run().skippedCount > 0}>
                    <dt>{props.t("diagnostics.detail.skipped_label")}</dt>
                    <dd>
                      {props.t("diagnostics.detail.skipped_value", { count: run().skippedCount })}
                    </dd>
                  </Show>
                  <Show when={run().errorCode || selectedRunSummary()}>
                    <dt>
                      {isWarningOrSkippedStatus(run().effectiveStatus)
                        ? props.t("diagnostics.detail.warning_summary")
                        : props.t("diagnostics.detail.error_summary")}
                    </dt>
                    <dd>{selectedRunSummary()}</dd>
                    <Show when={run().errorCode}>
                      {(code) => (
                        <>
                          <dt>
                            {isWarningOrSkippedStatus(run().effectiveStatus)
                              ? props.t("diagnostics.detail.warning_code")
                              : props.t("diagnostics.detail.error_code")}
                          </dt>
                          <dd class="mono">{code()}</dd>
                        </>
                      )}
                    </Show>
                  </Show>
                </dl>
                <Show when={run().detailLog}>
                  {(detail) => (
                    <RunDetailLog runId={run().id} detail={detail()} lang={props.lang} />
                  )}
                </Show>
              </div>
            )}
          </Show>
        </ResizablePanel>
      </Resizable>

      <ConfirmDialog
        open={confirmDeleteOpen()}
        onOpenChange={setConfirmDeleteOpen}
        title={props.t("diagnostics.selection.delete_confirm_title")}
        description={props.t("diagnostics.selection.delete_confirm_desc", {
          count: validCheckedIds().length,
        })}
        cancelLabel={props.t("dashboard.cancel")}
        confirmLabel={props.t("diagnostics.selection.delete")}
        onConfirm={() => {
          setConfirmDeleteOpen(false);
          void handleConfirmDelete();
        }}
      />
    </div>
  );
}
