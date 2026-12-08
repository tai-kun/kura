import type { JSX } from "@solidjs/web";
import {
  AlertDialog,
  AlertDialogBackdrop,
  AlertDialogClose,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogTitle,
} from "@ui-sdk/solid/alert-dialog";
import { Button } from "@ui-sdk/solid/button";
import { Checkbox, CheckboxIndicator } from "@ui-sdk/solid/checkbox";
import { Collapsible, CollapsiblePanel, CollapsibleTrigger } from "@ui-sdk/solid/collapsible";
import { Field, FieldLabel } from "@ui-sdk/solid/field";
import { Input } from "@ui-sdk/solid/input";
import { Popover, PopoverContent, PopoverTitle, PopoverTrigger } from "@ui-sdk/solid/popover";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectItemIndicator,
  SelectTrigger,
  SelectValue,
} from "@ui-sdk/solid/select";
import { Switch, SwitchThumb } from "@ui-sdk/solid/switch";
import { Textarea } from "@ui-sdk/solid/textarea";
import { For, Show, createMemo, createSignal, omit, onCleanup } from "solid-js";
import { embeddedCatalogs, kuraApi, parseKuraError } from "../api/kura";
import type { ParsedKuraError } from "../api/kura";
import { INPUT_LIMITS } from "../lib/limits";
import { DEFAULT_PASSWORD_GEN_OPTIONS, generateStrongPassword } from "../lib/passwordGenerator";
import type { PasswordGenOptions } from "../lib/passwordGenerator";
import { addStoreGDriveRemote, useKuraStore } from "../state/kuraStore";
import type { Language, RetentionConfig } from "../types/kura";
import { FieldHelp } from "./FieldHelp";
import {
  CheckIcon,
  ChevronIcon,
  ChevronRightIcon,
  CopyIcon,
  EmptyBoxIcon,
  EyeIcon,
  EyeOffIcon,
  KeyIcon,
  SlidersIcon,
} from "./Icons";
import { StatusIndicator } from "./StatusIndicator";

export interface HelpSpec {
  buttonLabel: string;
  title: string;
  body: string;
  example?: string;
}

export type SchedulePreset = "hourly" | "daily" | "weekly" | "manual" | "custom";
export type ScheduleWeekday = "Sun" | "Mon" | "Tue" | "Wed" | "Thu" | "Fri" | "Sat";

export interface ParsedSchedule {
  preset: SchedulePreset;
  weekday: ScheduleWeekday;
  hour: string;
  minute: string;
}

const EMPTY_SELECT_SENTINEL = "__kura_empty__";

const HOURS_24: ReadonlyArray<readonly [string, string]> = Array.from({ length: 24 }, (_, i) => {
  const padded = String(i).padStart(2, "0");
  return [padded, padded] as const;
});

const MINUTES_60: ReadonlyArray<readonly [string, string]> = Array.from({ length: 60 }, (_, i) => {
  const padded = String(i).padStart(2, "0");
  return [padded, padded] as const;
});

function normalizeWeekday(raw: string): ScheduleWeekday | undefined {
  switch (raw.toLowerCase()) {
    case "sun":
    case "sunday":
      return "Sun";
    case "mon":
    case "monday":
      return "Mon";
    case "tue":
    case "tuesday":
      return "Tue";
    case "wed":
    case "wednesday":
      return "Wed";
    case "thu":
    case "thursday":
      return "Thu";
    case "fri":
    case "friday":
      return "Fri";
    case "sat":
    case "saturday":
      return "Sat";
    default:
      return undefined;
  }
}

let pendingClipboardClearTimer: number | null = null;

function cancelScheduledClipboardClear(): void {
  if (pendingClipboardClearTimer !== null) {
    window.clearTimeout(pendingClipboardClearTimer);
    pendingClipboardClearTimer = null;
  }
}

function scheduleClipboardClear(copiedSecret: string): void {
  cancelScheduledClipboardClear();
  pendingClipboardClearTimer = window.setTimeout(() => {
    pendingClipboardClearTimer = null;
    void (async () => {
      try {
        if (
          navigator.clipboard?.readText &&
          (await navigator.clipboard.readText()) !== copiedSecret
        ) {
          return;
        }
        await navigator.clipboard?.writeText("");
      } catch {
        return;
      }
    })();
  }, 45_000);
}

export function resetClipboardClearTimerForTest(): void {
  cancelScheduledClipboardClear();
}

function pad2(n: number): string {
  return String(n).padStart(2, "0");
}

