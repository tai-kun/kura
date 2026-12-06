import { useState } from "react";
import { Button } from "@ui-sdk/react/button";
import { Checkbox, CheckboxIndicator } from "@ui-sdk/react/checkbox";
import { Collapsible, CollapsiblePanel, CollapsibleTrigger } from "@ui-sdk/react/collapsible";
import {
  Dialog,
  DialogBackdrop,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogTitle,
} from "@ui-sdk/react/dialog";
import { Field, FieldLabel } from "@ui-sdk/react/field";
import { Input } from "@ui-sdk/react/input";
import { Popover, PopoverContent, PopoverTitle, PopoverTrigger } from "@ui-sdk/react/popover";
import { Textarea } from "@ui-sdk/react/textarea";
import { createDefaultProfile } from "../api/kura";
import {
  BUILTIN_DEFAULT_EXCLUDE_PATTERNS,
  INPUT_LIMITS,
  parseConfigLines,
  validateLineItems,
  validateTextareaRawSize,
} from "../lib/limits";
import {
  DEFAULT_PASSWORD_GEN_OPTIONS,
  generateStrongPassword,
  isSameOrSubpath,
} from "../lib/passwordGenerator";
import type { PasswordGenOptions } from "../lib/passwordGenerator";
import type { Language, PresetFolder, Profile, TargetMode } from "../types/kura";
import { FieldHelp } from "./FieldHelp";
import {
  CheckIcon,
  ChevronIcon,
  CopyIcon,
  EyeIcon,
  EyeOffIcon,
  KeyIcon,
  SlidersIcon,
} from "./Icons";

interface StepperProps {
  steps: ReadonlyArray<string>;
  currentStep: number;
  onSelectStep: (idx: number) => void;
}

function HorizontalStepper({ steps, currentStep, onSelectStep }: StepperProps) {
  return (
    <nav className="stepper" aria-label="Setup steps">
      {steps.map((label, idx) => {
        const isDone = idx < currentStep;
        const isActive = idx === currentStep;
        return (
          <span key={label} style={{ display: "inline-flex", alignItems: "center", gap: 4 }}>
            <button
              type="button"
              className={`stepper-item${isActive ? " active" : ""}${isDone ? " done" : ""}`}
              aria-current={isActive ? "step" : undefined}
              disabled={idx > currentStep}
              onClick={() => {
                if (idx <= currentStep) {
                  onSelectStep(idx);
                }
              }}
            >
              <span className="stepper-badge">{isDone ? <CheckIcon size={12} /> : idx + 1}</span>
              <span>{label}</span>
            </button>
            {idx < steps.length - 1 && (
              <span className="stepper-sep" aria-hidden="true">
                →
              </span>
            )}
          </span>
        );
      })}
    </nav>
  );
}

const PRESET_FOLDERS = [
  { id: "docs", ja: "ドキュメント", en: "Documents", path: "~/Documents" },
  { id: "pics", ja: "写真", en: "Pictures", path: "~/Pictures" },
  { id: "desk", ja: "デスクトップ", en: "Desktop", path: "~/Desktop" },
  { id: "dl", ja: "ダウンロード", en: "Downloads", path: "~/Downloads" },
  { id: "proj", ja: "開発プロジェクト", en: "Projects", path: "~/Projects" },
] as const;

const MIN_PASSWORD_LENGTH = 12;
const CLIPBOARD_CLEAR_DELAY_MS = 45_000;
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
        if (navigator.clipboard?.readText) {
          const current = await navigator.clipboard.readText();
          if (current !== copiedSecret) {
            return;
          }
        }
        await navigator.clipboard?.writeText("");
      } catch {
        return;
      }
    })();
  }, CLIPBOARD_CLEAR_DELAY_MS);
}

export function resetClipboardClearTimerForTest(): void {
  cancelScheduledClipboardClear();
}

type SchedulePreset = "hourly" | "daily" | "weekly" | "manual" | "custom";

function parseNonNegativeInt(raw: string): number {
  const parsed = Number.parseInt(raw, 10);
  if (Number.isNaN(parsed) || parsed < 0) {
    return 0;
  }
  return Math.min(365, parsed);
}

function countEnabledCharTypes(opts: PasswordGenOptions): number {
  return (
    Number(opts.uppercase) + Number(opts.lowercase) + Number(opts.digits) + Number(opts.symbols)
  );
}

