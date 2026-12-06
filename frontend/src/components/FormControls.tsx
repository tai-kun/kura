import { kuraApi } from "../api/kura";
import { addStoreGDriveRemote, getKuraSnapshot, subscribeKuraStore } from "../state/kuraStore";
import { useState, useSyncExternalStore } from "react";
import type { ReactNode } from "react";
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
import { Switch, SwitchThumb } from "@ui-sdk/react/switch";
import { Textarea } from "@ui-sdk/react/textarea";
import { INPUT_LIMITS } from "../lib/limits";
import { DEFAULT_PASSWORD_GEN_OPTIONS, generateStrongPassword } from "../lib/passwordGenerator";
import type { PasswordGenOptions } from "../lib/passwordGenerator";
import type { Language, RetentionConfig } from "../types/kura";
import { FieldHelp } from "./FieldHelp";
import {
  ChevronIcon,
  CopyIcon,
  EmptyBoxIcon,
  EyeIcon,
  EyeOffIcon,
  KeyIcon,
  SlidersIcon,
} from "./Icons";

export interface HelpSpec {
  buttonLabel: string;
  title: string;
  body: string;
  example?: string;
}

export type SchedulePreset = "hourly" | "daily" | "weekly" | "manual" | "custom";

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

export function detectSchedulePreset(schedule: string): SchedulePreset {
  const s = schedule.trim();
  return s === "" ? "manual" : s === "hourly" || s === "daily" || s === "weekly" ? s : "custom";
}

export function parseClampedInt(raw: string, max: number): number {
  const n = Number.parseInt(raw, 10);
  return Number.isNaN(n) || n < 0 ? 0 : Math.min(max, n);
}

export function SelectBox(props: {
  ariaLabel?: string;
  value: string;
  onChange: (value: string) => void;
  options: ReadonlyArray<readonly [string, string]>;
}) {
  return (
    <select
      className="native-select"
      aria-label={props.ariaLabel}
      value={props.value}
      onChange={(e) => props.onChange(e.target.value)}
    >
      {props.options.map(([v, label]) => (
        <option key={v} value={v}>
          {label}
        </option>
      ))}
    </select>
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
        <ChevronIcon />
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
  const options: ReadonlyArray<readonly [SchedulePreset, string]> = [
    [
      "hourly",
      props.recommendedLabel
        ? ui("毎時（毎時 00 分・おすすめ）", "Hourly (at :00, recommended)")
        : ui("毎時（毎時 00 分）", "Hourly (at :00)"),
    ],
    ["daily", ui("毎日（0:00 / スリープ時は次回起動時）", "Daily (00:00, or on next wake)")],
    [
      "weekly",
      ui("毎週（月曜 0:00 / スリープ時は次回起動時）", "Weekly (Mon 00:00, or on next wake)"),
    ],
    ["manual", ui("手動のみ（自動実行しない）", "Manual only (no auto schedule)")],
    ["custom", ui("カスタム（OnCalendar 書式）", "Custom (OnCalendar)")],
  ];
  const presetHint =
    props.preset === "daily" || props.preset === "weekly" || props.preset === "hourly"
      ? ui(
          "時刻を指定したい場合は「カスタム」を選んでください（例：*-*-* 03:00:00）。macOS では間隔実行、Windows では登録時刻での実行になります。",
          "Choose 'Custom' to set a specific time (e.g. *-*-* 03:00:00). On macOS it runs on an interval; on Windows it runs at the registration time.",
        )
      : undefined;
  return (
    <>
      <LabeledField label={props.label} help={props.help} hint={presetHint}>
        <SelectBox
          ariaLabel={props.selectAriaLabel}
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

function GDriveOAuthCard(props: { lang: Language; remoteName: string }) {
  const ui = (ja: string, en: string) => (props.lang === "ja" ? ja : en);
  const store = useSyncExternalStore(subscribeKuraStore, getKuraSnapshot);
  const [connecting, setConnecting] = useState(false);
  const [oauthError, setOauthError] = useState<string | null>(null);
  const [oauthDone, setOauthDone] = useState(false);
  const [clientId, setClientId] = useState("");
  const [clientSecret, setClientSecret] = useState("");

  const effectiveRemote = props.remoteName.trim() || "kura-gdrive";
  const isConnected = store.gdriveRemotes.includes(effectiveRemote);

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
      setOauthError(error instanceof Error ? error.message : String(error));
    } finally {
      setConnecting(false);
    }
  };

  return (
    <div className="card-nested stack" style={{ padding: 14, gap: 10 }}>
      <div className="row-between">
        <span className="row-compact" style={{ gap: 8 }}>
          <span className={`dot ${isConnected ? "ok" : "warn"}`} aria-hidden="true" />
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
        <p className="field-error" role="alert" style={{ margin: 0 }}>
          {oauthError}
        </p>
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