/** Parses a Kura schedule expression into preset, weekday, hour, and minute fields. */
export function parseScheduleExpression(schedule: string): ParsedSchedule {
  const s = schedule.trim();
  const lower = s.toLowerCase();

  if (lower === "" || lower === "manual") {
    return { preset: "manual", weekday: "Mon", hour: "03", minute: "00" };
  }
  if (lower === "hourly") {
    return { preset: "hourly", weekday: "Mon", hour: "03", minute: "00" };
  }
  if (lower === "daily") {
    return { preset: "daily", weekday: "Mon", hour: "00", minute: "00" };
  }
  if (lower === "weekly") {
    return { preset: "weekly", weekday: "Mon", hour: "00", minute: "00" };
  }

  const hourlyMatch = /^\*-\*-\*\s+\*:(\d{2})(?::00)?$/i.exec(s);
  if (hourlyMatch?.[1]) {
    const m = Number.parseInt(hourlyMatch[1], 10);
    if (m >= 0 && m <= 59) {
      return { preset: "hourly", weekday: "Mon", hour: "03", minute: pad2(m) };
    }
  }

  const dailyMatch = /^(?:daily\s+|\*-\*-\*\s+)(\d{1,2}):(\d{2})(?::00)?$/i.exec(s);
  if (dailyMatch?.[1] && dailyMatch[2]) {
    const h = Number.parseInt(dailyMatch[1], 10);
    const m = Number.parseInt(dailyMatch[2], 10);
    if (h >= 0 && h <= 23 && m >= 0 && m <= 59) {
      return { preset: "daily", weekday: "Mon", hour: pad2(h), minute: pad2(m) };
    }
  }

  const weeklyMatch =
    /^(?:weekly\s+)?(sun|sunday|mon|monday|tue|tuesday|wed|wednesday|thu|thursday|fri|friday|sat|saturday)(?:\s+\*-\*-\*)?\s+(\d{1,2}):(\d{2})(?::00)?$/i.exec(
      s,
    );
  if (weeklyMatch?.[1] && weeklyMatch[2] && weeklyMatch[3]) {
    const weekday = normalizeWeekday(weeklyMatch[1]);
    const h = Number.parseInt(weeklyMatch[2], 10);
    const m = Number.parseInt(weeklyMatch[3], 10);
    if (weekday && h >= 0 && h <= 23 && m >= 0 && m <= 59) {
      return { preset: "weekly", weekday, hour: pad2(h), minute: pad2(m) };
    }
  }

  return { preset: "custom", weekday: "Mon", hour: "03", minute: "00" };
}

export function detectSchedulePreset(schedule: string): SchedulePreset {
  return parseScheduleExpression(schedule).preset;
}

/** Builds a backend-compatible OnCalendar schedule string from preset and time selections. */
export function buildScheduleExpression(
  preset: SchedulePreset,
  opts?: {
    weekday?: ScheduleWeekday;
    hour?: string;
    minute?: string;
    customSchedule?: string;
  },
): string {
  switch (preset) {
    case "manual":
      return "";
    case "hourly": {
      const mm = opts?.minute ?? "00";
      return mm === "00" ? "hourly" : `*-*-* *:${mm}:00`;
    }
    case "daily": {
      const hh = opts?.hour ?? "03";
      const mm = opts?.minute ?? "00";
      return `*-*-* ${hh}:${mm}:00`;
    }
    case "weekly": {
      const day = opts?.weekday ?? "Mon";
      const hh = opts?.hour ?? "03";
      const mm = opts?.minute ?? "00";
      return `${day} *-*-* ${hh}:${mm}:00`;
    }
    case "custom":
      return opts?.customSchedule ?? "*-*-* 03:00:00";
  }
}

export function parseClampedInt(raw: string, max: number): number {
  const n = Number.parseInt(raw, 10);
  return Number.isNaN(n) || n < 0 ? 0 : Math.min(max, n);
}

const toSelectInternal = (v: string): string => (v === "" ? EMPTY_SELECT_SENTINEL : v);
const fromSelectInternal = (v: string): string => (v === EMPTY_SELECT_SENTINEL ? "" : v);

export function SelectBox(props: {
  ariaLabel?: string;
  title?: string;
  value: string;
  onChange: (value: string) => void;
  options: ReadonlyArray<readonly [string, string]>;
  class?: string;
  disabled?: boolean;
  triggerIcon?: JSX.Element;
  contentAlign?: "start" | "center" | "end";
}) {
  const items = createMemo(() =>
    props.options.map(([v, label]) => ({
      value: toSelectInternal(v),
      label,
    })),
  );
  const triggerClass = () => {
    const base = props.triggerIcon
      ? "kura-select-trigger kura-select-icon-trigger"
      : "kura-select-trigger";
    return props.class ? `${base} ${props.class}` : base;
  };

  return (
    <Select
      items={items()}
      value={toSelectInternal(props.value)}
      disabled={props.disabled}
      onValueChange={(next) => {
        if (typeof next === "string") {
          props.onChange(fromSelectInternal(next));
        }
      }}
    >
      <SelectTrigger
        class={triggerClass()}
        aria-label={props.ariaLabel}
        title={props.title}
        render={
          props.ariaLabel
            ? (triggerProps) => {
                // Prevent outer Field's aria-labelledby from overriding explicit ariaLabel on multi-control rows.
                const rest = omit(triggerProps, "aria-labelledby");
                return (
                  <button
                    type="button"
                    {...rest}
                    aria-label={props.ariaLabel}
                    title={props.title}
                  />
                );
              }
            : undefined
        }
      >
        <Show
          when={props.triggerIcon}
          fallback={
            <>
              <SelectValue class="kura-select-value" />
              <ChevronIcon size={14} class="kura-select-chevron" />
            </>
          }
        >
          {props.triggerIcon}
        </Show>
      </SelectTrigger>
      <SelectContent
        class="kura-select-content"
        side="bottom"
        align={props.contentAlign ?? "start"}
        sideOffset={4}
        collisionPadding={8}
      >
        <For each={items()}>
          {(item) => (
            <SelectItem value={item.value} label={item.label} class="kura-select-item">
              <span class="kura-select-item-label">{item.label}</span>
              <SelectItemIndicator class="kura-select-check">
                <CheckIcon size={14} />
              </SelectItemIndicator>
            </SelectItem>
          )}
        </For>
      </SelectContent>
    </Select>
  );
}

export function CheckRow(props: {
  checked: boolean;
  onChange: (checked: boolean) => void;
  children: JSX.Element;
  class?: string;
  style?: JSX.CSSProperties;
}) {
  return (
    <label class={props.class ?? "toggle-label"} style={props.style}>
      <Checkbox checked={props.checked} onCheckedChange={(c) => props.onChange(c === true)}>
        <CheckboxIndicator />
      </Checkbox>
      {props.children}
    </label>
  );
}