export function FirstRunWizardDialog(props: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  lang: Language;
  t: (k: string) => string;
  presetFolders?: ReadonlyArray<PresetFolder>;
  defaultExcludePatterns?: ReadonlyArray<string>;
  onSaveDefaultExclude?: (patterns: ReadonlyArray<string>) => void;
  onComplete: (profile: Profile, password: string) => void;
}) {
  const isJa = props.lang === "ja";
  const ui = (ja: string, en: string) => (isJa ? ja : en);

  const detectedById = new Map((props.presetFolders ?? []).map((f) => [f.id, f.path]));
  const presetFolders = PRESET_FOLDERS.map((folder) => ({
    ...folder,
    path: detectedById.get(folder.id) ?? folder.path,
  }));
  const defaultDocsPath = presetFolders.find((f) => f.id === "docs")?.path ?? "~/Documents";

  const [prevOpen, setPrevOpen] = useState(props.open);
  const [step, setStep] = useState(0);
  const [name, setName] = useState(isJa ? "大切なファイル" : "Personal Backup");
  const [selectedPresets, setSelectedPresets] = useState<Array<string>>([defaultDocsPath]);
  const [customPathsText, setCustomPathsText] = useState("");
  const initialExcludeText = (
    props.defaultExcludePatterns ?? BUILTIN_DEFAULT_EXCLUDE_PATTERNS
  ).join("\n");
  const [excludeText, setExcludeText] = useState(initialExcludeText);
  const [savedDefaultExclude, setSavedDefaultExclude] = useState(false);
  const [respectGitignore, setRespectGitignore] = useState(true);
  const [destinationType, setDestinationType] = useState<"local" | "gdrive">("local");
  const [repoPath, setRepoPath] = useState("~/Backups/kura/personal");
  const [mountPoint, setMountPoint] = useState("");
  const [rcloneRemote, setRcloneRemote] = useState("kura-gdrive");
  const [repoSubpath, setRepoSubpath] = useState("KuraBackups/personal");
  const [schedulePreset, setSchedulePreset] = useState<SchedulePreset>("hourly");
  const [customSchedule, setCustomSchedule] = useState("*-*-* 03:00:00");
  const [keepLast, setKeepLast] = useState(5);
  const [keepDaily, setKeepDaily] = useState(14);
  const [keepWeekly, setKeepWeekly] = useState(8);
  const [keepMonthly, setKeepMonthly] = useState(12);
  const [password, setPassword] = useState("");
  const [showPassword, setShowPassword] = useState(false);
  const [confirmed, setConfirmed] = useState(false);
  const [copied, setCopied] = useState(false);
  const [genOpen, setGenOpen] = useState(false);
  const [genOpts, setGenOpts] = useState<PasswordGenOptions>(DEFAULT_PASSWORD_GEN_OPTIONS);

  const steps = [
    ui("名前", "Name"),
    ui("対象のフォルダー", "Folders"),
    ui("保存先", "Destination"),
    ui("実行・世代", "Schedule"),
    ui("パスワード", "Password"),
    ui("確認", "Review"),
  ];

  const allPaths = [...selectedPresets, ...parseConfigLines(customPathsText)];

  const excludePatterns = parseConfigLines(excludeText);

  const conflictingSource =
    destinationType === "local"
      ? allPaths.find((src) => isSameOrSubpath(src, repoPath))
      : undefined;
  const hasDestConflict = Boolean(conflictingSource);
  const isDestinationValid =
    destinationType === "local"
      ? repoPath.trim().length > 0 && !hasDestConflict
      : rcloneRemote.trim().length > 0 && repoSubpath.trim().length > 0;

  const effectiveSchedule =
    schedulePreset === "manual"
      ? ""
      : schedulePreset === "custom"
        ? customSchedule.trim()
        : schedulePreset;
  const totalRetention = keepLast + keepDaily + keepWeekly + keepMonthly;
  const hasRetentionError = totalRetention < 1;
  const hasScheduleError = schedulePreset === "custom" && customSchedule.trim().length === 0;

  const scheduleSummaryLabel =
    schedulePreset === "hourly"
      ? ui("毎時（1時間ごと）", "Hourly")
      : schedulePreset === "daily"
        ? ui("毎日", "Daily")
        : schedulePreset === "weekly"
          ? ui("毎週", "Weekly")
          : schedulePreset === "manual"
            ? ui("手動のみ", "Manual only")
            : customSchedule.trim();

  const pathsLimitError =
    validateTextareaRawSize(
      customPathsText,
      INPUT_LIMITS.pathsTextMaxLen,
      "対象のフォルダー",
      "Target folders",
      props.lang,
    ) ??
    validateLineItems(
      allPaths,
      INPUT_LIMITS.selectionPathsMaxCount,
      INPUT_LIMITS.pathMaxLen,
      "対象のフォルダー",
      "Target folders",
      props.lang,
    );
  const excludeLimitError =
    validateTextareaRawSize(
      excludeText,
      INPUT_LIMITS.patternsTextMaxLen,
      "除外パターン",
      "Exclusion patterns",
      props.lang,
    ) ??
    validateLineItems(
      excludePatterns,
      INPUT_LIMITS.excludePatternsMaxCount,
      INPUT_LIMITS.patternMaxLen,
      "除外パターン",
      "Exclusion patterns",
      props.lang,
    );

  const canProceed =
    (step === 0 &&
      name.trim().length > 0 &&
      name.trim().length <= INPUT_LIMITS.profileNameMaxLen) ||
    (step === 1 && allPaths.length > 0 && !pathsLimitError && !excludeLimitError) ||
    (step === 2 && isDestinationValid) ||
    (step === 3 && !hasRetentionError && !hasScheduleError) ||
    (step === 4 && confirmed && password.length >= MIN_PASSWORD_LENGTH) ||
    step === 5;

  const passwordTooShort = password.length > 0 && password.length < MIN_PASSWORD_LENGTH;

  if (props.open !== prevOpen) {
    setPrevOpen(props.open);
    if (props.open) {
      setStep(0);
      setSelectedPresets([defaultDocsPath]);
      setExcludeText((props.defaultExcludePatterns ?? BUILTIN_DEFAULT_EXCLUDE_PATTERNS).join("\n"));
      setSavedDefaultExclude(false);
    }
    setPassword("");
    setShowPassword(false);
    setConfirmed(false);
    setCopied(false);
    setGenOpen(false);
  }

  const handleClose = (open: boolean) => {
    if (!open) {
      setGenOpen(false);
      setPassword("");
      setShowPassword(false);
      setConfirmed(false);
      setCopied(false);
    }
    props.onOpenChange(open);
  };

  const handleGeneratePassword = (opts: PasswordGenOptions = genOpts) => {
    setPassword(generateStrongPassword(opts));
    setCopied(false);
  };

  const handleCopyPassword = async () => {
    if (!password || !navigator.clipboard?.writeText) {
      return;
    }
    const copiedSecret = password;
    try {
      await navigator.clipboard.writeText(copiedSecret);
      setCopied(true);
      scheduleClipboardClear(copiedSecret);
    } catch {
      setCopied(false);
    }
  };

  const toggleCharType = (
    key: "uppercase" | "lowercase" | "digits" | "symbols",
    checked: boolean,
  ) => {
    setGenOpts((prev) => {
      if (!checked && countEnabledCharTypes(prev) <= 1) {
        return prev;
      }
      return { ...prev, [key]: checked };
    });
  };

  return (
    <Dialog open={props.open} onOpenChange={handleClose}>
      <DialogBackdrop />
      <DialogContent className="wizard-content">
        <div className="wizard-header">
          <DialogTitle>{props.t("wizard.first_run.title")}</DialogTitle>
          <DialogDescription>
            {ui(
              "左から右へ順番に進めるだけで、暗号化バックアップの準備が完了します。",
              "Move left to right through each step to set up your encrypted backup.",
            )}
          </DialogDescription>
          <HorizontalStepper steps={steps} currentStep={step} onSelectStep={setStep} />
        </div>

        <div className="wizard-body">
          <div className="stack">
            {step === 0 && (
              <Field>
                <span className="field-label-row">
                  <FieldLabel>{ui("設定の名前を入力", "Backup plan name")}</FieldLabel>
                  <FieldHelp
                    buttonLabel={ui("設定の名前のヘルプ", "Help for backup plan name")}
                    title={ui("設定の名前とは", "What is a backup plan name?")}
                    body={ui(
                      "ホーム画面や履歴一覧で分かりやすく見分けるための名前です。「仕事用ドキュメント」「写真と動画」のように用途ごとに分けて管理できます。",
                      "A friendly label shown on your Home screen and history list so you can separate work documents, photos, or projects.",
                    )}
                    example={ui(
                      "例：仕事用ドキュメント / 写真ライブラリ",
                      "e.g. Work Docs / Photo Library",
                    )}
                  />
                </span>
                <Input
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  maxLength={INPUT_LIMITS.profileNameMaxLen}
                  placeholder={ui("例：仕事用ドキュメント", "e.g. Work Documents")}
                />
                <p className="field-hint">
                  {ui("あとからいつでも変更できます。", "You can rename this later at any time.")}
                </p>
              </Field>
            )}

            {step === 1 && (
              <>
                <div className="stack">
                  <span className="field-label-row">
                    <strong style={{ fontSize: 13 }}>
                      {ui("よく使われるフォルダーから選択", "Select common folders")}
                    </strong>
                    <FieldHelp
                      buttonLabel={ui("対象のフォルダーのヘルプ", "Help for target folders")}
                      title={ui("対象のフォルダーの選び方", "Choosing folders to back up")}
                      body={ui(
                        "チェックを入れたフォルダーの中身が自動的に暗号化されて保存されます。まずは定番フォルダーから選び、足りない場所だけ下の欄に追記できます。",
                        "Every checked folder is encrypted and backed up automatically. Pick common folders here, then optionally add custom paths below.",
                      )}
                      example={defaultDocsPath}
                    />
                  </span>
                  <div className="folder-choices">
                    {presetFolders.map((folder) => {
                      const checked = selectedPresets.includes(folder.path);
                      return (
                        <label key={folder.id} className="folder-choice">
                          <Checkbox
                            checked={checked}
                            onCheckedChange={(c) => {
                              setSelectedPresets((prev) =>
                                c === true
                                  ? [...prev, folder.path]
                                  : prev.filter((p) => p !== folder.path),
                              );
                            }}
                          >
                            <CheckboxIndicator />
                          </Checkbox>
                          <span className="folder-choice-text">
                            <strong>{isJa ? folder.ja : folder.en}</strong>
                            <span title={folder.path}>{folder.path}</span>
                          </span>
                        </label>
                      );
                    })}
                  </div>
                </div>

                <Field>
                  <span className="field-label-row">
                    <FieldLabel>
                      {ui(
                        "その他のフォルダーパスを入力（任意・1行に1つ）",
                        "Additional folder paths (optional, one per line)",
                      )}
                    </FieldLabel>
                    <FieldHelp
                      buttonLabel={ui("その他のフォルダーパスのヘルプ", "Help for custom paths")}
                      title={ui("その他のフォルダーを追加する", "Adding custom folders")}
                      body={ui(
                        "上の選択肢にないフォルダーも対象にしたい場合は、実際のフルパスを 1 行に 1 つずつ入力してください。ここでは * などの glob パターンは使えません。空のままでも次へ進めます。",
                        "Enter one exact absolute folder path per line for any extra folders not listed above. Glob patterns (*) cannot be used here.",
                      )}
                      example={"~/Work\n~/Notes"}
                    />
                  </span>
                  <Textarea
                    rows={2}
                    maxLength={INPUT_LIMITS.pathsTextMaxLen}
                    value={customPathsText}
                    onChange={(e) => setCustomPathsText(e.target.value)}
                    placeholder={ui("例：~/Work", "e.g. ~/Work")}
                  />
                  <div className="field-meta-row">
                    <p className="field-hint" style={{ margin: 0 }}>
                      {ui(
                        "※ 実パスをそのまま入力（glob パターン不可・# 始まりはコメント）。",
                        "Enter exact folder paths only (no glob patterns; # lines are comments).",
                      )}
                    </p>
                    <span
                      className={`field-count${allPaths.length > INPUT_LIMITS.selectionPathsMaxCount ? " over" : ""}`}
                    >
                      {allPaths.length} / {INPUT_LIMITS.selectionPathsMaxCount}
                    </span>
                  </div>
                  {pathsLimitError && (
                    <p className="field-error" role="alert">
                      {pathsLimitError}
                    </p>
                  )}
                </Field>

                <Field>
                  <span className="field-label-row">
                    <FieldLabel>
                      {ui(
                        "除外パターンを入力（任意・1行に1つ・glob パターン対応）",
                        "Exclusion patterns (optional, one per line, glob supported)",
                      )}
                    </FieldLabel>
                    <FieldHelp
                      buttonLabel={ui("除外パターンのヘルプ", "Help for exclusion patterns")}
                      title={ui("glob パターンとは？（除外の書き方）", "What are glob patterns?")}
                      body={ui(
                        "ファイル名やフォルダー名の共通ルールをまとめて指定できる記号記法です。「*」は任意の文字列（/ を除く）、「**」は階層をまたぐ任意のフォルダーを表します。一時ファイルや自動生成物を省くとバックアップが速くなります。",
                        "Wildcard rules to skip unwanted files. '*' matches any characters in a name, and '**' matches across nested folders.",
                      )}
                      example={ui(
                        "*.tmp（一時ファイルすべて）\n**/node_modules/**（全階層の node_modules を除外）\n**/*.log（すべてのログファイル）",
                        "*.tmp\n**/node_modules/**\n**/*.log",
                      )}
                    />
                  </span>
                  <Textarea
                    rows={3}
                    maxLength={INPUT_LIMITS.patternsTextMaxLen}
                    value={excludeText}
                    onChange={(e) => {
                      setExcludeText(e.target.value);
                      setSavedDefaultExclude(false);
                    }}
                    placeholder={ui("例：**/node_modules/**", "e.g. **/node_modules/**")}
                  />
                  <div className="field-meta-row">
                    <p className="field-hint" style={{ margin: 0 }}>
                      {ui(
                        "※ * や ** などの glob パターン対応（# 始まりはコメント）。",
                        "Glob patterns (* and **) are supported here.",
                      )}
                    </p>
                    <div className="row-compact">
                      <span
                        className={`field-count${excludePatterns.length > INPUT_LIMITS.excludePatternsMaxCount ? " over" : ""}`}
                      >
                        {excludePatterns.length} / {INPUT_LIMITS.excludePatternsMaxCount}
                      </span>
                      {props.onSaveDefaultExclude && (
                        <Button
                          type="button"
                          className="btn-compact"
                          disabled={Boolean(excludeLimitError)}
                          onClick={() => {
                            props.onSaveDefaultExclude?.(excludePatterns);
                            setSavedDefaultExclude(true);
                          }}
                        >
                          {savedDefaultExclude
                            ? ui("既定値として保存しました", "Saved as default")
                            : ui("既定値として保存", "Save as default")}
                        </Button>
                      )}
                    </div>
                  </div>
                  {excludeLimitError && (
                    <p className="field-error" role="alert">
                      {excludeLimitError}
                    </p>
                  )}
                </Field>

                <div className="row-compact">
                  <label className="toggle-label">
                    <Checkbox
                      checked={respectGitignore}
                      onCheckedChange={(c) => setRespectGitignore(c === true)}
                    >
                      <CheckboxIndicator />
                    </Checkbox>
                    <span>{ui(".gitignore のルールに従う", "Follow .gitignore rules")}</span>
                  </label>
                  <FieldHelp
                    buttonLabel={ui(".gitignore のヘルプ", "Help for .gitignore")}
                    title={ui(".gitignore とは？", "What is .gitignore?")}
                    body={ui(
                      "開発プロジェクトなどのフォルダー内に置かれる「管理対象外ファイル一覧」です。オンにしておくと、ビルド成果物やキャッシュなど .gitignore に書かれた不要ファイルを自動でバックアップ対象から外します。通常の文書や写真フォルダーには影響しません。",
                      "A file placed in software projects to list generated files and caches to ignore. Enabling this skips those entries automatically without affecting normal document or photo folders.",
                    )}
                    example={ui("例：dist/ や .cache/ を自動除外", "e.g. skips dist/ or .cache/")}
                  />
                </div>

                <Collapsible>
                  <CollapsibleTrigger className="disclosure-trigger">
                    <span>
                      {ui("対象の判定優先順位について", "How inclusion & exclusion priority works")}
                    </span>
                    <ChevronIcon />
                  </CollapsibleTrigger>
                  <CollapsiblePanel>
                    <div className="priority-box">
                      <p style={{ margin: "0 0 6px" }}>
                        {ui(
                          "複数のルールが重なったときは、上から順に強いルールが優先されます。",
                          "When multiple rules match the same file, higher-priority rules win:",
                        )}
                      </p>
                      <ol className="priority-list">
                        <li>
                          {ui(
                            "強制対象パターン（include）：.env / .env.local などの重要ファイルは、除外設定より優先して保存されます。",
                            "Forced include patterns: critical files like .env / .env.local override exclusions.",
                          )}
                        </li>
                        <li>
                          {ui(
                            "除外パターン（exclude）：上で入力した glob パターンに一致するファイル・フォルダーを除外します。",
                            "Exclude patterns: files or folders matching the glob patterns above are skipped.",
                          )}
                        </li>
                        <li>
                          {ui(
                            ".gitignore ルール：「.gitignore のルールに従う」がオンのとき、各フォルダーの .gitignore に一致する項目を除外します。",
                            ".gitignore rules: when enabled, items matched by .gitignore are skipped.",
                          )}
                        </li>
                        <li>
                          {ui(
                            "それ以外のファイル：対象のフォルダー内にある残りのファイルはすべてバックアップされます。",
                            "Remaining files: all other files inside your selected folders are backed up.",
                          )}
                        </li>
                      </ol>
                    </div>
                  </CollapsiblePanel>
                </Collapsible>
              </>
            )}

            {step === 2 && (
              <>
                <Field>
                  <span className="field-label-row">
                    <FieldLabel>{ui("保存先の種類を選択", "Select destination type")}</FieldLabel>
                    <FieldHelp
                      buttonLabel={ui("保存先の種類のヘルプ", "Help for destination type")}
                      title={ui("保存先の種類について", "Choosing where to store backups")}
                      body={ui(
                        "パソコン内や外付けドライブだけでなく、ローカルに保存せず Google ドライブのみへ直接バックアップすることもできます。あとからもう一方の保存先を追加して二重化することも可能です。",
                        "You can back up to a local/external folder, or directly to Google Drive without storing a local copy. You can also add a second destination later.",
                      )}
                    />
                  </span>
                  <select
                    className="native-select"
                    aria-label={ui("保存先の種類", "Destination type")}
                    value={destinationType}
                    onChange={(e) => {
                      if (e.target.value === "local" || e.target.value === "gdrive") {
                        setDestinationType(e.target.value);
                      }
                    }}
                  >
                    <option value="local">{props.t("provider.local.name")}</option>
                    <option value="gdrive">{props.t("provider.gdrive.name")}</option>
                  </select>
                </Field>

                {destinationType === "local" ? (
                  <>
                    <Field>
                      <span className="field-label-row">
                        <FieldLabel>
                          {ui(
                            "バックアップの保存先フォルダーパスを入力",
                            "Backup destination folder path",
                          )}
                        </FieldLabel>
                        <FieldHelp
                          buttonLabel={ui(
                            "保存先フォルダーのヘルプ",
                            "Help for destination folder",
                          )}
                          title={ui("保存先フォルダーとは", "Where backups are stored")}
                          body={ui(
                            "暗号化されたバックアップデータを保存するフォルダーです。パソコン内の別ドライブ・別フォルダー、外付け SSD / HDD、NAS など任意の場所を指定できます。ただし、バックアップ対象のフォルダー自身やその配下は保存先に指定できません。",
                            "Any folder where encrypted backup data is stored (another internal drive, external SSD/HDD, NAS, or dedicated local folder). It cannot be inside one of the backup source folders.",
                          )}
                          example="~/Backups/kura/personal"
                        />
                      </span>
                      <Input
                        aria-invalid={hasDestConflict || undefined}
                        value={repoPath}
                        onChange={(e) => setRepoPath(e.target.value)}
                        maxLength={INPUT_LIMITS.pathMaxLen}
                        placeholder={ui(
                          "例：~/Backups/kura/personal",
                          "e.g. ~/Backups/kura/personal",
                        )}
                      />
                      {hasDestConflict ? (
                        <p className="field-error" role="alert">
                          {ui(
                            `バックアップ対象のフォルダー（${conflictingSource}）自身やその配下は保存先に指定できません。別の場所を指定してください。`,
                            `Destination cannot be the same as or inside a source folder (${conflictingSource}). Choose a separate location.`,
                          )}
                        </p>
                      ) : (
                        <p className="field-hint">
                          {ui(
                            "パソコン内の別フォルダー、外付けドライブ、NAS など任意の場所を指定できます。",
                            "Can be another folder on this computer, an external drive, or a NAS.",
                          )}
                        </p>
                      )}
                    </Field>

                    <Field>
                      <span className="field-label-row">
                        <FieldLabel>
                          {ui(
                            "接続確認パス（外付けドライブや NAS を使う場合のみ・任意）",
                            "Mount check path (optional, for removable drives or NAS)",
                          )}
                        </FieldLabel>
                        <FieldHelp
                          buttonLabel={ui("接続確認パスのヘルプ", "Help for mount check path")}
                          title={ui("接続確認パスとは", "Preventing writes when unmounted")}
                          body={ui(
                            "外付けドライブや NAS に保存する場合のみ、その接続先パス（例：/mnt/backup）を入れておくと未接続時に安全にスキップします。常時接続のパソコン内フォルダーへ保存する場合は空欄のままで問題ありません。",
                            "Only needed when backing up to a removable drive or NAS. If set and unmounted, backups safely skip. Leave blank for always-connected local folders.",
                          )}
                          example="/mnt/backup"
                        />
                      </span>
                      <Input
                        value={mountPoint}
                        onChange={(e) => setMountPoint(e.target.value)}
                        maxLength={INPUT_LIMITS.pathMaxLen}
                        placeholder={ui(
                          "例：/mnt/backup（不要なら空欄）",
                          "e.g. /mnt/backup (optional)",
                        )}
                      />
                    </Field>
                  </>
                ) : (
                  <>
                    <Field>
                      <span className="field-label-row">
                        <FieldLabel>
                          {ui(
                            "Google ドライブ上の保存先フォルダーを入力",
                            "Google Drive folder path",
                          )}
                        </FieldLabel>
                        <FieldHelp
                          buttonLabel={ui(
                            "Google ドライブ保存先のヘルプ",
                            "Help for Google Drive path",
                          )}
                          title={ui("Google ドライブ上の保存先", "Google Drive backup folder")}
                          body={ui(
                            "Google ドライブ内に作成されるバックアップ専用フォルダーのパスです。データはすべて暗号化された状態でアップロードされます。",
                            "The folder path inside your Google Drive where encrypted backup data will be stored.",
                          )}
                          example="KuraBackups/personal"
                        />
                      </span>
                      <Input
                        value={repoSubpath}
                        onChange={(e) => setRepoSubpath(e.target.value)}
                        maxLength={INPUT_LIMITS.pathMaxLen}
                        placeholder={ui("例：KuraBackups/personal", "e.g. KuraBackups/personal")}
                      />
                    </Field>

                    <Field>
                      <span className="field-label-row">
                        <FieldLabel>{ui("rclone リモート名", "rclone remote name")}</FieldLabel>
                        <FieldHelp
                          buttonLabel={ui("rclone リモート名のヘルプ", "Help for rclone remote")}
                          title={ui("rclone リモート名とは", "What is an rclone remote?")}
                          body={ui(
                            "Kura が Google ドライブと通信するための接続設定名です。通常は既定の「kura-gdrive」のままで問題ありません。",
                            "The rclone connection name Kura uses for Google Drive. The default 'kura-gdrive' works in most setups.",
                          )}
                          example="kura-gdrive"
                        />
                      </span>
                      <Input
                        value={rcloneRemote}
                        onChange={(e) => setRcloneRemote(e.target.value)}
                        maxLength={INPUT_LIMITS.pathMaxLen}
                        placeholder={ui("例：kura-gdrive", "e.g. kura-gdrive")}
                      />
                      <p className="field-hint">
                        {ui(
                          "ローカルには保存せず、Google ドライブのみへバックアップする設定として作成されます。",
                          "This plan will back up directly to Google Drive without requiring a local copy.",
                        )}
                      </p>
                    </Field>
                  </>
                )}
              </>
            )}

            {step === 3 && (
              <>
                <Field>
                  <span className="field-label-row">
                    <FieldLabel>
                      {ui("バックアップのタイミングを選択", "Backup schedule")}
                    </FieldLabel>
                    <FieldHelp
                      buttonLabel={ui("バックアップタイミングのヘルプ", "Help for backup schedule")}
                      title={ui("自動バックアップのタイミング", "Automatic backup schedule")}
                      body={ui(
                        "OS 標準のスケジューラーを使ってバックグラウンドで自動実行します。実行時刻にパソコンの電源が入っていなかった場合も、次回起動時に自動で補完実行されます。",
                        "Runs automatically via your OS scheduler. If your computer was asleep or off at the scheduled time, it catches up automatically on next boot.",
                      )}
                      example={ui("おすすめ：毎時 または 毎日", "Recommended: Hourly or Daily")}
                    />
                  </span>
                  <select
                    className="native-select"
                    aria-label={ui("バックアップのタイミング", "Backup schedule")}
                    value={schedulePreset}
                    onChange={(e) => {
                      const val = e.target.value;
                      if (
                        val === "hourly" ||
                        val === "daily" ||
                        val === "weekly" ||
                        val === "manual" ||
                        val === "custom"
                      ) {
                        setSchedulePreset(val);
                      }
                    }}
                  >
                    <option value="hourly">
                      {ui("毎時（1時間ごと・おすすめ）", "Hourly (recommended)")}
                    </option>
                    <option value="daily">{ui("毎日", "Daily")}</option>
                    <option value="weekly">{ui("毎週", "Weekly")}</option>
                    <option value="manual">
                      {ui("手動のみ（自動実行しない）", "Manual only (no auto schedule)")}
                    </option>
                    <option value="custom">
                      {ui("カスタム（日時を直接指定）", "Custom (systemd OnCalendar)")}
                    </option>
                  </select>
                </Field>

                {schedulePreset === "custom" && (
                  <Field>
                    <span className="field-label-row">
                      <FieldLabel>
                        {ui(
                          "カスタムスケジュール（OnCalendar 書式）",
                          "Custom schedule (OnCalendar)",
                        )}
                      </FieldLabel>
                    </span>
                    <Input
                      aria-invalid={hasScheduleError || undefined}
                      value={customSchedule}
                      onChange={(e) => setCustomSchedule(e.target.value)}
                      maxLength={INPUT_LIMITS.scheduleMaxLen}
                      placeholder={ui("例：*-*-* 03:00:00", "e.g. *-*-* 03:00:00")}
                    />
                    {hasScheduleError ? (
                      <p className="field-error" role="alert">
                        {ui(
                          "カスタムスケジュールを入力してください。",
                          "Please enter a custom schedule expression.",
                        )}
                      </p>
                    ) : (
                      <p className="field-hint">
                        {ui(
                          "例：毎日 3:00 は「*-*-* 03:00:00」、毎週日曜 2:30 は「Sun *-*-* 02:30:00」",
                          "Example: '*-*-* 03:00:00' for 3:00 AM daily, or 'Sun *-*-* 02:30:00' for Sundays.",
                        )}
                      </p>
                    )}
                  </Field>
                )}

                <div className="stack">
                  <span className="field-label-row">
                    <strong style={{ fontSize: 13 }}>
                      {ui("世代管理（過去の履歴を残す数）", "Retention policy (snapshots to keep)")}
                    </strong>
                    <FieldHelp
                      buttonLabel={ui("世代管理のヘルプ", "Help for retention policy")}
                      title={ui("世代管理とは？", "How retention works")}
                      body={ui(
                        "「直近」「日次」「週次」「月次」ごとに残す履歴の数を決めておくと、古い履歴が定期点検で自動整理され、保存先の容量を圧迫せずに過去の時点へさかのぼれます。",
                        "Sets how many recent, daily, weekly, and monthly snapshots to retain. Older snapshots are pruned automatically during maintenance so storage stays manageable.",
                      )}
                      example={ui(
                        "既定：直近 5 件・日次 14 日・週次 8 週・月次 12 か月",
                        "Default: 5 latest, 14 daily, 8 weekly, 12 monthly",
                      )}
                    />
                  </span>

                  <div className="retention-grid">
                    <Field>
                      <FieldLabel>{ui("直近の履歴", "Latest snapshots")}</FieldLabel>
                      <div className="retention-input-row">
                        <Input
                          type="number"
                          min={0}
                          max={365}
                          aria-label={ui("直近の履歴", "Latest snapshots")}
                          value={String(keepLast)}
                          onChange={(e) => setKeepLast(parseNonNegativeInt(e.target.value))}
                        />
                        <span className="retention-unit">{ui("件", "runs")}</span>
                      </div>
                    </Field>
                    <Field>
                      <FieldLabel>{ui("日次（毎日）", "Daily")}</FieldLabel>
                      <div className="retention-input-row">
                        <Input
                          type="number"
                          min={0}
                          max={365}
                          aria-label={ui("日次（毎日）", "Daily")}
                          value={String(keepDaily)}
                          onChange={(e) => setKeepDaily(parseNonNegativeInt(e.target.value))}
                        />
                        <span className="retention-unit">{ui("日分", "days")}</span>
                      </div>
                    </Field>
                    <Field>
                      <FieldLabel>{ui("週次（毎週）", "Weekly")}</FieldLabel>
                      <div className="retention-input-row">
                        <Input
                          type="number"
                          min={0}
                          max={365}
                          aria-label={ui("週次（毎週）", "Weekly")}
                          value={String(keepWeekly)}
                          onChange={(e) => setKeepWeekly(parseNonNegativeInt(e.target.value))}
                        />
                        <span className="retention-unit">{ui("週分", "weeks")}</span>
                      </div>
                    </Field>
                    <Field>
                      <FieldLabel>{ui("月次（毎月）", "Monthly")}</FieldLabel>
                      <div className="retention-input-row">
                        <Input
                          type="number"
                          min={0}
                          max={365}
                          aria-label={ui("月次（毎月）", "Monthly")}
                          value={String(keepMonthly)}
                          onChange={(e) => setKeepMonthly(parseNonNegativeInt(e.target.value))}
                        />
                        <span className="retention-unit">{ui("か月分", "months")}</span>
                      </div>
                    </Field>
                  </div>

                  {hasRetentionError ? (
                    <p className="field-error" role="alert">
                      {ui(
                        "安全のため、いずれかの項目に 1 以上の世代数を指定してください。",
                        "At least one retention count must be 1 or greater.",
                      )}
                    </p>
                  ) : (
                    <p className="field-hint">
                      {ui(
                        "※ 安全ガードにより、最低 1 件の最新履歴は削除されずに必ず保持されます。",
                        "Safety guard always preserves at least 1 latest snapshot.",
                      )}
                    </p>
                  )}
                </div>
              </>
            )}

            {step === 4 && (
              <>
                <Field>
                  <span className="field-label-row">
                    <FieldLabel>
                      {ui(
                        "暗号化パスワードを入力（12文字以上）",
                        "Encryption password (12+ characters)",
                      )}
                    </FieldLabel>
                    <FieldHelp
                      buttonLabel={ui("暗号化パスワードのヘルプ", "Help for encryption password")}
                      title={ui("暗号化パスワードの役割", "Why this password matters")}
                      body={ui(
                        "すべてのバックアップはこのパスワードで暗号化されます。他人が保存先を見ても中身は読めませんが、パスワードを忘れると自分でも復元できなくなるため必ず控えを残してください。",
                        "All backups are encrypted with this password. Nobody can read your files without it, and lost passwords cannot be recovered.",
                      )}
                    />
                  </span>
                  <input
                    type={showPassword ? "text" : "password"}
                    className="password-input"
                    aria-label={ui("暗号化パスワード", "Encryption password")}
                    aria-invalid={passwordTooShort || undefined}
                    maxLength={INPUT_LIMITS.passwordMaxLen}
                    spellCheck={false}
                    autoComplete="new-password"
                    autoCapitalize="off"
                    autoCorrect="off"
                    value={password}
                    onChange={(e) => {
                      setPassword(e.target.value);
                      setCopied(false);
                    }}
                    placeholder={ui(
                      "例：12文字以上の強力なパスフレーズを入力",
                      "e.g. a strong passphrase (12+ characters)",
                    )}
                  />
                  {passwordTooShort && (
                    <p className="field-error" role="alert">
                      {ui(
                        "安全のため、暗号化パスワードは 12 文字以上で入力してください。",
                        "Encryption password must be at least 12 characters.",
                      )}
                    </p>
                  )}
                  <div className="field-meta-row">
                    <span className="field-hint" style={{ margin: 0 }}>
                      {ui(
                        "コピーしたパスワードは 45 秒後にクリップボードから自動消去されます。",
                        "Copied passwords are automatically cleared from the clipboard after 45 seconds.",
                      )}
                    </span>
                    <span className="field-count">
                      {password.length.toLocaleString(isJa ? "ja-JP" : "en-US")} /{" "}
                      {INPUT_LIMITS.passwordMaxLen.toLocaleString(isJa ? "ja-JP" : "en-US")}
                    </span>
                  </div>
                  <div className="row-compact" style={{ marginTop: 8 }}>
                    <div className="split-btn-group">
                      <Button type="button" onClick={() => handleGeneratePassword()}>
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
                          side="right"
                          align="start"
                          sideOffset={8}
                          collisionPadding={12}
                        >
                          <PopoverTitle>
                            {ui("パスワード生成設定", "Password generator settings")}
                          </PopoverTitle>
                          <div className="stack" style={{ marginTop: 10, gap: 10 }}>
                            <div className="gen-length-row">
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
                                setGenOpts((prev) => ({
                                  ...prev,
                                  length: Number(e.target.value),
                                }))
                              }
                            />
                            <label className="toggle-label">
                              <Checkbox
                                checked={genOpts.uppercase}
                                onCheckedChange={(c) => toggleCharType("uppercase", c === true)}
                              >
                                <CheckboxIndicator />
                              </Checkbox>
                              <span>{ui("大文字 (A-Z)", "Uppercase (A-Z)")}</span>
                            </label>
                            <label className="toggle-label">
                              <Checkbox
                                checked={genOpts.lowercase}
                                onCheckedChange={(c) => toggleCharType("lowercase", c === true)}
                              >
                                <CheckboxIndicator />
                              </Checkbox>
                              <span>{ui("小文字 (a-z)", "Lowercase (a-z)")}</span>
                            </label>
                            <label className="toggle-label">
                              <Checkbox
                                checked={genOpts.digits}
                                onCheckedChange={(c) => toggleCharType("digits", c === true)}
                              >
                                <CheckboxIndicator />
                              </Checkbox>
                              <span>{ui("数字 (0-9)", "Digits (0-9)")}</span>
                            </label>
                            <label className="toggle-label">
                              <Checkbox
                                checked={genOpts.symbols}
                                onCheckedChange={(c) => toggleCharType("symbols", c === true)}
                              >
                                <CheckboxIndicator />
                              </Checkbox>
                              <span>{ui("記号 (!@#$...)", "Symbols (!@#$...)")}</span>
                            </label>
                            <label className="toggle-label">
                              <Checkbox
                                checked={genOpts.excludeAmbiguous}
                                onCheckedChange={(c) =>
                                  setGenOpts((prev) => ({
                                    ...prev,
                                    excludeAmbiguous: c === true,
                                  }))
                                }
                              >
                                <CheckboxIndicator />
                              </Checkbox>
                              <span>
                                {ui("紛らわしい文字を省く", "Exclude ambiguous")}{" "}
                                <span className="password-mono" style={{ fontSize: 12 }}>
                                  (0, O, o, 1, l, I, |)
                                </span>
                              </span>
                            </label>
                            <Button
                              type="button"
                              data-variant="solid"
                              onClick={() => {
                                handleGeneratePassword(genOpts);
                                setGenOpen(false);
                              }}
                            >
                              {ui("この条件で生成", "Generate now")}
                            </Button>
                          </div>
                        </PopoverContent>
                      </Popover>
                    </div>
                    <Button
                      type="button"
                      aria-pressed={showPassword}
                      aria-label={
                        showPassword
                          ? ui("パスワードを隠す", "Hide password")
                          : ui("パスワードを表示", "Show password")
                      }
                      onClick={() => setShowPassword((prev) => !prev)}
                    >
                      {showPassword ? <EyeOffIcon /> : <EyeIcon />}
                      <span>{showPassword ? ui("隠す", "Hide") : ui("表示", "Show")}</span>
                    </Button>
                    <Button
                      type="button"
                      disabled={!password}
                      onClick={() => void handleCopyPassword()}
                    >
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
                </Field>
                <label className="toggle-label">
                  <Checkbox checked={confirmed} onCheckedChange={(c) => setConfirmed(c === true)}>
                    <CheckboxIndicator />
                  </Checkbox>
                  <span>{props.t("wizard.first_run.confirm_backup")}</span>
                </label>
              </>
            )}

            {step === 5 && (
              <dl className="summary-dl">
                <dt>{ui("設定の名前", "Plan name")}</dt>
                <dd>{name}</dd>
                <dt>{ui("対象のフォルダー", "Target folders")}</dt>
                <dd className="mono">{allPaths.join("\n")}</dd>
                <dt>{ui("除外パターン", "Exclusions")}</dt>
                <dd className="mono">
                  {excludePatterns.length > 0 ? excludePatterns.join("\n") : ui("指定なし", "None")}
                </dd>
                <dt>.gitignore</dt>
                <dd>
                  {respectGitignore ? ui("ルールに従う", "Follow rules") : ui("従わない", "Ignore")}
                </dd>
                <dt>{ui("保存先の種類", "Destination type")}</dt>
                <dd>{props.t(`provider.${destinationType}.name`)}</dd>
                <dt>{ui("保存先フォルダー", "Destination")}</dt>
                <dd className="mono">
                  {destinationType === "local" ? repoPath : `${rcloneRemote}:${repoSubpath}`}
                </dd>
                {destinationType === "local" && (
                  <>
                    <dt>{ui("接続確認パス", "Mount check path")}</dt>
                    <dd className="mono">{mountPoint || ui("指定なし", "None")}</dd>
                  </>
                )}
                <dt>{ui("実行タイミング", "Schedule")}</dt>
                <dd>{scheduleSummaryLabel}</dd>
                <dt>{ui("世代管理", "Retention")}</dt>
                <dd className="mono">
                  {ui(
                    `直近 ${keepLast} / 日次 ${keepDaily} / 週次 ${keepWeekly} / 月次 ${keepMonthly}`,
                    `latest ${keepLast} / daily ${keepDaily} / weekly ${keepWeekly} / monthly ${keepMonthly}`,
                  )}
                </dd>
              </dl>
            )}
          </div>
        </div>

        <div className="wizard-footer">
          <div className="row-compact">
            <DialogClose>{props.t("dashboard.cancel")}</DialogClose>
            {step > 0 && (
              <Button onClick={() => setStep((s) => Math.max(0, s - 1))}>
                {ui("← 戻る", "← Back")}
              </Button>
            )}
          </div>
          {step < steps.length - 1 ? (
            <Button
              data-variant="solid"
              disabled={!canProceed}
              onClick={() => setStep((s) => Math.min(steps.length - 1, s + 1))}
            >
              {ui("次へ →", "Next →")}
            </Button>
          ) : (
            <Button
              data-variant="solid"
              disabled={
                !confirmed ||
                password.length < MIN_PASSWORD_LENGTH ||
                allPaths.length === 0 ||
                Boolean(pathsLimitError) ||
                Boolean(excludeLimitError) ||
                !isDestinationValid ||
                hasRetentionError ||
                hasScheduleError
              }
              onClick={() => {
                const id =
                  name
                    .toLowerCase()
                    .replaceAll(/[^a-z0-9]+/g, "-")
                    .replaceAll(/^-+|-+$/g, "") || "default";
                const submittedPassword = password;
                setPassword("");
                setShowPassword(false);
                setConfirmed(false);
                setCopied(false);
                props.onComplete(
                  createDefaultProfile(
                    id,
                    name.trim(),
                    allPaths,
                    repoPath.trim(),
                    mountPoint.trim(),
                    ".kura-target",
                    {
                      primaryType: destinationType,
                      rcloneRemote: rcloneRemote.trim(),
                      repoSubpath: repoSubpath.trim(),
                      exclude: excludePatterns,
                      respectGitignore,
                      schedule: effectiveSchedule,
                      retention: {
                        keepLast,
                        keepDaily,
                        keepWeekly,
                        keepMonthly,
                        minKeepGuard: 1,
                      },
                    },
                  ),
                  submittedPassword,
                );
              }}
            >
              {ui("この内容で設定を作成", "Create backup plan")}
            </Button>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}

export function ConnectExistingDialog(props: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  lang: Language;
  t: (k: string) => string;
  onComplete: (id: string, name: string, target: Profile["targets"][0], password: string) => void;
}) {
  const isJa = props.lang === "ja";
  const ui = (ja: string, en: string) => (isJa ? ja : en);

  const [prevOpen, setPrevOpen] = useState(props.open);
  const [step, setStep] = useState(0);
  const [name, setName] = useState(isJa ? "引き継ぎバックアップ" : "Migrated Backup");
  const [provider, setProvider] = useState<"local" | "gdrive">("local");
  const [repoLocation, setRepoLocation] = useState("~/Backups/kura/old");
  const [password, setPassword] = useState("");
  const [showPassword, setShowPassword] = useState(false);
  const [mode, setMode] = useState<TargetMode>("restore_only");

  const steps = [ui("保存先", "Location"), ui("パスワード", "Password"), ui("使い方", "Mode")];

  if (props.open !== prevOpen) {
    setPrevOpen(props.open);
    if (props.open) {
      setStep(0);
    }
    setPassword("");
    setShowPassword(false);
  }

  const handleClose = (open: boolean) => {
    if (!open) {
      setPassword("");
      setShowPassword(false);
    }
    props.onOpenChange(open);
  };

  return (
    <Dialog open={props.open} onOpenChange={handleClose}>
      <DialogBackdrop />
      <DialogContent className="wizard-content">
        <div className="wizard-header">
          <DialogTitle>{props.t("wizard.connect.title")}</DialogTitle>
          <DialogDescription>
            {ui(
              "別のパソコンや以前使っていた保存先を読み込んで、復元やバックアップ再開ができます。",
              "Load an existing backup folder or Google Drive destination to restore or continue backups.",
            )}
          </DialogDescription>
          <HorizontalStepper steps={steps} currentStep={step} onSelectStep={setStep} />
        </div>

        <div className="wizard-body">
          <div className="stack">
            {step === 0 && (
              <>
                <Field>
                  <span className="field-label-row">
                    <FieldLabel>{ui("設定の名前を入力", "Display name")}</FieldLabel>
                    <FieldHelp
                      buttonLabel={ui("設定の名前のヘルプ", "Help for display name")}
                      title={ui("表示名", "Display name")}
                      body={ui(
                        "ホーム画面で識別するための名前です。保存先の中身には影響しません。",
                        "Label shown inside Kura to identify this connected backup.",
                      )}
                    />
                  </span>
                  <Input
                    value={name}
                    onChange={(e) => setName(e.target.value)}
                    placeholder={ui("例：引き継ぎバックアップ", "e.g. Migrated Backup")}
                  />
                </Field>
                <Field>
                  <span className="field-label-row">
                    <FieldLabel>{ui("保存先の種類を選択", "Select storage type")}</FieldLabel>
                    <FieldHelp
                      buttonLabel={ui("保存先の種類のヘルプ", "Help for storage type")}
                      title={ui("保存先の種類", "Storage type")}
                      body={ui(
                        "パソコン内や外付けドライブにある場合は「パソコン・外付けドライブ」、Google ドライブ上にある場合は「Google ドライブ」を選びます。",
                        "Choose local/external drive or Google Drive depending on where your backup lives.",
                      )}
                    />
                  </span>
                  <select
                    className="native-select"
                    value={provider}
                    onChange={(e) => {
                      if (e.target.value === "local" || e.target.value === "gdrive") {
                        setProvider(e.target.value);
                      }
                    }}
                  >
                    <option value="local">{props.t("provider.local.name")}</option>
                    <option value="gdrive">{props.t("provider.gdrive.name")}</option>
                  </select>
                </Field>
                <Field>
                  <span className="field-label-row">
                    <FieldLabel>
                      {provider === "local"
                        ? ui("保存先フォルダーのパスを入力", "Enter folder path")
                        : ui("Google ドライブ上のフォルダー名を入力", "Enter Google Drive folder")}
                    </FieldLabel>
                    <FieldHelp
                      buttonLabel={ui("保存先の場所のヘルプ", "Help for location")}
                      title={ui("保存先の場所", "Backup location")}
                      body={ui(
                        "すでにバックアップデータが保存されているフォルダーの場所を入力してください。",
                        "Enter the exact path or folder containing your existing backup.",
                      )}
                      example={provider === "local" ? "~/Backups/kura/old" : "KuraBackups/work"}
                    />
                  </span>
                  <Input
                    value={repoLocation}
                    onChange={(e) => setRepoLocation(e.target.value)}
                    placeholder={
                      provider === "local"
                        ? ui("例：~/Backups/kura/old", "e.g. ~/Backups/kura/old")
                        : ui("例：KuraBackups/work", "e.g. KuraBackups/work")
                    }
                  />
                </Field>
              </>
            )}

            {step === 1 && (
              <Field>
                <span className="field-label-row">
                  <FieldLabel>{props.t("wizard.connect.step2")}</FieldLabel>
                  <FieldHelp
                    buttonLabel={ui("暗号化パスワードのヘルプ", "Help for password")}
                    title={ui("既存の暗号化パスワード", "Existing encryption password")}
                    body={ui(
                      "この保存先を最初に作成したときに設定した暗号化パスワードを入力します。",
                      "Enter the encryption password that was set when this backup was originally created.",
                    )}
                  />
                </span>
                <input
                  type={showPassword ? "text" : "password"}
                  className="password-input"
                  aria-label={ui("暗号化パスワード", "Encryption password")}
                  maxLength={INPUT_LIMITS.passwordMaxLen}
                  spellCheck={false}
                  autoComplete="current-password"
                  autoCapitalize="off"
                  autoCorrect="off"
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                  placeholder={ui(
                    "既存の暗号化パスワードを入力",
                    "Enter your existing encryption password",
                  )}
                />
                <div className="field-meta-row">
                  <Button
                    type="button"
                    className="btn-compact"
                    aria-pressed={showPassword}
                    aria-label={
                      showPassword
                        ? ui("パスワードを隠す", "Hide password")
                        : ui("パスワードを表示", "Show password")
                    }
                    onClick={() => setShowPassword((prev) => !prev)}
                  >
                    {showPassword ? <EyeOffIcon size={14} /> : <EyeIcon size={14} />}
                    <span>{showPassword ? ui("隠す", "Hide") : ui("表示", "Show")}</span>
                  </Button>
                  <span className="field-count">
                    {password.length.toLocaleString(isJa ? "ja-JP" : "en-US")} /{" "}
                    {INPUT_LIMITS.passwordMaxLen.toLocaleString(isJa ? "ja-JP" : "en-US")}
                  </span>
                </div>
              </Field>
            )}

            {step === 2 && (
              <Field>
                <span className="field-label-row">
                  <FieldLabel>{props.t("wizard.connect.step3")}</FieldLabel>
                  <FieldHelp
                    buttonLabel={ui("使い方のヘルプ", "Help for mode")}
                    title={ui("復元専用と書き込み許可の違い", "Restore-only vs Restore & Backup")}
                    body={ui(
                      "迷ったら安全な「復元専用（読み取りのみ）」がおすすめです。過去のファイルを取り出すだけなら、誤ってデータを上書きする心配がありません。",
                      "Choose Restore-only if you only want to browse and recover files safely without writing new backups.",
                    )}
                  />
                </span>
                <select
                  className="native-select"
                  value={mode}
                  onChange={(e) => {
                    if (e.target.value === "restore_only" || e.target.value === "read_write") {
                      setMode(e.target.value);
                    }
                  }}
                >
                  <option value="restore_only">{props.t("profiles.mode.restore_only")}</option>
                  <option value="read_write">{props.t("profiles.mode.read_write")}</option>
                </select>
              </Field>
            )}
          </div>
        </div>

        <div className="wizard-footer">
          <div className="row-compact">
            <DialogClose>{props.t("dashboard.cancel")}</DialogClose>
            {step > 0 && (
              <Button onClick={() => setStep((s) => Math.max(0, s - 1))}>
                {ui("← 戻る", "← Back")}
              </Button>
            )}
          </div>
          {step < steps.length - 1 ? (
            <Button
              data-variant="solid"
              disabled={
                (step === 0 && (!name.trim() || !repoLocation.trim())) || (step === 1 && !password)
              }
              onClick={() => setStep((s) => Math.min(steps.length - 1, s + 1))}
            >
              {ui("次へ →", "Next →")}
            </Button>
          ) : (
            <Button
              data-variant="solid"
              disabled={!password}
              onClick={() => {
                const id =
                  name
                    .toLowerCase()
                    .replaceAll(/[^a-z0-9]+/g, "-")
                    .replaceAll(/^-+|-+$/g, "") || "migrated";
                const base = createDefaultProfile(id, name.trim(), [], repoLocation.trim());
                const tgt = base.targets[0];
                if (!tgt) {
                  return;
                }
                tgt.type = provider;
                tgt.mode = mode;
                tgt.options =
                  provider === "local"
                    ? { repo_path: repoLocation.trim() }
                    : { rclone_remote: "kura-gdrive", repo_subpath: repoLocation.trim() };
                const submittedPassword = password;
                setPassword("");
                setShowPassword(false);
                props.onComplete(id, name.trim(), tgt, submittedPassword);
              }}
            >
              {ui("このバックアップを読み込む", "Load this backup")}
            </Button>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}
