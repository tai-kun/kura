import { Button } from "@ui-sdk/react/button";
import { Checkbox, CheckboxIndicator } from "@ui-sdk/react/checkbox";
import { Field, FieldLabel } from "@ui-sdk/react/field";
import { Input } from "@ui-sdk/react/input";
import { Textarea } from "@ui-sdk/react/textarea";
import { useState } from "react";
import {
  INPUT_LIMITS,
  parseConfigLines,
  validateLineItems,
  validateTextareaRawSize,
} from "../lib/limits";
import { isSameOrSubpath } from "../lib/passwordGenerator";
import type { Language, TargetConfig } from "../types/kura";
import { FieldHelp } from "./FieldHelp";

type SchedulePreset = "hourly" | "daily" | "weekly" | "manual" | "custom";

function detectSchedulePreset(schedule: string): SchedulePreset {
  const trimmed = schedule.trim();
  if (trimmed === "") {
    return "manual";
  }
  if (trimmed === "hourly" || trimmed === "daily" || trimmed === "weekly") {
    return trimmed;
  }
  return "custom";
}

function parseNonNegativeInt(raw: string, max: number): number {
  const parsed = Number.parseInt(raw, 10);
  if (Number.isNaN(parsed) || parsed < 0) {
    return 0;
  }
  return Math.min(max, parsed);
}

function stringOption(options: TargetConfig["options"], key: string): string {
  const val = options[key];
  return typeof val === "string" ? val : "";
}

export function getTargetValidationError(
  target: TargetConfig,
  primary: TargetConfig | undefined,
  lang: Language,
): string | null {
  const ui = (ja: string, en: string) => (lang === "ja" ? ja : en);
  const effectiveSelection =
    !target.primary && (target.inheritSelection ?? true) && primary
      ? primary.selection
      : target.selection;
  const effectiveRetention =
    !target.primary && (target.inheritRetention ?? true) && primary
      ? primary.retention
      : target.retention;

  if (target.type === "local") {
    const repoPath = stringOption(target.options, "repo_path").trim();
    if (!repoPath) {
      return ui("保存先フォルダーパスを入力してください。", "Destination folder path is required.");
    }
    const conflict = effectiveSelection.paths.find((src) => isSameOrSubpath(src, repoPath));
    if (conflict) {
      return ui(
        `バックアップ対象のフォルダー（${conflict}）自身やその配下は保存先に指定できません。`,
        `Destination cannot be the same as or inside source folder (${conflict}).`,
      );
    }
  } else if (target.type === "gdrive") {
    if (!stringOption(target.options, "rclone_remote").trim()) {
      return ui("rclone リモート名を入力してください。", "rclone remote name is required.");
    }
    if (!stringOption(target.options, "repo_subpath").trim()) {
      return ui(
        "Google ドライブ上の保存先フォルダーを入力してください。",
        "Google Drive folder path is required.",
      );
    }
  }

  const pathsErr = validateLineItems(
    effectiveSelection.paths,
    INPUT_LIMITS.selectionPathsMaxCount,
    INPUT_LIMITS.pathMaxLen,
    "対象のフォルダー",
    "Target folders",
    lang,
  );
  if (pathsErr) {
    return pathsErr;
  }
  const excludeErr = validateLineItems(
    effectiveSelection.exclude,
    INPUT_LIMITS.excludePatternsMaxCount,
    INPUT_LIMITS.patternMaxLen,
    "除外パターン",
    "Exclusion patterns",
    lang,
  );
  if (excludeErr) {
    return excludeErr;
  }
  const includeErr = validateLineItems(
    effectiveSelection.include,
    INPUT_LIMITS.includePatternsMaxCount,
    INPUT_LIMITS.patternMaxLen,
    "強制対象パターン",
    "Force-include patterns",
    lang,
  );
  if (includeErr) {
    return includeErr;
  }

  const totalRetention =
    effectiveRetention.keepLast +
    effectiveRetention.keepDaily +
    effectiveRetention.keepWeekly +
    effectiveRetention.keepMonthly;
  if (target.enabled && target.mode === "read_write" && totalRetention < 1) {
    return ui(
      "安全のため、世代管理のいずれかに 1 以上の値を指定してください。",
      "At least one retention count must be 1 or greater.",
    );
  }

  return null;
}