export function LabeledField(props: {
  label: string;
  help?: HelpSpec;
  hint?: string;
  error?: string | null;
  children: JSX.Element;
}) {
  return (
    <Field>
      <span class="row-compact field-label-row">
        <FieldLabel>{props.label}</FieldLabel>
        <Show when={props.help}>{(help) => <FieldHelp {...help()} />}</Show>
      </span>
      {props.children}
      <Show
        when={props.error}
        fallback={<Show when={props.hint}>{(hint) => <p class="field-hint">{hint()}</p>}</Show>}
      >
        {(error) => (
          <p class="field-error" role="alert">
            {error()}
          </p>
        )}
      </Show>
    </Field>
  );
}

export function LineListField(props: {
  label: string;
  ariaLabel?: string;
  help?: HelpSpec;
  hint?: string;
  error?: string | null;
  rows?: number;
  maxLength: number;
  value: string;
  onChange: (value: string) => void;
  placeholder: string;
  count?: number;
  maxCount?: number;
  action?: JSX.Element;
}) {
  return (
    <LabeledField label={props.label} help={props.help} error={props.error}>
      <Textarea
        rows={props.rows ?? 3}
        maxlength={props.maxLength}
        aria-label={props.ariaLabel}
        value={props.value}
        onInput={(e) => props.onChange(e.currentTarget.value)}
        onChange={(e) => props.onChange(e.currentTarget.value)}
        placeholder={props.placeholder}
      />
      <Show when={props.hint || props.maxCount !== undefined || props.action}>
        <div class="row-between field-meta-row">
          <Show when={props.hint}>
            {(hint) => (
              <p class="field-hint" style={{ margin: 0 }}>
                {hint()}
              </p>
            )}
          </Show>
          <div class="row-compact">
            <Show when={props.maxCount !== undefined && props.count !== undefined}>
              <span
                class={`field-count${(props.count ?? 0) > (props.maxCount ?? 0) ? " over" : ""}`}
              >
                {props.count} / {props.maxCount}
              </span>
            </Show>
            {props.action}
          </div>
        </div>
      </Show>
    </LabeledField>
  );
}

export function ConfirmDialog(props: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  description: string;
  cancelLabel: string;
  confirmLabel: string;
  onConfirm: () => void;
}) {
  return (
    <AlertDialog open={props.open} onOpenChange={props.onOpenChange}>
      <AlertDialogBackdrop />
      <AlertDialogContent>
        <AlertDialogTitle>{props.title}</AlertDialogTitle>
        <AlertDialogDescription>{props.description}</AlertDialogDescription>
        <div class="row-compact" style={{ "justify-content": "flex-end", "margin-top": "4px" }}>
          <AlertDialogClose>{props.cancelLabel}</AlertDialogClose>
          <AlertDialogClose
            data-variant="solid"
            class="btn-danger-solid"
            value="confirm"
            onClick={props.onConfirm}
          >
            {props.confirmLabel}
          </AlertDialogClose>
        </div>
      </AlertDialogContent>
    </AlertDialog>
  );
}

export function EmptyState(props: {
  title?: string;
  description?: string;
  icon?: boolean;
  card?: boolean;
  role?: "alert";
  compact?: boolean;
  children?: JSX.Element;
}) {
  return (
    <div
      class={`${props.card ? "card " : ""}stack empty-state`}
      role={props.role}
      style={props.compact ? { padding: "20px 12px" } : undefined}
    >
      <Show when={props.icon !== false}>
        <EmptyBoxIcon />
      </Show>
      <Show when={props.title}>{(title) => <h3>{title()}</h3>}</Show>
      <Show when={props.description}>{(description) => <p>{description()}</p>}</Show>
      {props.children}
    </div>
  );
}

export function SettingSwitchRow(props: {
  title: string;
  description: string;
  checked: boolean;
  onCheckedChange: (checked: boolean) => void;
}) {
  return (
    <label class="row-between setting-row">
      <span class="stack" style={{ gap: "4px", "min-width": 0 }}>
        <span class="setting-row-title">{props.title}</span>
        <span class="setting-row-desc">{props.description}</span>
      </span>
      <Switch checked={props.checked} onCheckedChange={props.onCheckedChange}>
        <SwitchThumb />
      </Switch>
    </label>
  );
}

export function DisclosureSection(props: {
  label: string;
  badge?: JSX.Element;
  children: JSX.Element;
}) {
  return (
    <Collapsible>
      <CollapsibleTrigger class="disclosure-trigger">
        <ChevronRightIcon />
        <span>{props.label}</span>
        {props.badge}
      </CollapsibleTrigger>
      <CollapsiblePanel>{props.children}</CollapsiblePanel>
    </Collapsible>
  );
}

