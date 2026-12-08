import {
  AlertDialog,
  AlertDialogBackdrop,
  AlertDialogClose,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogTitle,
} from "@ui-sdk/react/alert-dialog";
import { Button } from "@ui-sdk/react/button";
import { Checkbox, CheckboxIndicator } from "@ui-sdk/react/checkbox";
import { Collapsible, CollapsiblePanel, CollapsibleTrigger } from "@ui-sdk/react/collapsible";
import { Field, FieldLabel } from "@ui-sdk/react/field";
import { Input } from "@ui-sdk/react/input";
import { Popover, PopoverContent, PopoverTitle, PopoverTrigger } from "@ui-sdk/react/popover";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectItemIndicator,
  SelectTrigger,
  SelectValue,
} from "@ui-sdk/react/select";
import { Switch, SwitchThumb } from "@ui-sdk/react/switch";
import { Textarea } from "@ui-sdk/react/textarea";
import { useCallback, useRef, useState, useSyncExternalStore } from "react";
import type { ReactNode } from "react";
import { embeddedCatalogs, kuraApi, parseKuraError } from "../api/kura";
import type { ParsedKuraError } from "../api/kura";
import { INPUT_LIMITS } from "../lib/limits";
import { DEFAULT_PASSWORD_GEN_OPTIONS, generateStrongPassword } from "../lib/passwordGenerator";
import type { PasswordGenOptions } from "../lib/passwordGenerator";
import { addStoreGDriveRemote, getKuraSnapshot, subscribeKuraStore } from "../state/kuraStore";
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
  className?: string;
  disabled?: boolean;
  triggerIcon?: ReactNode;
  contentAlign?: "start" | "center" | "end";
}) {
  const items = props.options.map(([v, label]) => ({
    value: toSelectInternal(v),
    label,
  }));
  const baseTriggerClass = props.triggerIcon
    ? "kura-select-trigger kura-select-icon-trigger"
    : "kura-select-trigger";
  const triggerClassName = props.className
    ? `${baseTriggerClass} ${props.className}`
    : baseTriggerClass;

  return (
    <Select
      items={items}
      value={toSelectInternal(props.value)}
      disabled={props.disabled}
      onValueChange={(next) => {
        if (typeof next === "string") {
          props.onChange(fromSelectInternal(next));
        }
      }}
    >
      <SelectTrigger
        className={triggerClassName}
        aria-label={props.ariaLabel}
        title={props.title}
        render={
          props.ariaLabel
            ? (triggerProps) => {
                // Prevent outer Field's aria-labelledby from overriding explicit ariaLabel on multi-control rows.
                const { "aria-labelledby": _ignored, ...rest } = triggerProps;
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
        {props.triggerIcon ? (
          props.triggerIcon
        ) : (
          <>
            <SelectValue className="kura-select-value" />
            <ChevronIcon size={14} className="kura-select-chevron" />
          </>
        )}
      </SelectTrigger>
      <SelectContent
        className="kura-select-content"
        side="bottom"
        align={props.contentAlign ?? "start"}
        sideOffset={4}
        collisionPadding={8}
      >
        {items.map((item) => (
          <SelectItem
            key={item.value}
            value={item.value}
            label={item.label}
            className="kura-select-item"
          >
            <span className="kura-select-item-label">{item.label}</span>
            <SelectItemIndicator className="kura-select-check">
              <CheckIcon size={14} />
            </SelectItemIndicator>
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

export function CheckRow(props: {
  checked: boolean;
  onChange: (checked: boolean) => void;
  children: ReactNode;
  className?: string;
  style?: React.CSSProperties;
}) {
  return (
    <label className={props.className ?? "toggle-label"} style={props.style}>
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
  children: ReactNode;
}) {
  return (
    <Field>
      <span className="row-compact field-label-row">
        <FieldLabel>{props.label}</FieldLabel>
        {props.help && <FieldHelp {...props.help} />}
      </span>
      {props.children}
      {props.error ? (
        <p className="field-error" role="alert">
          {props.error}
        </p>
      ) : (
        props.hint && <p className="field-hint">{props.hint}</p>
      )}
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
  action?: ReactNode;
}) {
  return (
    <LabeledField label={props.label} help={props.help} error={props.error}>
      <Textarea
        rows={props.rows ?? 3}
        maxLength={props.maxLength}
        aria-label={props.ariaLabel}
        value={props.value}
        onChange={(e) => props.onChange(e.target.value)}
        placeholder={props.placeholder}
      />
      {(props.hint || props.maxCount !== undefined || props.action) && (
        <div className="row-between field-meta-row">
          {props.hint && (
            <p className="field-hint" style={{ margin: 0 }}>
              {props.hint}
            </p>
          )}
          <div className="row-compact">
            {props.maxCount !== undefined && props.count !== undefined && (
              <span className={`field-count${props.count > props.maxCount ? " over" : ""}`}>
                {props.count} / {props.maxCount}
              </span>
            )}
            {props.action}
          </div>
        </div>
      )}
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
        <div className="row-compact" style={{ justifyContent: "flex-end", marginTop: 4 }}>
          <AlertDialogClose>{props.cancelLabel}</AlertDialogClose>
          <AlertDialogClose
            data-variant="solid"
            className="btn-danger-solid"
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
  children?: ReactNode;
}) {
  return (
    <div
      className={`${props.card ? "card " : ""}stack empty-state`}
      role={props.role}
      style={props.compact ? { padding: "20px 12px" } : undefined}
    >
      {props.icon !== false && <EmptyBoxIcon />}
      {props.title && <h3>{props.title}</h3>}
      {props.description && <p>{props.description}</p>}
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
    <label className="row-between setting-row">
      <span className="stack" style={{ gap: 4, minWidth: 0 }}>
        <span className="setting-row-title">{props.title}</span>
        <span className="setting-row-desc">{props.description}</span>
      </span>
      <Switch checked={props.checked} onCheckedChange={props.onCheckedChange}>
        <SwitchThumb />
      </Switch>
    </label>
  );
}

export function DisclosureSection(props: {
  label: string;
  badge?: ReactNode;
  children: ReactNode;
}) {
  return (
    <Collapsible>
      <CollapsibleTrigger className="disclosure-trigger">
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
  const isJa = props.lang === "ja";
  const rows = [
    ["keepLast", isJa ? "直近の履歴" : "Latest snapshots", isJa ? "件" : "runs"],
    ["keepDaily", isJa ? "日次（毎日）" : "Daily", isJa ? "日分" : "days"],
    ["keepWeekly", isJa ? "週次（毎週）" : "Weekly", isJa ? "週分" : "weeks"],
    ["keepMonthly", isJa ? "月次（毎月）" : "Monthly", isJa ? "か月分" : "months"],
  ] as const;
  return (
    <div className="retention-grid">
      {rows.map(([key, label, unit]) => (
        <Field key={key}>
          <FieldLabel>{label}</FieldLabel>
          <div className="row-compact retention-input-row">
            <Input
              type="number"
              min={0}
              max={365}
              aria-label={label}
              value={String(props.retention[key])}
              onChange={(e) => props.onChange(key, parseClampedInt(e.target.value, 365))}
            />
            <span className="retention-unit">{unit}</span>
          </div>
        </Field>
      ))}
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
  const parsed = parseScheduleExpression(props.customSchedule);
  const matchesPreset = parsed.preset === props.preset;
  const currentMinute = matchesPreset ? parsed.minute : "00";
  const currentHour = matchesPreset ? parsed.hour : "03";
  const currentWeekday: ScheduleWeekday = matchesPreset ? parsed.weekday : "Mon";

  const options: ReadonlyArray<readonly [SchedulePreset, string]> = [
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
  ];

  const weekdayOptions: ReadonlyArray<readonly [ScheduleWeekday, string]> = [
    ["Sun", ui("日曜", "Sun")],
    ["Mon", ui("月曜", "Mon")],
    ["Tue", ui("火曜", "Tue")],
    ["Wed", ui("水曜", "Wed")],
    ["Thu", ui("木曜", "Thu")],
    ["Fri", ui("金曜", "Fri")],
    ["Sat", ui("土曜", "Sat")],
  ];

  const presetHint =
    props.preset === "daily" || props.preset === "weekly" || props.preset === "hourly"
      ? ui(
          "スリープ中に予定時刻を過ぎた場合は次回起動時に補完実行されます。",
          "Missed runs while asleep will catch up on next wake.",
        )
      : undefined;

  return (
    <>
      <LabeledField label={props.label} help={props.help} hint={presetHint}>
        <div className="row-compact schedule-row">
          <SelectBox
            ariaLabel={props.selectAriaLabel}
            className="schedule-preset-select"
            value={props.preset}
            options={options}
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
          {props.preset === "hourly" && (
            <div className="row-compact schedule-time-group">
              <SelectBox
                ariaLabel={ui("実行する分", "Minute")}
                className="schedule-time-select"
                value={currentMinute}
                options={MINUTES_60}
                onChange={(minute) =>
                  props.onCustomChange(buildScheduleExpression("hourly", { minute }))
                }
              />
              <span className="schedule-time-unit">{ui("分", "min")}</span>
            </div>
          )}
          {props.preset === "daily" && (
            <div className="row-compact schedule-time-group">
              <SelectBox
                ariaLabel={ui("実行する時", "Hour")}
                className="schedule-time-select"
                value={currentHour}
                options={HOURS_24}
                onChange={(hour) =>
                  props.onCustomChange(
                    buildScheduleExpression("daily", { hour, minute: currentMinute }),
                  )
                }
              />
              <span className="schedule-time-sep" aria-hidden="true">
                :
              </span>
              <SelectBox
                ariaLabel={ui("実行する分", "Minute")}
                className="schedule-time-select"
                value={currentMinute}
                options={MINUTES_60}
                onChange={(minute) =>
                  props.onCustomChange(
                    buildScheduleExpression("daily", { hour: currentHour, minute }),
                  )
                }
              />
            </div>
          )}
          {props.preset === "weekly" && (
            <div className="row-compact schedule-time-group">
              <SelectBox
                ariaLabel={ui("実行する曜日", "Day of week")}
                className="schedule-weekday-select"
                value={currentWeekday}
                options={weekdayOptions}
                onChange={(day) => {
                  const weekday = normalizeWeekday(day);
                  if (weekday) {
                    props.onCustomChange(
                      buildScheduleExpression("weekly", {
                        weekday,
                        hour: currentHour,
                        minute: currentMinute,
                      }),
                    );
                  }
                }}
              />
              <SelectBox
                ariaLabel={ui("実行する時", "Hour")}
                className="schedule-time-select"
                value={currentHour}
                options={HOURS_24}
                onChange={(hour) =>
                  props.onCustomChange(
                    buildScheduleExpression("weekly", {
                      weekday: currentWeekday,
                      hour,
                      minute: currentMinute,
                    }),
                  )
                }
              />
              <span className="schedule-time-sep" aria-hidden="true">
                :
              </span>
              <SelectBox
                ariaLabel={ui("実行する分", "Minute")}
                className="schedule-time-select"
                value={currentMinute}
                options={MINUTES_60}
                onChange={(minute) =>
                  props.onCustomChange(
                    buildScheduleExpression("weekly", {
                      weekday: currentWeekday,
                      hour: currentHour,
                      minute,
                    }),
                  )
                }
              />
            </div>
          )}
        </div>
      </LabeledField>
      {props.preset === "custom" && (
        <LabeledField
          label={ui("カスタムスケジュール（OnCalendar 書式）", "Custom schedule (OnCalendar)")}
          error={props.customError}
          hint={props.customHint}
        >
          <Input
            aria-invalid={Boolean(props.customError) || undefined}
            maxLength={INPUT_LIMITS.scheduleMaxLen}
            value={props.customSchedule}
            onChange={(e) => props.onCustomChange(e.target.value)}
            placeholder={ui("例：*-*-* 03:00:00", "e.g. *-*-* 03:00:00")}
          />
        </LabeledField>
      )}
    </>
  );
}

function OAuthErrorDetailCollapsible({ detail, lang }: { detail: string; lang: Language }) {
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
      <Collapsible className="notif-detail-collapsible">
        <div className="notif-detail-actions">
          <CollapsibleTrigger className="notif-detail-toggle">
            {(state) =>
              state.open
                ? isJa
                  ? "詳細を隠す"
                  : "Hide details"
                : isJa
                  ? "詳細を表示"
                  : "Show details"
            }
          </CollapsibleTrigger>
          <Button
            type="button"
            className="notif-detail-copy"
            aria-label={isJa ? "詳細をコピー" : "Copy details"}
            onClick={handleCopy}
          >
            {copied ? <CheckIcon size={12} /> : <CopyIcon size={12} />}
            <span>{copied ? (isJa ? "コピー済み" : "Copied") : isJa ? "コピー" : "Copy"}</span>
          </Button>
        </div>
        <CollapsiblePanel className="notif-detail-panel">
          <pre className="field-error-detail">{detail}</pre>
        </CollapsiblePanel>
      </Collapsible>
    </div>
  );
}

function GDriveOAuthCard(props: { lang: Language; remoteName: string }) {
  const ui = (ja: string, en: string) => (props.lang === "ja" ? ja : en);
  const store = useSyncExternalStore(subscribeKuraStore, getKuraSnapshot);
  const [connecting, setConnecting] = useState(false);
  const [oauthError, setOauthError] = useState<ParsedKuraError | null>(null);
  const [oauthDone, setOauthDone] = useState(false);
  const [clientId, setClientId] = useState("");
  const [clientSecret, setClientSecret] = useState("");

  const effectiveRemote = props.remoteName.trim() || "kura-gdrive";
  const isConnected = store.gdriveRemotes.includes(effectiveRemote);
  const indicatorState = connecting ? "running" : oauthError ? "err" : isConnected ? "ok" : "warn";

  const translate = (key: string, params?: Record<string, string>) => {
    let msg = store.dict[key] ?? embeddedCatalogs.en[key] ?? key;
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
      await kuraApi.system.startGDriveOAuth(effectiveRemote, clientId.trim(), clientSecret.trim());
      addStoreGDriveRemote(effectiveRemote);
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
    <div className="card-nested stack" style={{ padding: 14, gap: 10 }}>
      <div className="row-between">
        <span className="row-compact" style={{ gap: 8 }}>
          <StatusIndicator state={indicatorState} />
          <strong style={{ fontSize: 13 }}>
            {isConnected
              ? ui(
                  `Google ドライブ連携済み（${effectiveRemote}）`,
                  `Google Drive connected (${effectiveRemote})`,
                )
              : ui("Google ドライブ未連携", "Google Drive not connected")}
          </strong>
        </span>
        <Button
          type="button"
          data-variant={isConnected ? undefined : "solid"}
          disabled={connecting}
          onClick={() => void handleConnect()}
        >
          {connecting
            ? ui("ブラウザで認証を待機中…", "Waiting for browser sign-in…")
            : isConnected
              ? ui("再認証する", "Re-authorize")
              : ui("Google ドライブと連携する", "Connect Google Drive")}
        </Button>
      </div>
      <p className="field-hint" style={{ margin: 0 }}>
        {isConnected
          ? ui(
              "専用設定ファイル（rclone.conf）に認証情報が保存されています。別のアカウントへ切り替える場合は再認証してください。",
              "Credentials are stored in the isolated rclone.conf. Re-authorize to switch accounts.",
            )
          : ui(
              "ボタンを押すとブラウザが開き、Google アカウントの認証後に専用設定ファイル（rclone.conf）へ自動保存されます。",
              "Click to open your browser, sign in to Google, and save credentials to the isolated rclone.conf automatically.",
            )}
      </p>
      {oauthDone && (
        <p className="field-hint" role="status" style={{ margin: 0, color: "var(--ok)" }}>
          {ui(
            `Google ドライブ（${effectiveRemote}）との連携が完了しました。`,
            `Google Drive (${effectiveRemote}) is now connected.`,
          )}
        </p>
      )}
      {oauthError && (
        <div className="stack" style={{ gap: 6 }} role="alert">
          <p className="field-error" style={{ margin: 0 }}>
            {oauthError.summary}
          </p>
          {oauthError.detail && oauthError.detail !== oauthError.summary && (
            <OAuthErrorDetailCollapsible detail={oauthError.detail} lang={props.lang} />
          )}
        </div>
      )}
      <DisclosureSection
        label={ui("カスタム OAuth クライアント設定（任意）", "Custom OAuth credentials (optional)")}
      >
        <div className="grid-2" style={{ marginTop: 8 }}>
          <LabeledField label={ui("OAuth クライアント ID", "OAuth Client ID")}>
            <Input
              value={clientId}
              onChange={(e) => setClientId(e.target.value)}
              placeholder={ui("空欄の場合は既定を使用", "Leave blank for default")}
              autoComplete="off"
              spellCheck={false}
            />
          </LabeledField>
          <LabeledField label={ui("OAuth クライアントシークレット", "OAuth Client Secret")}>
            <Input
              type="password"
              value={clientSecret}
              onChange={(e) => setClientSecret(e.target.value)}
              placeholder={ui("空欄の場合は既定を使用", "Leave blank for default")}
              autoComplete="off"
              spellCheck={false}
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

  if (props.type === "local") {
    return (
      <>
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
            aria-invalid={Boolean(props.conflictError) || undefined}
            maxLength={INPUT_LIMITS.pathMaxLen}
            value={props.repoPath}
            onChange={(e) => props.onRepoPathChange(e.target.value)}
            placeholder={ui("例：~/Backups/kura/personal", "e.g. ~/Backups/kura/personal")}
          />
        </LabeledField>
        {props.onMountPointChange && (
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
              maxLength={INPUT_LIMITS.pathMaxLen}
              value={props.mountPoint ?? ""}
              onChange={(e) => props.onMountPointChange?.(e.target.value)}
              placeholder={ui("例：/mnt/backup（不要なら空欄）", "e.g. /mnt/backup (optional)")}
            />
          </LabeledField>
        )}
      </>
    );
  }

  const gdriveInputs = (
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
          maxLength={INPUT_LIMITS.pathMaxLen}
          value={props.repoSubpath}
          onChange={(e) => props.onRepoSubpathChange(e.target.value)}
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
          maxLength={INPUT_LIMITS.pathMaxLen}
          value={props.rcloneRemote}
          onChange={(e) => props.onRcloneRemoteChange(e.target.value)}
          placeholder={ui("例：kura-gdrive", "e.g. kura-gdrive")}
        />
      </LabeledField>
    </>
  );

  return (
    <div className="stack" style={{ gap: 12 }}>
      {props.layout === "grid" ? <div className="grid-2">{gdriveInputs}</div> : gdriveInputs}
      <GDriveOAuthCard lang={props.lang} remoteName={props.rcloneRemote} />
    </div>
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
  const isJa = props.lang === "ja";
  const ui = (ja: string, en: string) => (isJa ? ja : en);
  const [copied, setCopied] = useState(false);
  const [genOpen, setGenOpen] = useState(false);
  const [genOpts, setGenOpts] = useState<PasswordGenOptions>(DEFAULT_PASSWORD_GEN_OPTIONS);

  const locale = isJa ? "ja-JP" : "en-US";
  const charCount = `${props.value.length.toLocaleString(locale)} / ${INPUT_LIMITS.passwordMaxLen.toLocaleString(locale)}`;
  const showToggle = (compact: boolean) => (
    <Button
      type="button"
      className={compact ? "btn-compact" : undefined}
      aria-pressed={props.showPassword}
      aria-label={
        props.showPassword
          ? ui("パスワードを隠す", "Hide password")
          : ui("パスワードを表示", "Show password")
      }
      onClick={props.onToggleShow}
    >
      {props.showPassword ? (
        <EyeOffIcon size={compact ? 14 : 16} />
      ) : (
        <EyeIcon size={compact ? 14 : 16} />
      )}
      <span>{props.showPassword ? ui("隠す", "Hide") : ui("表示", "Show")}</span>
    </Button>
  );

  const generateWith = (opts: PasswordGenOptions = genOpts) => {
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

  const charTypes = [
    ["uppercase", ui("大文字 (A-Z)", "Uppercase (A-Z)")],
    ["lowercase", ui("小文字 (a-z)", "Lowercase (a-z)")],
    ["digits", ui("数字 (0-9)", "Digits (0-9)")],
    ["symbols", ui("記号 (!@#$...)", "Symbols (!@#$...)")],
  ] as const;

  return (
    <LabeledField label={props.label} help={props.help}>
      <Textarea
        rows={3}
        className={props.showPassword ? "password-textarea" : "password-textarea masked"}
        aria-label={ui("暗号化パスワード", "Encryption password")}
        aria-invalid={Boolean(props.error) || undefined}
        maxLength={INPUT_LIMITS.passwordMaxLen}
        spellCheck={false}
        autoComplete={props.autoComplete}
        autoCapitalize="off"
        autoCorrect="off"
        value={props.value}
        onChange={(e) => {
          props.onChange(e.target.value);
          setCopied(false);
        }}
        placeholder={props.placeholder}
      />
      {props.error && (
        <p className="field-error" role="alert">
          {props.error}
        </p>
      )}
      {props.withGenerator ? (
        <>
          <div className="row-between field-meta-row">
            <span className="field-hint" style={{ margin: 0 }}>
              {ui(
                "コピーしたパスワードは 45 秒後にクリップボードから自動消去されます。",
                "Copied passwords are automatically cleared from the clipboard after 45 seconds.",
              )}
            </span>
            <span className="field-count">{charCount}</span>
          </div>
          <div className="row-compact" style={{ marginTop: 8 }}>
            <div className="split-btn-group">
              <Button type="button" onClick={() => generateWith()}>
                <KeyIcon /> {ui("強力なパスワードを生成", "Generate strong password")}
              </Button>
              <Popover open={genOpen} onOpenChange={setGenOpen}>
                <PopoverTrigger
                  className="split-btn-trigger"
                  aria-label={ui("パスワード生成設定", "Password generator settings")}
                >
                  <SlidersIcon />
                </PopoverTrigger>
                <PopoverContent
                  className="gen-popover"
                  side="top"
                  align="start"
                  sideOffset={8}
                  collisionPadding={12}
                >
                  <PopoverTitle>
                    {ui("パスワード生成設定", "Password generator settings")}
                  </PopoverTitle>
                  <div className="stack" style={{ gap: 8 }}>
                    <div className="row-between">
                      <label htmlFor="pw-gen-length" style={{ fontSize: 13 }}>
                        {ui("文字数", "Length")}
                      </label>
                      <strong className="mono">{genOpts.length}</strong>
                    </div>
                    <input
                      id="pw-gen-length"
                      type="range"
                      min={12}
                      max={64}
                      value={genOpts.length}
                      onChange={(e) =>
                        setGenOpts((prev) => ({ ...prev, length: Number(e.target.value) }))
                      }
                    />
                    {charTypes.map(([key, label]) => (
                      <CheckRow
                        key={key}
                        checked={genOpts[key]}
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
                    ))}
                    <CheckRow
                      checked={genOpts.excludeAmbiguous}
                      onChange={(checked) =>
                        setGenOpts((prev) => ({ ...prev, excludeAmbiguous: checked }))
                      }
                    >
                      <span>
                        {ui("紛らわしい文字を省く", "Exclude ambiguous")}{" "}
                        <span className="mono" style={{ fontSize: 12 }}>
                          (0, O, o, 1, l, I, |)
                        </span>
                      </span>
                    </CheckRow>
                    <Button
                      type="button"
                      data-variant="solid"
                      onClick={() => {
                        generateWith(genOpts);
                        setGenOpen(false);
                      }}
                    >
                      {ui("この条件で生成", "Generate now")}
                    </Button>
                  </div>
                </PopoverContent>
              </Popover>
            </div>
            {showToggle(false)}
            <Button type="button" disabled={!props.value} onClick={() => void handleCopy()}>
              <CopyIcon />
              {copied ? ui("コピーしました", "Copied") : ui("コピー", "Copy")}
            </Button>
          </div>
          <p className="field-hint">
            {ui(
              "数字の 0 と英字 O、1 と l / I を見分けやすい専用フォント（Atkinson Hyperlegible Mono）で表示しています。",
              "Displayed in Atkinson Hyperlegible Mono to distinguish 0/O and 1/l/I clearly.",
            )}
          </p>
        </>
      ) : (
        <div className="row-between field-meta-row">
          {showToggle(true)}
          <span className="field-count">{charCount}</span>
        </div>
      )}
    </LabeledField>
  );
}
