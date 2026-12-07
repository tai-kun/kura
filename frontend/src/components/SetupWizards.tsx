import { Button } from "@ui-sdk/react/button";
import {
  Dialog,
  DialogBackdrop,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogTitle,
} from "@ui-sdk/react/dialog";
import { Input } from "@ui-sdk/react/input";
import { useState } from "react";
import type { ReactNode } from "react";
import { createDefaultProfile } from "../api/kura";
import { formatSchedule } from "../lib/formatters";
import {
  BUILTIN_DEFAULT_EXCLUDE_PATTERNS,
  DEFAULT_GDRIVE_UPLOAD_LIMIT,
  INPUT_LIMITS,
  parseConfigLines,
  validateLineItems,
  validateTextareaRawSize,
} from "../lib/limits";
import { isSameOrSubpath } from "../lib/passwordGenerator";
import type { Language, PresetFolder, Profile, TargetMode } from "../types/kura";
import { FieldHelp } from "./FieldHelp";
import {
  CheckRow,
  DestinationFields,
  DisclosureSection,
  LabeledField,
  LineListField,
  PasswordField,
  RetentionFields,
  ScheduleFields,
  SelectBox,
  buildScheduleExpression,
  resetClipboardClearTimerForTest,
} from "./FormControls";
import type { SchedulePreset } from "./FormControls";
import { CheckIcon } from "./Icons";

export { resetClipboardClearTimerForTest };

const PRESET_FOLDERS = [
  { id: "docs", ja: "ドキュメント", en: "Documents", path: "~/Documents" },
  { id: "pics", ja: "写真", en: "Pictures", path: "~/Pictures" },
  { id: "desk", ja: "デスクトップ", en: "Desktop", path: "~/Desktop" },
  { id: "dl", ja: "ダウンロード", en: "Downloads", path: "~/Downloads" },
  { id: "proj", ja: "開発プロジェクト", en: "Projects", path: "~/Projects" },
] as const;

const MIN_PASSWORD_LENGTH = 12;
const MAX_PROFILE_ID_LENGTH = 64;

function toProfileId(name: string, fallback: string): string {
  const normalized = name
    .toLowerCase()
    .replaceAll(/[^a-z0-9]+/g, "-")
    .replaceAll(/^-+|-+$/g, "")
    .slice(0, MAX_PROFILE_ID_LENGTH)
    .replaceAll(/[-_]+$/g, "");
  return normalized || fallback;
}