export function RetentionFields(props: {
  retention: Pick<RetentionConfig, "keepLast" | "keepDaily" | "keepWeekly" | "keepMonthly">;
  lang: Language;
  onChange: (key: "keepLast" | "keepDaily" | "keepWeekly" | "keepMonthly", value: number) => void;
}) {
  const rows = createMemo(() => {
    const isJa = props.lang === "ja";
    return [
      ["keepLast", isJa ? "直近の履歴" : "Latest snapshots", isJa ? "件" : "runs"],
      ["keepDaily", isJa ? "日次（毎日）" : "Daily", isJa ? "日分" : "days"],
      ["keepWeekly", isJa ? "週次（毎週）" : "Weekly", isJa ? "週分" : "weeks"],
      ["keepMonthly", isJa ? "月次（毎月）" : "Monthly", isJa ? "か月分" : "months"],
    ] as const;
  });

  return (
    <div class="retention-grid">
      <For each={rows()}>
        {([key, label, unit]) => (
          <Field>
            <FieldLabel>{label}</FieldLabel>
            <div class="row-compact retention-input-row">
              <Input
                type="number"
                min={0}
                max={365}
                aria-label={label}
                value={String(props.retention[key])}
                onInput={(e) => props.onChange(key, parseClampedInt(e.currentTarget.value, 365))}
                onChange={(e) => props.onChange(key, parseClampedInt(e.currentTarget.value, 365))}
              />
              <span class="retention-unit">{unit}</span>
            </div>
          </Field>
        )}
      </For>
    </div>
  );
}

export function ScheduleFields(props: {
  lang: Language;
  preset: SchedulePreset;
  customSchedule: string;
  onPresetChange: (preset: SchedulePreset) => void;
  onCustomChange: (value: string) => void;
  selectAriaLabel: string;
  label: string;
  help?: HelpSpec;
  customError?: string | null;
  customHint?: string;
  recommendedLabel?: boolean;
}) {
  const ui = (ja: string, en: string) => (props.lang === "ja" ? ja : en);
  const parsed = createMemo(() => parseScheduleExpression(props.customSchedule));
  const matchesPreset = () => parsed().preset === props.preset;
  const currentMinute = () => (matchesPreset() ? parsed().minute : "00");
  const currentHour = () => (matchesPreset() ? parsed().hour : "03");
  const currentWeekday = (): ScheduleWeekday => (matchesPreset() ? parsed().weekday : "Mon");

  const options = createMemo<ReadonlyArray<readonly [SchedulePreset, string]>>(() => [
    [
      "hourly",
      props.recommendedLabel
        ? ui("毎時（おすすめ）", "Hourly (recommended)")
        : ui("毎時", "Hourly"),
    ],
    ["daily", ui("毎日", "Daily")],
    ["weekly", ui("毎週", "Weekly")],
    ["manual", ui("手動のみ", "Manual only")],
    ["custom", ui("カスタム", "Custom")],
  ]);

  const weekdayOptions = createMemo<ReadonlyArray<readonly [ScheduleWeekday, string]>>(() => [
    ["Sun", ui("日曜", "Sun")],
    ["Mon", ui("月曜", "Mon")],
    ["Tue", ui("火曜", "Tue")],
    ["Wed", ui("水曜", "Wed")],
    ["Thu", ui("木曜", "Thu")],
    ["Fri", ui("金曜", "Fri")],
    ["Sat", ui("土曜", "Sat")],
  ]);

  const presetHint = () =>
    props.preset === "daily" || props.preset === "weekly" || props.preset === "hourly"
      ? ui(
          "スリープ中に予定時刻を過ぎた場合は次回起動時に補完実行されます。",
          "Missed runs while asleep will catch up on next wake.",
        )
      : undefined;

  return (
    <>
      <LabeledField label={props.label} help={props.help} hint={presetHint()}>
        <div class="row-compact schedule-row">
          <SelectBox
            ariaLabel={props.selectAriaLabel}
            class="schedule-preset-select"
            value={props.preset}
            options={options()}
            onChange={(v) => {
              if (
                v === "hourly" ||
                v === "daily" ||
                v === "weekly" ||
                v === "manual" ||
                v === "custom"
              ) {
                props.onPresetChange(v);
              }
            }}
          />
          <Show when={props.preset === "hourly"}>
            <div class="row-compact schedule-time-group">
              <SelectBox
                ariaLabel={ui("実行する分", "Minute")}
                class="schedule-time-select"
                value={currentMinute()}
                options={MINUTES_60}
                onChange={(minute) =>
                  props.onCustomChange(buildScheduleExpression("hourly", { minute }))
                }
              />
              <span class="schedule-time-unit">{ui("分", "min")}</span>
            </div>
          </Show>
          <Show when={props.preset === "daily"}>
            <div class="row-compact schedule-time-group">
              <SelectBox
                ariaLabel={ui("実行する時", "Hour")}
                class="schedule-time-select"
                value={currentHour()}
                options={HOURS_24}
                onChange={(hour) =>
                  props.onCustomChange(
                    buildScheduleExpression("daily", { hour, minute: currentMinute() }),
                  )
                }
              />
              <span class="schedule-time-sep" aria-hidden="true">
                :
              </span>
              <SelectBox
                ariaLabel={ui("実行する分", "Minute")}
                class="schedule-time-select"
                value={currentMinute()}
                options={MINUTES_60}
                onChange={(minute) =>
                  props.onCustomChange(
                    buildScheduleExpression("daily", { hour: currentHour(), minute }),
                  )
                }
              />
            </div>
          </Show>
          <Show when={props.preset === "weekly"}>
            <div class="row-compact schedule-time-group">
              <SelectBox
                ariaLabel={ui("実行する曜日", "Day of week")}
                class="schedule-weekday-select"
                value={currentWeekday()}
                options={weekdayOptions()}
                onChange={(day) => {
                  const weekday = normalizeWeekday(day);
                  if (weekday) {
                    props.onCustomChange(
                      buildScheduleExpression("weekly", {
                        weekday,
                        hour: currentHour(),
                        minute: currentMinute(),
                      }),
                    );
                  }
                }}
              />
              <SelectBox
                ariaLabel={ui("実行する時", "Hour")}
                class="schedule-time-select"
                value={currentHour()}
                options={HOURS_24}
                onChange={(hour) =>
                  props.onCustomChange(
                    buildScheduleExpression("weekly", {
                      weekday: currentWeekday(),
                      hour,
                      minute: currentMinute(),
                    }),
                  )
                }
              />
              <span class="schedule-time-sep" aria-hidden="true">
                :
              </span>
              <SelectBox
                ariaLabel={ui("実行する分", "Minute")}
                class="schedule-time-select"
                value={currentMinute()}
                options={MINUTES_60}
                onChange={(minute) =>
                  props.onCustomChange(
                    buildScheduleExpression("weekly", {
                      weekday: currentWeekday(),
                      hour: currentHour(),
                      minute,
                    }),
                  )
                }
              />
            </div>
          </Show>
        </div>
      </LabeledField>
      <Show when={props.preset === "custom"}>
        <LabeledField
          label={ui("カスタムスケジュール（OnCalendar 書式）", "Custom schedule (OnCalendar)")}
          error={props.customError}
          hint={props.customHint}
        >
          <Input
            aria-invalid={props.customError ? "true" : undefined}
            maxlength={INPUT_LIMITS.scheduleMaxLen}
            value={props.customSchedule}
            onInput={(e) => props.onCustomChange(e.currentTarget.value)}
            onChange={(e) => props.onCustomChange(e.currentTarget.value)}
            placeholder={ui("例：*-*-* 03:00:00", "e.g. *-*-* 03:00:00")}
          />
        </LabeledField>
      </Show>
    </>
  );
}

