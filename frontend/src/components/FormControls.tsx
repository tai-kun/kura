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
import { For, Show, createMemo, createSignal, createUniqueId, omit, onCleanup } from "solid-js";
import { embeddedCatalogs, kuraApi, parseKuraError } from "../api/kura";
import type { ParsedKuraError } from "../api/kura";
import { intlLocale, tLang } from "../lib/i18n";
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
  checkboxOnly?: boolean;
}) {
  const labelId = createUniqueId();
  return (
    <Show
      when={props.checkboxOnly}
      fallback={
        <label class={props.class ?? "toggle-label"} style={props.style}>
          <Checkbox checked={props.checked} onCheckedChange={(c) => props.onChange(c === true)}>
            <CheckboxIndicator />
          </Checkbox>
          {props.children}
        </label>
      }
    >
      <div class={`${props.class ?? "toggle-label"} checkbox-only`} style={props.style}>
        <Checkbox
          aria-labelledby={labelId}
          checked={props.checked}
          onCheckedChange={(c) => props.onChange(c === true)}
        >
          <CheckboxIndicator />
        </Checkbox>
        <span id={labelId}>{props.children}</span>
      </div>
    </Show>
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
        class="line-list-textarea"
        rows={props.rows ?? 3}
        maxlength={props.maxLength}
        aria-label={props.ariaLabel}
        value={props.value}
        onValueChange={props.onChange}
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

function RetentionNumberInput(props: {
  label: string;
  value: number;
  onChange: (value: number) => void;
}) {
  const [draft, setDraft] = createSignal(() => String(props.value));

  const handleInput = (value: string) => {
    setDraft(value);
    if (value.trim() !== "") {
      props.onChange(parseClampedInt(value, 365));
    }
  };

  const handleBlur = (value: string) => {
    const next = parseClampedInt(value, 365);
    setDraft(String(next));
    props.onChange(next);
  };

  return (
    <Input
      type="number"
      min={0}
      max={365}
      aria-label={props.label}
      value={draft()}
      onValueChange={handleInput}
      onChange={(e) => handleInput(e.currentTarget.value)}
      onBlur={(e) => handleBlur(e.currentTarget.value)}
    />
  );
}

export function RetentionFields(props: {
  retention: Pick<RetentionConfig, "keepLast" | "keepDaily" | "keepWeekly" | "keepMonthly">;
  lang: Language;
  onChange: (key: "keepLast" | "keepDaily" | "keepWeekly" | "keepMonthly", value: number) => void;
}) {
  const t = (key: string) => tLang(props.lang, key);
  const rows = createMemo(
    () =>
      [
        ["keepLast", t("retention.latest"), t("retention.unit.runs")],
        ["keepDaily", t("retention.daily"), t("retention.unit.days")],
        ["keepWeekly", t("retention.weekly"), t("retention.unit.weeks")],
        ["keepMonthly", t("retention.monthly"), t("retention.unit.months")],
      ] as const,
  );

  return (
    <div class="retention-grid">
      <For each={rows()}>
        {([key, label, unit]) => (
          <Field>
            <FieldLabel>{label}</FieldLabel>
            <div class="row-compact retention-input-row">
              <RetentionNumberInput
                label={label}
                value={props.retention[key]}
                onChange={(value) => props.onChange(key, value)}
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
  const t = (key: string) => tLang(props.lang, key);
  const parsed = createMemo(() => parseScheduleExpression(props.customSchedule));
  const matchesPreset = () => parsed().preset === props.preset;
  const currentMinute = () => (matchesPreset() ? parsed().minute : "00");
  const currentHour = () => (matchesPreset() ? parsed().hour : "03");
  const currentWeekday = (): ScheduleWeekday => (matchesPreset() ? parsed().weekday : "Mon");

  const options = createMemo<ReadonlyArray<readonly [SchedulePreset, string]>>(() => [
    ["hourly", props.recommendedLabel ? t("schedule.hourly_recommended") : t("schedule.hourly")],
    ["daily", t("schedule.daily_preset")],
    ["weekly", t("schedule.weekly_preset")],
    ["manual", t("schedule.manual")],
    ["custom", t("schedule.custom")],
  ]);

  const weekdayOptions = createMemo<ReadonlyArray<readonly [ScheduleWeekday, string]>>(() => [
    ["Sun", t("weekday.sun")],
    ["Mon", t("weekday.mon")],
    ["Tue", t("weekday.tue")],
    ["Wed", t("weekday.wed")],
    ["Thu", t("weekday.thu")],
    ["Fri", t("weekday.fri")],
    ["Sat", t("weekday.sat")],
  ]);

  const presetHint = () =>
    props.preset === "hourly" || props.preset === "daily" || props.preset === "weekly"
      ? t("schedule.wakeup_hint")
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
                ariaLabel={t("schedule.select_minute")}
                class="schedule-time-select"
                value={currentMinute()}
                options={MINUTES_60}
                onChange={(minute) =>
                  props.onCustomChange(buildScheduleExpression("hourly", { minute }))
                }
              />
              <span class="schedule-time-unit">{t("schedule.unit_minute")}</span>
            </div>
          </Show>
          <Show when={props.preset === "daily"}>
            <div class="row-compact schedule-time-group">
              <SelectBox
                ariaLabel={t("schedule.select_hour")}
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
                ariaLabel={t("schedule.select_minute")}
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
                ariaLabel={t("schedule.select_weekday")}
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
                ariaLabel={t("schedule.select_hour")}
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
                ariaLabel={t("schedule.select_minute")}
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
          label={t("schedule.custom_label")}
          error={props.customError}
          hint={props.customHint}
        >
          <Input
            aria-invalid={props.customError ? "true" : undefined}
            maxlength={INPUT_LIMITS.scheduleMaxLen}
            value={props.customSchedule}
            onValueChange={props.onCustomChange}
            onChange={(e) => props.onCustomChange(e.currentTarget.value)}
            placeholder={t("schedule.custom_placeholder")}
          />
        </LabeledField>
      </Show>
    </>
  );
}

function OAuthErrorDetailCollapsible(props: { detail: string; lang: Language }) {
  const t = (key: string) => tLang(props.lang, key);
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
            {(state) => (state.open ? t("common.hide_details") : t("common.show_details"))}
          </CollapsibleTrigger>
          <Button
            type="button"
            class="notif-detail-copy"
            aria-label={t("common.copy_details")}
            onClick={handleCopy}
          >
            <Show when={copied()} fallback={<CopyIcon size={12} />}>
              <CheckIcon size={12} />
            </Show>
            <span>{copied() ? t("common.copied") : t("common.copy")}</span>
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
  const t = (key: string, params?: Record<string, string | number>) =>
    tLang(props.lang, key, params);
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
      setOauthError(parseKuraError(error, translate, t("dest.gdrive.oauth_failed")));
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
              ? t("dest.gdrive.connected", { remote: effectiveRemote() })
              : t("dest.gdrive.not_connected")}
          </strong>
        </span>
        <Button
          type="button"
          data-variant={isConnected() ? undefined : "solid"}
          disabled={connecting()}
          onClick={() => void handleConnect()}
        >
          {connecting()
            ? t("dest.gdrive.waiting_auth")
            : isConnected()
              ? t("dest.gdrive.reauthorize")
              : t("dest.gdrive.connect")}
        </Button>
      </div>
      <p class="field-hint" style={{ margin: 0 }}>
        {isConnected() ? t("dest.gdrive.connected_hint") : t("dest.gdrive.not_connected_hint")}
      </p>
      <Show when={oauthDone()}>
        <p class="field-hint" role="status" style={{ margin: 0, color: "var(--ok)" }}>
          {t("dest.gdrive.connected_success", { remote: effectiveRemote() })}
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
      <DisclosureSection label={t("dest.gdrive.custom_oauth")}>
        <div class="grid-2" style={{ "margin-top": "8px" }}>
          <LabeledField label={t("dest.gdrive.client_id")}>
            <Input
              value={clientId()}
              onValueChange={setClientId}
              onChange={(e) => setClientId(e.currentTarget.value)}
              placeholder={t("dest.gdrive.blank_for_default")}
              autocomplete="off"
              spellcheck={false}
            />
          </LabeledField>
          <LabeledField label={t("dest.gdrive.client_secret")}>
            <Input
              type="password"
              value={clientSecret()}
              onValueChange={setClientSecret}
              onChange={(e) => setClientSecret(e.currentTarget.value)}
              placeholder={t("dest.gdrive.blank_for_default")}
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
  const t = (key: string) => tLang(props.lang, key);
  const h = (spec: HelpSpec) => (props.showHelp ? spec : undefined);

  const gdriveInputs = () => (
    <>
      <LabeledField
        label={
          props.showHelp ? t("dest.gdrive.folder_label_wizard") : t("dest.gdrive.folder_label")
        }
        help={h({
          buttonLabel: t("dest.gdrive.folder_help_btn"),
          title: t("dest.gdrive.folder_help_title"),
          body: t("dest.gdrive.folder_help_body"),
          example: "KuraBackups/personal",
        })}
      >
        <Input
          maxlength={INPUT_LIMITS.pathMaxLen}
          value={props.repoSubpath}
          onValueChange={props.onRepoSubpathChange}
          onChange={(e) => props.onRepoSubpathChange(e.currentTarget.value)}
          placeholder={t("dest.gdrive.folder_placeholder")}
        />
      </LabeledField>
      <LabeledField
        label={t("dest.gdrive.remote_label")}
        hint={props.showHelp ? t("dest.gdrive.remote_wizard_hint") : undefined}
        help={{
          buttonLabel: t("dest.gdrive.remote_help_btn"),
          title: t("dest.gdrive.remote_help_title"),
          body: t("dest.gdrive.remote_help_body"),
          example: "kura-gdrive",
        }}
      >
        <Input
          maxlength={INPUT_LIMITS.pathMaxLen}
          value={props.rcloneRemote}
          onValueChange={props.onRcloneRemoteChange}
          onChange={(e) => props.onRcloneRemoteChange(e.currentTarget.value)}
          placeholder={t("dest.gdrive.remote_placeholder")}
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
        label={props.showHelp ? t("dest.local.folder_label_wizard") : t("dest.local.folder_label")}
        help={h({
          buttonLabel: t("dest.local.folder_help_btn"),
          title: t("dest.local.folder_help_title"),
          body: t("dest.local.folder_help_body"),
          example: "~/Backups/kura/personal",
        })}
        error={props.conflictError}
        hint={props.showHelp ? t("dest.local.folder_wizard_hint") : undefined}
      >
        <Input
          aria-invalid={props.conflictError ? "true" : undefined}
          maxlength={INPUT_LIMITS.pathMaxLen}
          value={props.repoPath}
          onValueChange={props.onRepoPathChange}
          onChange={(e) => props.onRepoPathChange(e.currentTarget.value)}
          placeholder={t("dest.local.folder_placeholder")}
        />
      </LabeledField>
      <Show when={props.onMountPointChange}>
        <LabeledField
          label={t("dest.local.mount_label")}
          help={h({
            buttonLabel: t("dest.local.mount_help_btn"),
            title: t("dest.local.mount_help_title"),
            body: t("dest.local.mount_help_body"),
            example: "/mnt/backup",
          })}
        >
          <Input
            maxlength={INPUT_LIMITS.pathMaxLen}
            value={props.mountPoint ?? ""}
            onValueChange={(value) => props.onMountPointChange?.(value)}
            onChange={(e) => props.onMountPointChange?.(e.currentTarget.value)}
            placeholder={t("target.field.mount_point_placeholder")}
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
  const t = (key: string) => tLang(props.lang, key);
  const [copied, setCopied] = createSignal(false);
  const [genOpen, setGenOpen] = createSignal(false);
  const [genOpts, setGenOpts] = createSignal<PasswordGenOptions>(DEFAULT_PASSWORD_GEN_OPTIONS);

  const charCount = () => {
    const locale = intlLocale(props.lang);
    return `${props.value.length.toLocaleString(locale)} / ${INPUT_LIMITS.passwordMaxLen.toLocaleString(locale)}`;
  };

  const renderShowToggle = (compact: boolean) => (
    <Button
      type="button"
      class={compact ? "btn-compact" : undefined}
      aria-pressed={props.showPassword ? "true" : "false"}
      aria-label={props.showPassword ? t("password.hide_aria") : t("password.show_aria")}
      onClick={props.onToggleShow}
    >
      <Show when={props.showPassword} fallback={<EyeIcon size={compact ? 14 : 16} />}>
        <EyeOffIcon size={compact ? 14 : 16} />
      </Show>
      <span>{props.showPassword ? t("common.hide") : t("common.show")}</span>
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
        ["uppercase", t("password.uppercase")],
        ["lowercase", t("password.lowercase")],
        ["digits", t("password.digits")],
        ["symbols", t("password.symbols")],
      ] as const,
  );

  return (
    <LabeledField label={props.label} help={props.help}>
      <Textarea
        rows={3}
        class={props.showPassword ? "password-textarea" : "password-textarea masked"}
        aria-label={t("password.aria")}
        aria-invalid={props.error ? "true" : undefined}
        maxlength={INPUT_LIMITS.passwordMaxLen}
        spellcheck={false}
        autocomplete={props.autoComplete}
        autocapitalize="off"
        autocorrect="off"
        value={props.value}
        onValueChange={(value) => {
          props.onChange(value);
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
            {t("password.clipboard_notice")}
          </span>
          <span class="field-count">{charCount()}</span>
        </div>
        <div class="row-compact" style={{ "margin-top": "8px" }}>
          <div class="split-btn-group">
            <Button type="button" onClick={() => generateWith()}>
              <KeyIcon /> {t("password.generate")}
            </Button>
            <Popover open={genOpen()} onOpenChange={setGenOpen}>
              <PopoverTrigger
                class="split-btn-trigger"
                aria-label={t("password.generator_settings")}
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
                <PopoverTitle>{t("password.generator_settings")}</PopoverTitle>
                <div class="stack" style={{ gap: "8px" }}>
                  <div class="row-between">
                    <label for="pw-gen-length" style={{ "font-size": "13px" }}>
                      {t("password.length")}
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
                      {t("password.exclude_ambiguous")}{" "}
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
                    {t("password.generate_now")}
                  </Button>
                </div>
              </PopoverContent>
            </Popover>
          </div>
          {renderShowToggle(false)}
          <Button type="button" disabled={!props.value} onClick={() => void handleCopy()}>
            <CopyIcon />
            {copied() ? t("common.copied_done") : t("common.copy")}
          </Button>
        </div>
        <p class="field-hint">{t("password.font_hint")}</p>
      </Show>
    </LabeledField>
  );
}