export function TargetEditor(props: {
  target: TargetConfig;
  primary?: TargetConfig;
  lang: Language;
  isDirty?: boolean;
  onChange: (next: TargetConfig) => void;
  onSave?: () => void;
  onReset?: () => void;
  onSaveDefaultExclude?: (patterns: ReadonlyArray<string>) => void;
}) {
  const {
    target,
    primary,
    lang,
    isDirty = false,
    onChange,
    onSave,
    onReset,
    onSaveDefaultExclude,
  } = props;
  const [savedDefault, setSavedDefault] = useState(false);
  const [syncKey, setSyncKey] = useState(`${target.id}:${String(isDirty)}`);
  const [pathsText, setPathsText] = useState(target.selection.paths.join("\n"));
  const [excludeText, setExcludeText] = useState(target.selection.exclude.join("\n"));
  const [includeText, setIncludeText] = useState(target.selection.include.join("\n"));

  const currentSyncKey = `${target.id}:${String(isDirty)}`;
  if (currentSyncKey !== syncKey) {
    setSyncKey(currentSyncKey);
    if (!isDirty) {
      setPathsText(target.selection.paths.join("\n"));
      setExcludeText(target.selection.exclude.join("\n"));
      setIncludeText(target.selection.include.join("\n"));
    }
  }
  const isJa = lang === "ja";
  const ui = (ja: string, en: string) => (isJa ? ja : en);

  const inheritSelection = !target.primary && (target.inheritSelection ?? true);
  const inheritRetention = !target.primary && (target.inheritRetention ?? true);
  const effectiveSelection = inheritSelection && primary ? primary.selection : target.selection;
  const effectiveRetention = inheritRetention && primary ? primary.retention : target.retention;

  const schedulePreset = detectSchedulePreset(target.schedule);
  const repoPath = stringOption(target.options, "repo_path");
  const mountPoint = stringOption(target.options, "mount_point");
  const rcloneRemote = stringOption(target.options, "rclone_remote");
  const repoSubpath = stringOption(target.options, "repo_subpath");

  const rawSizeError =
    validateTextareaRawSize(
      pathsText,
      INPUT_LIMITS.pathsTextMaxLen,
      "対象のフォルダー",
      "Target folders",
      lang,
    ) ??
    validateTextareaRawSize(
      excludeText,
      INPUT_LIMITS.patternsTextMaxLen,
      "除外パターン",
      "Exclusion patterns",
      lang,
    ) ??
    validateTextareaRawSize(
      includeText,
      INPUT_LIMITS.patternsTextMaxLen,
      "強制対象パターン",
      "Force-include patterns",
      lang,
    );
  const validationError = rawSizeError ?? getTargetValidationError(target, primary, lang);

  const updateOption = (key: string, value: string) => {
    onChange({
      ...target,
      options: {
        ...target.options,
        [key]: value,
      },
    });
  };

  return (
    <div className="target-editor-panel">
      <div className="target-editor-section">
        <strong className="target-editor-heading">{ui("保存先の設定", "Destination")}</strong>
        {target.type === "local" ? (
          <div className="grid-2">
            <Field>
              <FieldLabel>{ui("保存先フォルダーパス", "Destination folder path")}</FieldLabel>
              <Input
                maxLength={INPUT_LIMITS.pathMaxLen}
                value={repoPath}
                onChange={(e) => updateOption("repo_path", e.target.value)}
                placeholder={ui(
                  "例：/var/backups/kura/personal",
                  "e.g. /var/backups/kura/personal",
                )}
              />
            </Field>
            <Field>
              <FieldLabel>{ui("接続確認パス（任意）", "Mount check path (optional)")}</FieldLabel>
              <Input
                maxLength={INPUT_LIMITS.pathMaxLen}
                value={mountPoint}
                onChange={(e) => updateOption("mount_point", e.target.value)}
                placeholder={ui("例：/mnt/backup（不要なら空欄）", "e.g. /mnt/backup (optional)")}
              />
            </Field>
          </div>
        ) : (
          <div className="grid-2">
            <Field>
              <FieldLabel>
                {ui("Google ドライブ上の保存先フォルダー", "Google Drive folder path")}
              </FieldLabel>
              <Input
                maxLength={INPUT_LIMITS.pathMaxLen}
                value={repoSubpath}
                onChange={(e) => updateOption("repo_subpath", e.target.value)}
                placeholder={ui("例：KuraBackups/personal", "e.g. KuraBackups/personal")}
              />
            </Field>
            <Field>
              <FieldLabel>{ui("rclone リモート名", "rclone remote name")}</FieldLabel>
              <Input
                maxLength={INPUT_LIMITS.pathMaxLen}
                value={rcloneRemote}
                onChange={(e) => updateOption("rclone_remote", e.target.value)}
                placeholder={ui("例：kura-gdrive", "e.g. kura-gdrive")}
              />
            </Field>
          </div>
        )}
      </div>

      <div className="target-editor-section">
        <strong className="target-editor-heading">
          {ui("対象のフォルダーと除外設定", "Target folders & exclusions")}
        </strong>
        {inheritSelection ? (
          <>
            <p className="field-hint" style={{ marginTop: 0 }}>
              {ui(
                "基本の保存先と同期中です。上の「基本と同じフォルダーを対象にする」スイッチをオフにすると、この保存先だけの対象フォルダーや除外ルールを設定できます。",
                "Synced with primary destination. Turn off the inherit switch above to customize folders and exclusions for this destination.",
              )}
            </p>
            <dl className="detail-grid">
              <dt>{ui("対象のフォルダー", "Target folders")}</dt>
              <dd>{effectiveSelection.paths.join(", ") || ui("指定なし", "None")}</dd>
              <dt>{ui("除外パターン", "Exclusions")}</dt>
              <dd>{effectiveSelection.exclude.join(", ") || ui("指定なし", "None")}</dd>
              <dt>.gitignore</dt>
              <dd>
                {effectiveSelection.respectGitignore
                  ? ui("ルールに従う", "Follow rules")
                  : ui("従わない", "Ignore")}
              </dd>
            </dl>
          </>
        ) : (
          <div className="stack">
            <Field>
              <span className="field-label-row">
                <FieldLabel>
                  {ui(
                    "対象のフォルダー（1行に1つ・glob 不可・# 始まりはコメント）",
                    "Target folders (one per line, exact paths)",
                  )}
                </FieldLabel>
              </span>
              <Textarea
                rows={3}
                maxLength={INPUT_LIMITS.pathsTextMaxLen}
                aria-label={`${target.id} ${ui("対象のフォルダー", "Target folders")}`}
                value={pathsText}
                onChange={(e) => {
                  setPathsText(e.target.value);
                  onChange({
                    ...target,
                    selection: {
                      ...target.selection,
                      paths: parseConfigLines(e.target.value),
                    },
                  });
                }}
                placeholder={ui("例：/home/user/Documents", "e.g. /home/user/Documents")}
              />
              <div className="field-meta-row">
                <span
                  className={`field-count${target.selection.paths.length > INPUT_LIMITS.selectionPathsMaxCount ? " over" : ""}`}
                >
                  {target.selection.paths.length} / {INPUT_LIMITS.selectionPathsMaxCount}
                </span>
              </div>
            </Field>

            <div className="grid-2">
              <Field>
                <span className="field-label-row">
                  <FieldLabel>
                    {ui(
                      "除外パターン（1行に1つ・glob 対応・# 始まりはコメント）",
                      "Exclusion patterns (one per line, glob)",
                    )}
                  </FieldLabel>
                  <FieldHelp
                    buttonLabel={ui("除外パターンのヘルプ", "Help for exclusions")}
                    title={ui("glob パターンでの除外", "Glob exclusion patterns")}
                    body={ui(
                      "「*」は任意の文字列（/ を除く）、「**」は階層をまたぐ任意のフォルダーを表します。",
                      "'*' matches characters within a path segment; '**' matches across nested folders.",
                    )}
                    example={"**/node_modules/**\n**/*.tmp"}
                  />
                </span>
                <Textarea
                  rows={3}
                  maxLength={INPUT_LIMITS.patternsTextMaxLen}
                  aria-label={`${target.id} ${ui("除外パターン", "Exclusion patterns")}`}
                  value={excludeText}
                  onChange={(e) => {
                    setSavedDefault(false);
                    setExcludeText(e.target.value);
                    onChange({
                      ...target,
                      selection: {
                        ...target.selection,
                        exclude: parseConfigLines(e.target.value),
                      },
                    });
                  }}
                  placeholder={ui("例：**/node_modules/**", "e.g. **/node_modules/**")}
                />
                <div className="field-meta-row">
                  <span
                    className={`field-count${target.selection.exclude.length > INPUT_LIMITS.excludePatternsMaxCount ? " over" : ""}`}
                  >
                    {target.selection.exclude.length} / {INPUT_LIMITS.excludePatternsMaxCount}
                  </span>
                  {onSaveDefaultExclude && (
                    <Button
                      type="button"
                      className="btn-compact"
                      disabled={
                        target.selection.exclude.length > INPUT_LIMITS.excludePatternsMaxCount
                      }
                      onClick={() => {
                        onSaveDefaultExclude(target.selection.exclude);
                        setSavedDefault(true);
                      }}
                    >
                      {savedDefault
                        ? ui("既定値として保存しました", "Saved as default")
                        : ui("既定値として保存", "Save as default")}
                    </Button>
                  )}
                </div>
              </Field>

              <Field>
                <span className="field-label-row">
                  <FieldLabel>
                    {ui(
                      "強制対象パターン（任意・1行に1つ）",
                      "Force-include patterns (optional, one per line)",
                    )}
                  </FieldLabel>
                  <FieldHelp
                    buttonLabel={ui("強制対象パターンのヘルプ", "Help for force-include")}
                    title={ui("強制対象パターンとは", "Force-include patterns")}
                    body={ui(
                      "除外ルールや .gitignore より優先して必ずバックアップしたいファイルを指定します。",
                      "Files matching these patterns are always backed up even if excluded by exclude patterns or .gitignore.",
                    )}
                    example={"**/.env\n**/.env.local"}
                  />
                </span>
                <Textarea
                  rows={3}
                  maxLength={INPUT_LIMITS.patternsTextMaxLen}
                  aria-label={`${target.id} ${ui("強制対象パターン", "Force-include patterns")}`}
                  value={includeText}
                  onChange={(e) => {
                    setIncludeText(e.target.value);
                    onChange({
                      ...target,
                      selection: {
                        ...target.selection,
                        include: parseConfigLines(e.target.value),
                      },
                    });
                  }}
                  placeholder={ui("例：**/.env", "e.g. **/.env")}
                />
              </Field>
            </div>

            <label className="toggle-label">
              <Checkbox
                checked={target.selection.respectGitignore}
                onCheckedChange={(c) =>
                  onChange({
                    ...target,
                    selection: {
                      ...target.selection,
                      respectGitignore: c === true,
                    },
                  })
                }
              >
                <CheckboxIndicator />
              </Checkbox>
              <span>{ui(".gitignore のルールに従う", "Follow .gitignore rules")}</span>
            </label>
          </div>
        )}
      </div>

      <div className="target-editor-section">
        <strong className="target-editor-heading">
          {ui("実行タイミングと世代管理", "Schedule & retention")}
        </strong>
        <div className="grid-2">
          <Field>
            <FieldLabel>{ui("バックアップのタイミング", "Backup schedule")}</FieldLabel>
            <select
              className="native-select"
              aria-label={`${target.id} ${ui("バックアップのタイミング", "Backup schedule")}`}
              value={schedulePreset}
              onChange={(e) => {
                const val = e.target.value;
                if (val === "manual") {
                  onChange({ ...target, schedule: "" });
                } else if (val === "hourly" || val === "daily" || val === "weekly") {
                  onChange({ ...target, schedule: val });
                } else if (val === "custom") {
                  onChange({ ...target, schedule: "*-*-* 03:00:00" });
                }
              }}
            >
              <option value="hourly">{ui("毎時（1時間ごと）", "Hourly")}</option>
              <option value="daily">{ui("毎日", "Daily")}</option>
              <option value="weekly">{ui("毎週", "Weekly")}</option>
              <option value="manual">{ui("手動のみ（自動実行しない）", "Manual only")}</option>
              <option value="custom">{ui("カスタム（OnCalendar 書式）", "Custom")}</option>
            </select>
          </Field>

          <Field>
            <FieldLabel>
              {ui("通信速度上限（KiB/s・0 で無制限）", "Upload cap (KiB/s, 0 = unlimited)")}
            </FieldLabel>
            <Input
              type="number"
              min={0}
              max={1_000_000}
              value={String(target.recovery.uploadLimitKiB)}
              onChange={(e) =>
                onChange({
                  ...target,
                  recovery: {
                    ...target.recovery,
                    uploadLimitKiB: parseNonNegativeInt(e.target.value, 1_000_000),
                  },
                })
              }
            />
          </Field>
        </div>

        {schedulePreset === "custom" && (
          <Field>
            <FieldLabel>
              {ui("カスタムスケジュール（OnCalendar 書式）", "Custom schedule (OnCalendar)")}
            </FieldLabel>
            <Input
              maxLength={INPUT_LIMITS.scheduleMaxLen}
              value={target.schedule}
              onChange={(e) => onChange({ ...target, schedule: e.target.value })}
              placeholder={ui("例：*-*-* 03:00:00", "e.g. *-*-* 03:00:00")}
            />
          </Field>
        )}

        {inheritRetention ? (
          <dl className="detail-grid">
            <dt>{ui("世代管理", "Retention")}</dt>
            <dd>
              {ui(
                `直近 ${effectiveRetention.keepLast} / 日次 ${effectiveRetention.keepDaily} / 週次 ${effectiveRetention.keepWeekly} / 月次 ${effectiveRetention.keepMonthly}（基本の保存先と同期中）`,
                `latest ${effectiveRetention.keepLast} / daily ${effectiveRetention.keepDaily} / weekly ${effectiveRetention.keepWeekly} / monthly ${effectiveRetention.keepMonthly} (synced with primary)`,
              )}
            </dd>
          </dl>
        ) : (
          <div className="retention-grid">
            <Field>
              <FieldLabel>{ui("直近の履歴", "Latest snapshots")}</FieldLabel>
              <div className="retention-input-row">
                <Input
                  type="number"
                  min={0}
                  max={365}
                  value={String(target.retention.keepLast)}
                  onChange={(e) =>
                    onChange({
                      ...target,
                      retention: {
                        ...target.retention,
                        keepLast: parseNonNegativeInt(e.target.value, 365),
                      },
                    })
                  }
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
                  value={String(target.retention.keepDaily)}
                  onChange={(e) =>
                    onChange({
                      ...target,
                      retention: {
                        ...target.retention,
                        keepDaily: parseNonNegativeInt(e.target.value, 365),
                      },
                    })
                  }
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
                  value={String(target.retention.keepWeekly)}
                  onChange={(e) =>
                    onChange({
                      ...target,
                      retention: {
                        ...target.retention,
                        keepWeekly: parseNonNegativeInt(e.target.value, 365),
                      },
                    })
                  }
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
                  value={String(target.retention.keepMonthly)}
                  onChange={(e) =>
                    onChange({
                      ...target,
                      retention: {
                        ...target.retention,
                        keepMonthly: parseNonNegativeInt(e.target.value, 365),
                      },
                    })
                  }
                />
                <span className="retention-unit">{ui("か月分", "months")}</span>
              </div>
            </Field>
          </div>
        )}
      </div>

      {validationError && (
        <p className="field-error" role="alert">
          {validationError}
        </p>
      )}

      {onSave && (
        <div className="target-editor-footer">
          <span className="field-hint" style={{ margin: 0 }}>
            {validationError
              ? ui(
                  "上のエラーを修正してから保存してください。",
                  "Fix the error above before saving.",
                )
              : isDirty
                ? ui("未保存の変更があります。", "You have unsaved changes.")
                : ui("変更すると保存できます。", "Edit fields above to save.")}
          </span>
          <div className="row-compact">
            {onReset && (
              <Button type="button" disabled={!isDirty} onClick={onReset}>
                {ui("変更を破棄", "Discard")}
              </Button>
            )}
            <Button
              type="button"
              data-variant="solid"
              disabled={!isDirty || Boolean(validationError)}
              onClick={onSave}
            >
              {ui("この保存先の設定を保存", "Save destination settings")}
            </Button>
          </div>
        </div>
      )}
    </div>
  );
}