function OAuthErrorDetailCollapsible(props: { detail: string; lang: Language }) {
  const isJa = () => props.lang === "ja";
  const [copied, setCopied] = createSignal(false);
  let copyTimer: number | null = null;

  onCleanup(() => {
    if (copyTimer !== null) {
      window.clearTimeout(copyTimer);
      copyTimer = null;
    }
  });

  const handleCopy = () => {
    if (!navigator.clipboard?.writeText) {
      return;
    }
    void navigator.clipboard
      .writeText(props.detail)
      .then(() => {
        setCopied(true);
        if (copyTimer !== null) {
          window.clearTimeout(copyTimer);
        }
        copyTimer = window.setTimeout(() => {
          copyTimer = null;
          setCopied(false);
        }, 2000);
      })
      .catch(() => undefined);
  };

  return (
    <div class="notif-detail-wrap">
      <Collapsible class="notif-detail-collapsible">
        <div class="notif-detail-actions">
          <CollapsibleTrigger class="notif-detail-toggle">
            {(state) =>
              state.open
                ? isJa()
                  ? "詳細を隠す"
                  : "Hide details"
                : isJa()
                  ? "詳細を表示"
                  : "Show details"
            }
          </CollapsibleTrigger>
          <Button
            type="button"
            class="notif-detail-copy"
            aria-label={isJa() ? "詳細をコピー" : "Copy details"}
            onClick={handleCopy}
          >
            <Show when={copied()} fallback={<CopyIcon size={12} />}>
              <CheckIcon size={12} />
            </Show>
            <span>
              {copied() ? (isJa() ? "コピー済み" : "Copied") : isJa() ? "コピー" : "Copy"}
            </span>
          </Button>
        </div>
        <CollapsiblePanel class="notif-detail-panel">
          <pre class="field-error-detail">{props.detail}</pre>
        </CollapsiblePanel>
      </Collapsible>
    </div>
  );
}