function WizardDialog(props: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  description: string;
  steps: ReadonlyArray<string>;
  step: number;
  onSelectStep: (idx: number) => void;
  cancelLabel: string;
  backLabel: string;
  nextLabel: string;
  finishLabel: string;
  canNext: boolean;
  canFinish: boolean;
  onFinish: () => void;
  children: ReactNode;
}) {
  return (
    <Dialog open={props.open} onOpenChange={props.onOpenChange}>
      <DialogBackdrop />
      <DialogContent className="wizard-content">
        <div className="stack wizard-header">
          <DialogTitle>{props.title}</DialogTitle>
          <DialogDescription>{props.description}</DialogDescription>
          <nav className="stepper" aria-label="Setup steps">
            {props.steps.map((label, idx) => {
              const isDone = idx < props.step;
              const isActive = idx === props.step;
              return (
                <span key={label} style={{ display: "inline-flex", alignItems: "center", gap: 4 }}>
                  <button
                    type="button"
                    className={`stepper-item${isActive ? " active" : ""}${isDone ? " done" : ""}`}
                    aria-current={isActive ? "step" : undefined}
                    disabled={idx > props.step}
                    onClick={() => idx <= props.step && props.onSelectStep(idx)}
                  >
                    <span className="stepper-badge">
                      {isDone ? <CheckIcon size={12} /> : idx + 1}
                    </span>
                    <span>{label}</span>
                  </button>
                  {idx < props.steps.length - 1 && (
                    <span className="stepper-sep" aria-hidden="true">
                      →
                    </span>
                  )}
                </span>
              );
            })}
          </nav>
        </div>
        <div className="wizard-body">
          <div className="stack">{props.children}</div>
        </div>
        <div className="row-between wizard-footer">
          <div className="row-compact">
            <DialogClose>{props.cancelLabel}</DialogClose>
            {props.step > 0 && (
              <Button onClick={() => props.onSelectStep(Math.max(0, props.step - 1))}>
                {props.backLabel}
              </Button>
            )}
          </div>
          {props.step < props.steps.length - 1 ? (
            <Button
              data-variant="solid"
              disabled={!props.canNext}
              onClick={() => props.onSelectStep(Math.min(props.steps.length - 1, props.step + 1))}
            >
              {props.nextLabel}
            </Button>
          ) : (
            <Button data-variant="solid" disabled={!props.canFinish} onClick={props.onFinish}>
              {props.finishLabel}
            </Button>
          )}
        </div>
      </DialogContent>
    </Dialog>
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
  const presetFolders = PRESET_FOLDERS.map((f) => ({
    ...f,
    path: detectedById.get(f.id) ?? f.path,
  }));
  const defaultDocsPath = presetFolders.find((f) => f.id === "docs")?.path ?? "~/Documents";

  const [prevOpen, setPrevOpen] = useState(props.open);
  const [step, setStep] = useState(0);
  const [name, setName] = useState(isJa ? "大切なファイル" : "Personal Backup");
  const [selectedPresets, setSelectedPresets] = useState<Array<string>>([defaultDocsPath]);
  const [customPathsText, setCustomPathsText] = useState("");
  const [excludeText, setExcludeText] = useState(
    (props.defaultExcludePatterns ?? BUILTIN_DEFAULT_EXCLUDE_PATTERNS).join("\n"),
  );
  const [savedDefaultExclude, setSavedDefaultExclude] = useState(false);
  const [respectGitignore, setRespectGitignore] = useState(true);
  const [destinationType, setDestinationType] = useState<"local" | "gdrive">("local");
  const [repoPath, setRepoPath] = useState("~/Backups/kura/personal");
  const [mountPoint, setMountPoint] = useState("");
  const [rcloneRemote, setRcloneRemote] = useState("kura-gdrive");
  const [repoSubpath, setRepoSubpath] = useState("KuraBackups/personal");
  const [schedulePreset, setSchedulePreset] = useState<SchedulePreset>("hourly");
  const [scheduleExpr, setScheduleExpr] = useState("hourly");
  const [retention, setRetention] = useState({
    keepLast: 5,
    keepDaily: 14,
    keepWeekly: 8,
    keepMonthly: 12,
  });
  const [password, setPassword] = useState("");
  const [showPassword, setShowPassword] = useState(false);
  const [confirmed, setConfirmed] = useState(false);

  const resetSecrets = () => {
    setPassword("");
    setShowPassword(false);
    setConfirmed(false);
  };

  if (props.open !== prevOpen) {
    setPrevOpen(props.open);
    if (props.open) {
      setStep(0);
      setSelectedPresets([defaultDocsPath]);
      setExcludeText((props.defaultExcludePatterns ?? BUILTIN_DEFAULT_EXCLUDE_PATTERNS).join("\n"));
      setSavedDefaultExclude(false);
    }
    resetSecrets();
  }

  const allPaths = [...selectedPresets, ...parseConfigLines(customPathsText)];
  const excludePatterns = parseConfigLines(excludeText);
  const conflictingSource =
    destinationType === "local"
      ? allPaths.find((src) => isSameOrSubpath(src, repoPath))
      : undefined;
  const isDestinationValid =
    destinationType === "local"
      ? repoPath.trim().length > 0 && !conflictingSource
      : rcloneRemote.trim().length > 0 && repoSubpath.trim().length > 0;
  const effectiveSchedule = schedulePreset === "manual" ? "" : scheduleExpr.trim();
  const hasRetentionError =
    retention.keepLast + retention.keepDaily + retention.keepWeekly + retention.keepMonthly < 1;
  const hasScheduleError = schedulePreset === "custom" && scheduleExpr.trim().length === 0;
  const passwordTooShort = password.length > 0 && password.length < MIN_PASSWORD_LENGTH;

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

  const priorityRules = [
    ui(
      "強制対象パターン（include）：.env / .env.local などの重要ファイルは、除外設定より優先して保存されます。",
      "Forced include patterns: critical files like .env / .env.local override exclusions.",
    ),
    ui(
      "除外パターン（exclude）：上で入力した glob パターンに一致するファイル・フォルダーを除外します。",
      "Exclude patterns: files or folders matching the glob patterns above are skipped.",
    ),
    ui(
      ".gitignore ルール：オンのとき、各フォルダーの .gitignore に一致する項目を除外します。",
      ".gitignore rules: when enabled, items matched by .gitignore are skipped.",
    ),
    ui(
      "それ以外のファイル：対象のフォルダー内にある残りのファイルはすべてバックアップされます。",
      "Remaining files: all other files inside your selected folders are backed up.",
    ),
  ];

  const reviewRows: ReadonlyArray<readonly [string, string, boolean?]> = [
    [ui("設定の名前", "Plan name"), name],
    [ui("対象のフォルダー", "Target folders"), allPaths.join("\n"), true],
    [
      ui("除外パターン", "Exclusions"),
      excludePatterns.length > 0 ? excludePatterns.join("\n") : ui("指定なし", "None"),
      excludePatterns.length > 0,
    ],
    [
      ".gitignore",
      respectGitignore ? ui("ルールに従う", "Follow rules") : ui("従わない", "Ignore"),
    ],
    [ui("保存先の種類", "Destination type"), props.t(`provider.${destinationType}.name`)],
    [
      ui("保存先フォルダー", "Destination"),
      destinationType === "local" ? repoPath : `${rcloneRemote}:${repoSubpath}`,
      true,
    ],
    ...(destinationType === "local"
      ? ([
          [
            ui("接続確認パス", "Mount check path"),
            mountPoint || ui("指定なし", "None"),
            Boolean(mountPoint),
          ],
        ] as const)
      : ([
          [
            ui("書き込み速度上限", "Write speed limit"),
            `${DEFAULT_GDRIVE_UPLOAD_LIMIT.value} ${DEFAULT_GDRIVE_UPLOAD_LIMIT.unit} (${ui(
              `約 ${DEFAULT_GDRIVE_UPLOAD_LIMIT.kib.toLocaleString("ja-JP")} KiB/s`,
              `approx. ${DEFAULT_GDRIVE_UPLOAD_LIMIT.kib.toLocaleString("en-US")} KiB/s`,
            )})`,
            true,
          ],
        ] as const)),
    [ui("実行タイミング", "Schedule"), formatSchedule(effectiveSchedule, props.lang)],
    [
      ui("世代管理", "Retention"),
      ui(
        `直近 ${retention.keepLast} / 日次 ${retention.keepDaily} / 週次 ${retention.keepWeekly} / 月次 ${retention.keepMonthly}`,
        `latest ${retention.keepLast} / daily ${retention.keepDaily} / weekly ${retention.keepWeekly} / monthly ${retention.keepMonthly}`,
      ),
      true,
    ],
  ];

  const providerOptions: ReadonlyArray<readonly [string, string]> = [
    ["local", props.t("provider.local.name")],
    ["gdrive", props.t("provider.gdrive.name")],
  ];

  return (
    <WizardDialog
      open={props.open}
      onOpenChange={(open) => {
        if (!open) {
          resetSecrets();
        }
        props.onOpenChange(open);
      }}
      title={props.t("wizard.first_run.title")}
      description={ui(
        "左から右へ順番に進めるだけで、暗号化バックアップの準備が完了します。",
        "Move left to right through each step to set up your encrypted backup.",
      )}
      steps={[
        ui("名前", "Name"),
        ui("対象のフォルダー", "Folders"),
        ui("保存先", "Destination"),
        ui("実行・世代", "Schedule"),
        ui("パスワード", "Password"),
        ui("確認", "Review"),
      ]}
      step={step}
      onSelectStep={setStep}
      cancelLabel={props.t("dashboard.cancel")}
      backLabel={ui("← 戻る", "← Back")}
      nextLabel={ui("次へ →", "Next →")}
      finishLabel={ui("この内容で設定を作成", "Create backup plan")}
      canNext={canProceed}
      canFinish={
        confirmed &&
        password.length >= MIN_PASSWORD_LENGTH &&
        allPaths.length > 0 &&
        !pathsLimitError &&
        !excludeLimitError &&
        isDestinationValid &&
        !hasRetentionError &&
        !hasScheduleError
      }
      onFinish={() => {
        const submittedPassword = password;
        resetSecrets();
        props.onComplete(
          createDefaultProfile(
            toProfileId(name, "default"),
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
              retention: { ...retention, minKeepGuard: 1 },
            },
          ),
          submittedPassword,
        );
      }}
    >
      {step === 0 && (
        <LabeledField
          label={ui("設定の名前を入力", "Backup plan name")}
          hint={ui("あとからいつでも変更できます。", "You can rename this later at any time.")}
          help={{
            buttonLabel: ui("設定の名前のヘルプ", "Help for backup plan name"),
            title: ui("設定の名前とは", "What is a backup plan name?"),
            body: ui(
              "ホーム画面や履歴一覧で分かりやすく見分けるための名前です。「仕事用ドキュメント」「写真と動画」のように用途ごとに分けて管理できます。",
              "A friendly label shown on your Home screen and history list so you can separate work documents, photos, or projects.",
            ),
            example: ui(
              "例：仕事用ドキュメント / 写真ライブラリ",
              "e.g. Work Docs / Photo Library",
            ),
          }}
        >
          <Input
            value={name}
            onChange={(e) => setName(e.target.value)}
            maxLength={INPUT_LIMITS.profileNameMaxLen}
            placeholder={ui("例：仕事用ドキュメント", "e.g. Work Documents")}
          />
        </LabeledField>
      )}

      {step === 1 && (
        <>
          <div className="stack">
            <span className="row-compact field-label-row">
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
              {presetFolders.map((folder) => (
                <CheckRow
                  key={folder.id}
                  className="card-nested folder-choice"
                  checked={selectedPresets.includes(folder.path)}
                  onChange={(c) =>
                    setSelectedPresets((prev) =>
                      c ? [...prev, folder.path] : prev.filter((p) => p !== folder.path),
                    )
                  }
                >
                  <span className="stack folder-choice-text">
                    <strong>{isJa ? folder.ja : folder.en}</strong>
                    <span title={folder.path}>{folder.path}</span>
                  </span>
                </CheckRow>
              ))}
            </div>
          </div>

          <LineListField
            label={ui(
              "その他のフォルダーパスを入力（任意・1行に1つ）",
              "Additional folder paths (optional, one per line)",
            )}
            help={{
              buttonLabel: ui("その他のフォルダーパスのヘルプ", "Help for custom paths"),
              title: ui("その他のフォルダーを追加する", "Adding custom folders"),
              body: ui(
                "上の選択肢にないフォルダーも対象にしたい場合は、実際のフルパスを 1 行に 1 つずつ入力してください。ここでは * などの glob パターンは使えません。空のままでも次へ進めます。",
                "Enter one exact absolute folder path per line for any extra folders not listed above. Glob patterns (*) cannot be used here.",
              ),
              example: "~/Work\n~/Notes",
            }}
            hint={ui(
              "※ 実パスをそのまま入力（glob パターン不可・# 始まりはコメント）。",
              "Enter exact folder paths only (no glob patterns; # lines are comments).",
            )}
            error={pathsLimitError}
            rows={2}
            maxLength={INPUT_LIMITS.pathsTextMaxLen}
            value={customPathsText}
            onChange={setCustomPathsText}
            placeholder={ui("例：~/Work", "e.g. ~/Work")}
            count={allPaths.length}
            maxCount={INPUT_LIMITS.selectionPathsMaxCount}
          />

          <LineListField
            label={ui(
              "除外パターンを入力（任意・1行に1つ・glob パターン対応）",
              "Exclusion patterns (optional, one per line, glob supported)",
            )}
            help={{
              buttonLabel: ui("除外パターンのヘルプ", "Help for exclusion patterns"),
              title: ui("glob パターンとは？（除外の書き方）", "What are glob patterns?"),
              body: ui(
                "ファイル名やフォルダー名の共通ルールをまとめて指定できる記号記法です。「*」は任意の文字列（/ を除く）、「**」は階層をまたぐ任意のフォルダーを表します。",
                "Wildcard rules to skip unwanted files. '*' matches any characters in a name, and '**' matches across nested folders.",
              ),
              example: "*.tmp\n**/node_modules/**\n**/*.log",
            }}
            hint={ui(
              "※ * や ** などの glob パターン対応（# 始まりはコメント）。",
              "Glob patterns (* and **) are supported here.",
            )}
            error={excludeLimitError}
            maxLength={INPUT_LIMITS.patternsTextMaxLen}
            value={excludeText}
            onChange={(v) => {
              setExcludeText(v);
              setSavedDefaultExclude(false);
            }}
            placeholder={ui("例：**/node_modules/**", "e.g. **/node_modules/**")}
            count={excludePatterns.length}
            maxCount={INPUT_LIMITS.excludePatternsMaxCount}
            action={
              props.onSaveDefaultExclude && (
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
              )
            }
          />

          <div className="row-compact">
            <CheckRow checked={respectGitignore} onChange={setRespectGitignore}>
              <span>{ui(".gitignore のルールに従う", "Follow .gitignore rules")}</span>
            </CheckRow>
            <FieldHelp
              buttonLabel={ui(".gitignore のヘルプ", "Help for .gitignore")}
              title={ui(".gitignore とは？", "What is .gitignore?")}
              body={ui(
                "開発プロジェクト内のビルド成果物やキャッシュなど .gitignore に書かれた不要ファイルを自動で除外します。",
                "Skips build outputs and caches listed in project .gitignore files automatically.",
              )}
              example={ui("例：dist/ や .cache/ を自動除外", "e.g. skips dist/ or .cache/")}
            />
          </div>

          <DisclosureSection
            label={ui("対象の判定優先順位について", "How inclusion & exclusion priority works")}
          >
            <div className="card-nested priority-box">
              <p style={{ margin: "0 0 6px" }}>
                {ui(
                  "複数のルールが重なったときは、上から順に強いルールが優先されます。",
                  "When multiple rules match the same file, higher-priority rules win:",
                )}
              </p>
              <ol className="priority-list">
                {priorityRules.map((rule) => (
                  <li key={rule}>{rule}</li>
                ))}
              </ol>
            </div>
          </DisclosureSection>
        </>
      )}

      {step === 2 && (
        <>
          <LabeledField
            label={ui("保存先の種類を選択", "Select destination type")}
            help={{
              buttonLabel: ui("保存先の種類のヘルプ", "Help for destination type"),
              title: ui("保存先の種類について", "Choosing where to store backups"),
              body: ui(
                "パソコン内や外付けドライブだけでなく、Google ドライブのみへ直接バックアップすることもできます。",
                "Back up to a local/external folder or directly to Google Drive. You can add another destination later.",
              ),
            }}
          >
            <SelectBox
              ariaLabel={ui("保存先の種類", "Destination type")}
              value={destinationType}
              options={providerOptions}
              onChange={(v) => (v === "local" || v === "gdrive") && setDestinationType(v)}
            />
          </LabeledField>
          <DestinationFields
            lang={props.lang}
            type={destinationType}
            repoPath={repoPath}
            onRepoPathChange={setRepoPath}
            mountPoint={mountPoint}
            onMountPointChange={setMountPoint}
            rcloneRemote={rcloneRemote}
            onRcloneRemoteChange={setRcloneRemote}
            repoSubpath={repoSubpath}
            onRepoSubpathChange={setRepoSubpath}
            conflictError={
              conflictingSource
                ? ui(
                    `バックアップ対象のフォルダー（${conflictingSource}）自身やその配下は保存先に指定できません。別の場所を指定してください。`,
                    `Destination cannot be the same as or inside a source folder (${conflictingSource}). Choose a separate location.`,
                  )
                : null
            }
            showHelp
          />
        </>
      )}

      {step === 3 && (
        <>
          <ScheduleFields
            lang={props.lang}
            preset={schedulePreset}
            customSchedule={scheduleExpr}
            onPresetChange={(nextPreset) => {
              setSchedulePreset(nextPreset);
              setScheduleExpr(buildScheduleExpression(nextPreset));
            }}
            onCustomChange={setScheduleExpr}
            selectAriaLabel={ui("バックアップのタイミング", "Backup schedule")}
            label={ui("バックアップのタイミングを選択", "Backup schedule")}
            recommendedLabel
            help={{
              buttonLabel: ui("バックアップタイミングのヘルプ", "Help for backup schedule"),
              title: ui("自動バックアップのタイミング", "Automatic backup schedule"),
              body: ui(
                "OS 標準のスケジューラーで自動実行します。電源が切れていた場合も次回起動時に補完実行されます。",
                "Runs automatically via your OS scheduler and catches up on next boot if missed.",
              ),
              example: ui("おすすめ：毎時 または 毎日", "Recommended: Hourly or Daily"),
            }}
            customError={
              hasScheduleError
                ? ui(
                    "カスタムスケジュールを入力してください。",
                    "Please enter a custom schedule expression.",
                  )
                : null
            }
            customHint={ui(
              "例：毎日 3:00 は「*-*-* 03:00:00」、毎週日曜 2:30 は「Sun *-*-* 02:30:00」",
              "Example: '*-*-* 03:00:00' for 3:00 AM daily, or 'Sun *-*-* 02:30:00' for Sundays.",
            )}
          />
          <div className="stack">
            <span className="row-compact field-label-row">
              <strong style={{ fontSize: 13 }}>
                {ui("世代管理（過去の履歴を残す数）", "Retention policy (snapshots to keep)")}
              </strong>
              <FieldHelp
                buttonLabel={ui("世代管理のヘルプ", "Help for retention policy")}
                title={ui("世代管理とは？", "How retention works")}
                body={ui(
                  "「直近」「日次」「週次」「月次」ごとに残す履歴の数を決め、古い履歴を自動整理します。",
                  "Sets how many recent, daily, weekly, and monthly snapshots to retain.",
                )}
                example={ui(
                  "既定：直近 5 件・日次 14 日・週次 8 週・月次 12 か月",
                  "Default: 5 latest, 14 daily, 8 weekly, 12 monthly",
                )}
              />
            </span>
            <RetentionFields
              retention={retention}
              lang={props.lang}
              onChange={(k, v) => setRetention((p) => ({ ...p, [k]: v }))}
            />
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
          <PasswordField
            lang={props.lang}
            label={ui(
              "暗号化パスワードを入力（12文字以上）",
              "Encryption password (12+ characters)",
            )}
            help={{
              buttonLabel: ui("暗号化パスワードのヘルプ", "Help for encryption password"),
              title: ui("暗号化パスワードの役割", "Why this password matters"),
              body: ui(
                "すべてのバックアップはこのパスワードで暗号化されます。忘れると復元できなくなるため必ず控えを残してください。",
                "All backups are encrypted with this password. Lost passwords cannot be recovered.",
              ),
            }}
            value={password}
            onChange={setPassword}
            showPassword={showPassword}
            onToggleShow={() => setShowPassword((prev) => !prev)}
            autoComplete="new-password"
            placeholder={ui(
              "例：強力なパスフレーズや複数行の暗号鍵を入力・貼り付け",
              "e.g. a strong passphrase or multiline key (12+ characters)",
            )}
            error={
              passwordTooShort
                ? ui(
                    "安全のため、暗号化パスワードは 12 文字以上で入力してください。",
                    "Encryption password must be at least 12 characters.",
                  )
                : null
            }
            withGenerator
          />
          <CheckRow checked={confirmed} onChange={setConfirmed}>
            <span>{props.t("wizard.first_run.confirm_backup")}</span>
          </CheckRow>
        </>
      )}

      {step === 5 && (
        <dl className="card-nested summary-dl">
          {reviewRows.map(([label, value, mono]) => (
            <span key={label} style={{ display: "contents" }}>
              <dt>{label}</dt>
              <dd className={mono ? "mono" : undefined}>{value}</dd>
            </span>
          ))}
        </dl>
      )}
    </WizardDialog>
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

  if (props.open !== prevOpen) {
    setPrevOpen(props.open);
    if (props.open) {
      setStep(0);
    }
    setPassword("");
    setShowPassword(false);
  }

  return (
    <WizardDialog
      open={props.open}
      onOpenChange={(open) => {
        if (!open) {
          setPassword("");
          setShowPassword(false);
        }
        props.onOpenChange(open);
      }}
      title={props.t("wizard.connect.title")}
      description={ui(
        "別のパソコンや以前使っていた保存先を読み込んで、復元やバックアップ再開ができます。",
        "Load an existing backup folder or Google Drive destination to restore or continue backups.",
      )}
      steps={[ui("保存先", "Location"), ui("パスワード", "Password"), ui("使い方", "Mode")]}
      step={step}
      onSelectStep={setStep}
      cancelLabel={props.t("dashboard.cancel")}
      backLabel={ui("← 戻る", "← Back")}
      nextLabel={ui("次へ →", "Next →")}
      finishLabel={ui("このバックアップを読み込む", "Load this backup")}
      canNext={
        (step === 0 && Boolean(name.trim() && repoLocation.trim())) ||
        (step === 1 && Boolean(password))
      }
      canFinish={Boolean(password)}
      onFinish={() => {
        const id = toProfileId(name, "migrated");
        const tgt = createDefaultProfile(
          id,
          name.trim(),
          [],
          repoLocation.trim(),
          "",
          ".kura-target",
          {
            primaryType: provider,
            rcloneRemote: "kura-gdrive",
            repoSubpath: repoLocation.trim(),
          },
        ).targets[0];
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
      {step === 0 && (
        <>
          <LabeledField
            label={ui("設定の名前を入力", "Display name")}
            help={{
              buttonLabel: ui("設定の名前のヘルプ", "Help for display name"),
              title: ui("表示名", "Display name"),
              body: ui(
                "ホーム画面で識別するための名前です。保存先の中身には影響しません。",
                "Label shown inside Kura to identify this connected backup.",
              ),
            }}
          >
            <Input
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder={ui("例：引き継ぎバックアップ", "e.g. Migrated Backup")}
            />
          </LabeledField>
          <LabeledField
            label={ui("保存先の種類を選択", "Select storage type")}
            help={{
              buttonLabel: ui("保存先の種類のヘルプ", "Help for storage type"),
              title: ui("保存先の種類", "Storage type"),
              body: ui(
                "パソコン内・外付けドライブか Google ドライブかを選びます。",
                "Choose local/external drive or Google Drive depending on where your backup lives.",
              ),
            }}
          >
            <SelectBox
              ariaLabel={ui("保存先の種類", "Storage type")}
              value={provider}
              options={[
                ["local", props.t("provider.local.name")],
                ["gdrive", props.t("provider.gdrive.name")],
              ]}
              onChange={(v) => (v === "local" || v === "gdrive") && setProvider(v)}
            />
          </LabeledField>
          <LabeledField
            label={
              provider === "local"
                ? ui("保存先フォルダーのパスを入力", "Enter folder path")
                : ui("Google ドライブ上のフォルダー名を入力", "Enter Google Drive folder")
            }
            help={{
              buttonLabel: ui("保存先の場所のヘルプ", "Help for location"),
              title: ui("保存先の場所", "Backup location"),
              body: ui(
                "すでにバックアップデータが保存されているフォルダーの場所を入力してください。",
                "Enter the exact path or folder containing your existing backup.",
              ),
              example: provider === "local" ? "~/Backups/kura/old" : "KuraBackups/work",
            }}
          >
            <Input
              value={repoLocation}
              onChange={(e) => setRepoLocation(e.target.value)}
              placeholder={
                provider === "local"
                  ? ui("例：~/Backups/kura/old", "e.g. ~/Backups/kura/old")
                  : ui("例：KuraBackups/work", "e.g. KuraBackups/work")
              }
            />
          </LabeledField>
        </>
      )}

      {step === 1 && (
        <PasswordField
          lang={props.lang}
          label={props.t("wizard.connect.step2")}
          help={{
            buttonLabel: ui("暗号化パスワードのヘルプ", "Help for password"),
            title: ui("既存の暗号化パスワード", "Existing encryption password"),
            body: ui(
              "この保存先を最初に作成したときに設定した暗号化パスワードを入力します。",
              "Enter the encryption password that was set when this backup was originally created.",
            ),
          }}
          value={password}
          onChange={setPassword}
          showPassword={showPassword}
          onToggleShow={() => setShowPassword((prev) => !prev)}
          autoComplete="current-password"
          placeholder={ui(
            "既存の暗号化パスワードを入力",
            "Enter your existing encryption password",
          )}
        />
      )}

      {step === 2 && (
        <LabeledField
          label={props.t("wizard.connect.step3")}
          help={{
            buttonLabel: ui("使い方のヘルプ", "Help for mode"),
            title: ui("復元専用と書き込み許可の違い", "Restore-only vs Restore & Backup"),
            body: ui(
              "迷ったら安全な「復元専用（読み取りのみ）」がおすすめです。過去のファイルを取り出すだけなら、誤ってデータを上書きする心配がありません。",
              "Choose Restore-only if you only want to browse and recover files safely without writing new backups.",
            ),
          }}
        >
          <SelectBox
            ariaLabel={ui("使い方", "Mode")}
            value={mode}
            options={[
              ["restore_only", props.t("profiles.mode.restore_only")],
              ["read_write", props.t("profiles.mode.read_write")],
            ]}
            onChange={(v) => (v === "restore_only" || v === "read_write") && setMode(v)}
          />
        </LabeledField>
      )}
    </WizardDialog>
  );
}