function GDriveOAuthCard(props: { lang: Language; remoteName: string }) {
  const ui = (ja: string, en: string) => (props.lang === "ja" ? ja : en);
  const store = useKuraStore();
  const [connecting, setConnecting] = createSignal(false);
  const [oauthError, setOauthError] = createSignal<ParsedKuraError | null>(null);
  const [oauthDone, setOauthDone] = createSignal(false);
  const [clientId, setClientId] = createSignal("");
  const [clientSecret, setClientSecret] = createSignal("");

  const effectiveRemote = () => props.remoteName.trim() || "kura-gdrive";
  const isConnected = () => store().gdriveRemotes.includes(effectiveRemote());
  const indicatorState = () =>
    connecting() ? "running" : oauthError() ? "err" : isConnected() ? "ok" : "warn";

  const translate = (key: string, params?: Record<string, string>) => {
    let msg = store().dict[key] ?? embeddedCatalogs.en[key] ?? key;
    if (params) {
      for (const [k, v] of Object.entries(params)) {
        msg = msg.replaceAll(`{${k}}`, v);
      }
    }
    return msg;
  };

  const handleConnect = async () => {
    setConnecting(true);
    setOauthError(null);
    setOauthDone(false);
    try {
      const remote = effectiveRemote();
      await kuraApi.system.startGDriveOAuth(remote, clientId().trim(), clientSecret().trim());
      addStoreGDriveRemote(remote);
      setClientSecret("");
      setOauthDone(true);
    } catch (error: unknown) {
      setOauthError(
        parseKuraError(
          error,
          translate,
          ui("Google ドライブとの連携に失敗しました。", "Failed to connect Google Drive."),
        ),
      );
    } finally {
      setConnecting(false);
    }
  };

  return (
    <div class="card-nested stack" style={{ padding: "14px", gap: "10px" }}>
      <div class="row-between">
        <span class="row-compact" style={{ gap: "8px" }}>
          <StatusIndicator state={indicatorState()} />
          <strong style={{ "font-size": "13px" }}>
            {isConnected()
              ? ui(
                  `Google ドライブ連携済み（${effectiveRemote()}）`,
                  `Google Drive connected (${effectiveRemote()})`,
                )
              : ui("Google ドライブ未連携", "Google Drive not connected")}
          </strong>
        </span>
        <Button
          type="button"
          data-variant={isConnected() ? undefined : "solid"}
          disabled={connecting()}
          onClick={() => void handleConnect()}
        >
          {connecting()
            ? ui("ブラウザで認証を待機中…", "Waiting for browser sign-in…")
            : isConnected()
              ? ui("再認証する", "Re-authorize")
              : ui("Google ドライブと連携する", "Connect Google Drive")}
        </Button>
      </div>
      <p class="field-hint" style={{ margin: 0 }}>
        {isConnected()
          ? ui(
              "専用設定ファイル（rclone.conf）に認証情報が保存されています。別のアカウントへ切り替える場合は再認証してください。",
              "Credentials are stored in the isolated rclone.conf. Re-authorize to switch accounts.",
            )
          : ui(
              "ボタンを押すとブラウザが開き、Google アカウントの認証後に専用設定ファイル（rclone.conf）へ自動保存されます。",
              "Click to open your browser, sign in to Google, and save credentials to the isolated rclone.conf automatically.",
            )}
      </p>
      <Show when={oauthDone()}>
        <p class="field-hint" role="status" style={{ margin: 0, color: "var(--ok)" }}>
          {ui(
            `Google ドライブ（${effectiveRemote()}）との連携が完了しました。`,
            `Google Drive (${effectiveRemote()}) is now connected.`,
          )}
        </p>
      </Show>
      <Show when={oauthError()}>
        {(err) => (
          <div class="stack" style={{ gap: "6px" }} role="alert">
            <p class="field-error" style={{ margin: 0 }}>
              {err().summary}
            </p>
            <Show when={err().detail && err().detail !== err().summary}>
              <OAuthErrorDetailCollapsible detail={err().detail ?? ""} lang={props.lang} />
            </Show>
          </div>
        )}
      </Show>
      <DisclosureSection
        label={ui("カスタム OAuth クライアント設定（任意）", "Custom OAuth credentials (optional)")}
      >
        <div class="grid-2" style={{ "margin-top": "8px" }}>
          <LabeledField label={ui("OAuth クライアント ID", "OAuth Client ID")}>
            <Input
              value={clientId()}
              onInput={(e) => setClientId(e.currentTarget.value)}
              onChange={(e) => setClientId(e.currentTarget.value)}
              placeholder={ui("空欄の場合は既定を使用", "Leave blank for default")}
              autocomplete="off"
              spellcheck={false}
            />
          </LabeledField>
          <LabeledField label={ui("OAuth クライアントシークレット", "OAuth Client Secret")}>
            <Input
              type="password"
              value={clientSecret()}
              onInput={(e) => setClientSecret(e.currentTarget.value)}
              onChange={(e) => setClientSecret(e.currentTarget.value)}
              placeholder={ui("空欄の場合は既定を使用", "Leave blank for default")}
              autocomplete="off"
              spellcheck={false}
            />
          </LabeledField>
        </div>
      </DisclosureSection>
    </div>
  );
}

export function DestinationFields(props: {
  lang: Language;
  type: string;
  repoPath: string;
  onRepoPathChange: (v: string) => void;
  mountPoint?: string;
  onMountPointChange?: (v: string) => void;
  rcloneRemote: string;
  onRcloneRemoteChange: (v: string) => void;
  repoSubpath: string;
  onRepoSubpathChange: (v: string) => void;
  conflictError?: string | null;
  layout?: "stack" | "grid";
  showHelp?: boolean;
}) {
  const ui = (ja: string, en: string) => (props.lang === "ja" ? ja : en);
  const h = (spec: HelpSpec) => (props.showHelp ? spec : undefined);

  const gdriveInputs = () => (
    <>
      <LabeledField
        label={
          props.showHelp
            ? ui("Google ドライブ上の保存先フォルダーを入力", "Google Drive folder path")
            : ui("Google ドライブ上の保存先フォルダー", "Google Drive folder path")
        }
        help={h({
          buttonLabel: ui("Google ドライブ保存先のヘルプ", "Help for Google Drive path"),
          title: ui("Google ドライブ上の保存先", "Google Drive backup folder"),
          body: ui(
            "Google ドライブ内に作成されるバックアップ専用フォルダーのパスです。データはすべて暗号化してアップロードされます。",
            "The folder path inside your Google Drive where encrypted backup data will be stored.",
          ),
          example: "KuraBackups/personal",
        })}
      >
        <Input
          maxlength={INPUT_LIMITS.pathMaxLen}
          value={props.repoSubpath}
          onInput={(e) => props.onRepoSubpathChange(e.currentTarget.value)}
          onChange={(e) => props.onRepoSubpathChange(e.currentTarget.value)}
          placeholder={ui("例：KuraBackups/personal", "e.g. KuraBackups/personal")}
        />
      </LabeledField>
      <LabeledField
        label={ui("rclone リモート名", "rclone remote name")}
        hint={
          props.showHelp
            ? ui(
                "ローカルには保存せず、Google ドライブのみへバックアップする設定として作成されます。",
                "This plan will back up directly to Google Drive without requiring a local copy.",
              )
            : undefined
        }
        help={{
          buttonLabel: ui("rclone リモート名のヘルプ", "Help for rclone remote"),
          title: ui("rclone リモート名とは", "What is an rclone remote name?"),
          body: ui(
            "Kura が Google ドライブへ接続する際に使う認証設定の名前（専用 rclone.conf 内のセクション名）です。通常は既定の「kura-gdrive」のままで問題ありません。複数の Google アカウントを使い分けたい場合のみ別名（例：kura-gdrive-work）を付けて、下の連携ボタンから認証してください。",
            "The name of the Google Drive credential section stored in Kura's isolated rclone.conf. Keep the default 'kura-gdrive' unless you want to separate multiple Google accounts (e.g. 'kura-gdrive-work'), then authorize it below.",
          ),
          example: "kura-gdrive",
        }}
      >
        <Input
          maxlength={INPUT_LIMITS.pathMaxLen}
          value={props.rcloneRemote}
          onInput={(e) => props.onRcloneRemoteChange(e.currentTarget.value)}
          onChange={(e) => props.onRcloneRemoteChange(e.currentTarget.value)}
          placeholder={ui("例：kura-gdrive", "e.g. kura-gdrive")}
        />
      </LabeledField>
    </>
  );

  return (
    <Show
      when={props.type === "local"}
      fallback={
        <div class="stack" style={{ gap: "12px" }}>
          <Show when={props.layout === "grid"} fallback={gdriveInputs()}>
            <div class="grid-2">{gdriveInputs()}</div>
          </Show>
          <GDriveOAuthCard lang={props.lang} remoteName={props.rcloneRemote} />
        </div>
      }
    >
      <LabeledField
        label={
          props.showHelp
            ? ui("バックアップの保存先フォルダーパスを入力", "Backup destination folder path")
            : ui("保存先フォルダーパス", "Destination folder path")
        }
        help={h({
          buttonLabel: ui("保存先フォルダーのヘルプ", "Help for destination folder"),
          title: ui("保存先フォルダーとは", "Where backups are stored"),
          body: ui(
            "暗号化されたバックアップデータを保存するフォルダーです。バックアップ対象のフォルダー自身やその配下は指定できません。",
            "Any folder for encrypted backup data. It cannot be the same as or inside a source folder.",
          ),
          example: "~/Backups/kura/personal",
        })}
        error={props.conflictError}
        hint={
          props.showHelp
            ? ui(
                "パソコン内の別フォルダー、外付けドライブ、NAS など任意の場所を指定できます。",
                "Can be another folder on this computer, an external drive, or a NAS.",
              )
            : undefined
        }
      >
        <Input
          aria-invalid={props.conflictError ? "true" : undefined}
          maxlength={INPUT_LIMITS.pathMaxLen}
          value={props.repoPath}
          onInput={(e) => props.onRepoPathChange(e.currentTarget.value)}
          onChange={(e) => props.onRepoPathChange(e.currentTarget.value)}
          placeholder={ui("例：~/Backups/kura/personal", "e.g. ~/Backups/kura/personal")}
        />
      </LabeledField>
      <Show when={props.onMountPointChange}>
        <LabeledField
          label={ui(
            "接続確認パス（外付けドライブや NAS を使う場合のみ・任意）",
            "Mount check path (optional, for removable drives or NAS)",
          )}
          help={h({
            buttonLabel: ui("接続確認パスのヘルプ", "Help for mount check path"),
            title: ui("接続確認パスとは", "Preventing writes when unmounted"),
            body: ui(
              "外付けドライブや NAS の接続先パス（例：/mnt/backup）を入れておくと未接続時に安全にスキップします。",
              "If set and unmounted, backups safely skip. Leave blank for always-connected local folders.",
            ),
            example: "/mnt/backup",
          })}
        >
          <Input
            maxlength={INPUT_LIMITS.pathMaxLen}
            value={props.mountPoint ?? ""}
            onInput={(e) => props.onMountPointChange?.(e.currentTarget.value)}
            onChange={(e) => props.onMountPointChange?.(e.currentTarget.value)}
            placeholder={ui("例：/mnt/backup（不要なら空欄）", "e.g. /mnt/backup (optional)")}
          />
        </LabeledField>
      </Show>
    </Show>
  );
}

export function PasswordField(props: {
  lang: Language;
  label: string;
  help?: HelpSpec;
  value: string;
  onChange: (value: string) => void;
  showPassword: boolean;
  onToggleShow: () => void;
  autoComplete: "new-password" | "current-password";
  placeholder: string;
  error?: string | null;
  withGenerator?: boolean;
}) {
  const isJa = () => props.lang === "ja";
  const ui = (ja: string, en: string) => (isJa() ? ja : en);
  const [copied, setCopied] = createSignal(false);
  const [genOpen, setGenOpen] = createSignal(false);
  const [genOpts, setGenOpts] = createSignal<PasswordGenOptions>(DEFAULT_PASSWORD_GEN_OPTIONS);

  const charCount = () => {
    const locale = isJa() ? "ja-JP" : "en-US";
    return `${props.value.length.toLocaleString(locale)} / ${INPUT_LIMITS.passwordMaxLen.toLocaleString(locale)}`;
  };

  const renderShowToggle = (compact: boolean) => (
    <Button
      type="button"
      class={compact ? "btn-compact" : undefined}
      aria-pressed={props.showPassword ? "true" : "false"}
      aria-label={
        props.showPassword
          ? ui("パスワードを隠す", "Hide password")
          : ui("パスワードを表示", "Show password")
      }
      onClick={props.onToggleShow}
    >
      <Show when={props.showPassword} fallback={<EyeIcon size={compact ? 14 : 16} />}>
        <EyeOffIcon size={compact ? 14 : 16} />
      </Show>
      <span>{props.showPassword ? ui("隠す", "Hide") : ui("表示", "Show")}</span>
    </Button>
  );

  const generateWith = (opts: PasswordGenOptions = genOpts()) => {
    props.onChange(generateStrongPassword(opts));
    setCopied(false);
  };

  const handleCopy = async () => {
    if (!props.value || !navigator.clipboard?.writeText) {
      return;
    }
    const secret = props.value;
    try {
      await navigator.clipboard.writeText(secret);
      setCopied(true);
      scheduleClipboardClear(secret);
    } catch {
      setCopied(false);
    }
  };

  const charTypes = createMemo(
    () =>
      [
        ["uppercase", ui("大文字 (A-Z)", "Uppercase (A-Z)")],
        ["lowercase", ui("小文字 (a-z)", "Lowercase (a-z)")],
        ["digits", ui("数字 (0-9)", "Digits (0-9)")],
        ["symbols", ui("記号 (!@#$...)", "Symbols (!@#$...)")],
      ] as const,
  );

  return (
    <LabeledField label={props.label} help={props.help}>
      <Textarea
        rows={3}
        class={props.showPassword ? "password-textarea" : "password-textarea masked"}
        aria-label={ui("暗号化パスワード", "Encryption password")}
        aria-invalid={props.error ? "true" : undefined}
        maxlength={INPUT_LIMITS.passwordMaxLen}
        spellcheck={false}
        autocomplete={props.autoComplete}
        autocapitalize="off"
        autocorrect="off"
        value={props.value}
        onInput={(e) => {
          props.onChange(e.currentTarget.value);
          setCopied(false);
        }}
        onChange={(e) => {
          props.onChange(e.currentTarget.value);
          setCopied(false);
        }}
        placeholder={props.placeholder}
      />
      <Show when={props.error}>
        {(error) => (
          <p class="field-error" role="alert">
            {error()}
          </p>
        )}
      </Show>
      <Show
        when={props.withGenerator}
        fallback={
          <div class="row-between field-meta-row">
            {renderShowToggle(true)}
            <span class="field-count">{charCount()}</span>
          </div>
        }
      >
        <div class="row-between field-meta-row">
          <span class="field-hint" style={{ margin: 0 }}>
            {ui(
              "コピーしたパスワードは 45 秒後にクリップボードから自動消去されます。",
              "Copied passwords are automatically cleared from the clipboard after 45 seconds.",
            )}
          </span>
          <span class="field-count">{charCount()}</span>
        </div>
        <div class="row-compact" style={{ "margin-top": "8px" }}>
          <div class="split-btn-group">
            <Button type="button" onClick={() => generateWith()}>
              <KeyIcon /> {ui("強力なパスワードを生成", "Generate strong password")}
            </Button>
            <Popover open={genOpen()} onOpenChange={setGenOpen}>
              <PopoverTrigger
                class="split-btn-trigger"
                aria-label={ui("パスワード生成設定", "Password generator settings")}
              >
                <SlidersIcon />
              </PopoverTrigger>
              <PopoverContent
                class="gen-popover"
                side="top"
                align="start"
                sideOffset={8}
                collisionPadding={12}
              >
                <PopoverTitle>
                  {ui("パスワード生成設定", "Password generator settings")}
                </PopoverTitle>
                <div class="stack" style={{ gap: "8px" }}>
                  <div class="row-between">
                    <label for="pw-gen-length" style={{ "font-size": "13px" }}>
                      {ui("文字数", "Length")}
                    </label>
                    <strong class="mono">{genOpts().length}</strong>
                  </div>
                  <input
                    id="pw-gen-length"
                    type="range"
                    min={12}
                    max={64}
                    value={genOpts().length}
                    onInput={(e) =>
                      setGenOpts((prev) => ({ ...prev, length: Number(e.currentTarget.value) }))
                    }
                    onChange={(e) =>
                      setGenOpts((prev) => ({ ...prev, length: Number(e.currentTarget.value) }))
                    }
                  />
                  <For each={charTypes()}>
                    {([key, label]) => (
                      <CheckRow
                        checked={genOpts()[key]}
                        onChange={(checked) =>
                          setGenOpts((prev) => {
                            const n =
                              Number(prev.uppercase) +
                              Number(prev.lowercase) +
                              Number(prev.digits) +
                              Number(prev.symbols);
                            return !checked && n <= 1 ? prev : { ...prev, [key]: checked };
                          })
                        }
                      >
                        <span>{label}</span>
                      </CheckRow>
                    )}
                  </For>
                  <CheckRow
                    checked={genOpts().excludeAmbiguous}
                    onChange={(checked) =>
                      setGenOpts((prev) => ({ ...prev, excludeAmbiguous: checked }))
                    }
                  >
                    <span>
                      {ui("紛らわしい文字を省く", "Exclude ambiguous")}{" "}
                      <span class="mono" style={{ "font-size": "12px" }}>
                        (0, O, o, 1, l, I, |)
                      </span>
                    </span>
                  </CheckRow>
                  <Button
                    type="button"
                    data-variant="solid"
                    onClick={() => {
                      generateWith(genOpts());
                      setGenOpen(false);
                    }}
                  >
                    {ui("この条件で生成", "Generate now")}
                  </Button>
                </div>
              </PopoverContent>
            </Popover>
          </div>
          {renderShowToggle(false)}
          <Button type="button" disabled={!props.value} onClick={() => void handleCopy()}>
            <CopyIcon />
            {copied() ? ui("コピーしました", "Copied") : ui("コピー", "Copy")}
          </Button>
        </div>
        <p class="field-hint">
          {ui(
            "数字の 0 と英字 O、1 と l / I を見分けやすい専用フォント（Atkinson Hyperlegible Mono）で表示しています。",
            "Displayed in Atkinson Hyperlegible Mono to distinguish 0/O and 1/l/I clearly.",
          )}
        </p>
      </Show>
    </LabeledField>
  );
}
