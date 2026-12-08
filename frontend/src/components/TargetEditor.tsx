import { Button } from "@ui-sdk/solid/button";
import { Input } from "@ui-sdk/solid/input";
import { Show, createMemo, createSignal } from "solid-js";
import {
  INPUT_LIMITS,
  UPLOAD_LIMIT_UNITS,
  convertUploadLimitToKiB,
  parseConfigLines,
  resolveUploadLimitDisplay,
  validateLineItems,
  validateTextareaRawSize,
} from "../lib/limits";
import { isSameOrSubpath } from "../lib/passwordGenerator";
import type { Language, TargetConfig, UploadLimitUnit } from "../types/kura";
import {
  CheckRow,
  DestinationFields,
  DisclosureSection,
  LabeledField,
  LineListField,
  RetentionFields,
  ScheduleFields,
  SelectBox,
  buildScheduleExpression,
  detectSchedulePreset,
  parseClampedInt,
} from "./FormControls";
import type { SchedulePreset } from "./FormControls";

const UPLOAD_LIMIT_UNIT_OPTIONS: ReadonlyArray<readonly [UploadLimitUnit, string]> =
  UPLOAD_LIMIT_UNITS.map((unit) => [unit, unit] as const);

function isUploadLimitUnit(value: string): value is UploadLimitUnit {
  return value === "kbps" || value === "Mbps" || value === "KiB" || value === "MiB";
}

function stringOption(options: TargetConfig["options"], key: string): string {
  const val = options[key];
  return typeof val === "string" ? val : "";
}

interface SyncedTextState {
  id: string;
  dirty: boolean;
  inherit: boolean;
  text: string;
}

function sameSyncedText(prev: SyncedTextState, next: SyncedTextState): boolean {
  if (next.dirty && prev.id === next.id && prev.inherit === next.inherit) {
    return true;
  }
  return (
    prev.id === next.id &&
    prev.dirty === next.dirty &&
    prev.inherit === next.inherit &&
    prev.text === next.text
  );
}

interface SyncedScheduleState {
  id: string;
  dirty: boolean;
  schedule: string;
}

function sameSyncedSchedule(prev: SyncedScheduleState, next: SyncedScheduleState): boolean {
  if (next.dirty && prev.id === next.id) {
    return true;
  }
  return prev.id === next.id && prev.dirty === next.dirty && prev.schedule === next.schedule;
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

  const lineErr =
    validateLineItems(
      effectiveSelection.paths,
      INPUT_LIMITS.selectionPathsMaxCount,
      INPUT_LIMITS.pathMaxLen,
      "対象のフォルダー",
      "Target folders",
      lang,
    ) ??
    validateLineItems(
      effectiveSelection.exclude,
      INPUT_LIMITS.excludePatternsMaxCount,
      INPUT_LIMITS.patternMaxLen,
      "除外パターン",
      "Exclusion patterns",
      lang,
    ) ??
    validateLineItems(
      effectiveSelection.include,
      INPUT_LIMITS.includePatternsMaxCount,
      INPUT_LIMITS.patternMaxLen,
      "強制対象パターン",
      "Force-include patterns",
      lang,
    );
  if (lineErr) {
    return lineErr;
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
  const isDirty = () => Boolean(props.isDirty);
  const isMirror = () => props.target.type === "gdrive";
  const inheritSelection = () => !props.target.primary && (props.target.inheritSelection ?? true);
  const inheritRetention = () => !props.target.primary && (props.target.inheritRetention ?? true);
  const ui = (ja: string, en: string) => (props.lang === "ja" ? ja : en);

  const syncedPaths = createMemo<SyncedTextState>(
    () => ({
      id: props.target.id,
      dirty: isDirty(),
      inherit: inheritSelection(),
      text: props.target.selection.paths.join("\n"),
    }),
    { equals: sameSyncedText },
  );
  const syncedExclude = createMemo<SyncedTextState>(
    () => ({
      id: props.target.id,
      dirty: isDirty(),
      inherit: inheritSelection(),
      text: props.target.selection.exclude.join("\n"),
    }),
    { equals: sameSyncedText },
  );
  const syncedInclude = createMemo<SyncedTextState>(
    () => ({
      id: props.target.id,
      dirty: isDirty(),
      inherit: inheritSelection(),
      text: props.target.selection.include.join("\n"),
    }),
    { equals: sameSyncedText },
  );
  const syncedSchedule = createMemo<SyncedScheduleState>(
    () => ({
      id: props.target.id,
      dirty: isDirty(),
      schedule: props.target.schedule,
    }),
    { equals: sameSyncedSchedule },
  );

  const [savedDefault, setSavedDefault] = createSignal(false);
  const [pathsText, setPathsText] = createSignal(() => syncedPaths().text);
  const [excludeText, setExcludeText] = createSignal(() => syncedExclude().text);
  const [includeText, setIncludeText] = createSignal(() => syncedInclude().text);
  const [schedulePreset, setSchedulePreset] = createSignal<SchedulePreset>(() =>
    detectSchedulePreset(syncedSchedule().schedule),
  );

  const effectiveSelection = () =>
    inheritSelection() && props.primary ? props.primary.selection : props.target.selection;
  const effectiveRetention = () =>
    inheritRetention() && props.primary ? props.primary.retention : props.target.retention;
  const mountPoint = () => stringOption(props.target.options, "mount_point");

  const limitDisplay = createMemo(() => resolveUploadLimitDisplay(props.target.recovery));
  const effectiveLimitKiB = createMemo(() =>
    convertUploadLimitToKiB(limitDisplay().value, limitDisplay().unit),
  );
  const speedLimitHint = createMemo(() => {
    const ld = limitDisplay();
    const show = (ld.unit === "kbps" || ld.unit === "Mbps") && ld.value > 0;
    return show
      ? ui(
          `実効上限: 約 ${effectiveLimitKiB().toLocaleString("ja-JP")} KiB/s`,
          `Effective limit: approx. ${effectiveLimitKiB().toLocaleString("en-US")} KiB/s`,
        )
      : undefined;
  });

  const validationError = createMemo(
    () =>
      validateTextareaRawSize(
        pathsText(),
        INPUT_LIMITS.pathsTextMaxLen,
        "対象のフォルダー",
        "Target folders",
        props.lang,
      ) ??
      validateTextareaRawSize(
        excludeText(),
        INPUT_LIMITS.patternsTextMaxLen,
        "除外パターン",
        "Exclusion patterns",
        props.lang,
      ) ??
      validateTextareaRawSize(
        includeText(),
        INPUT_LIMITS.patternsTextMaxLen,
        "強制対象パターン",
        "Force-include patterns",
        props.lang,
      ) ??
      getTargetValidationError(props.target, props.primary, props.lang),
  );

  const updateOption = (key: string, value: string) =>
    props.onChange({ ...props.target, options: { ...props.target.options, [key]: value } });
  const updateSelection = (patch: Partial<TargetConfig["selection"]>) =>
    props.onChange({ ...props.target, selection: { ...props.target.selection, ...patch } });
  const updateUploadLimit = (nextValue: number, nextUnit: UploadLimitUnit) => {
    props.onChange({
      ...props.target,
      recovery: {
        ...props.target.recovery,
        uploadLimitValue: nextValue,
        uploadLimitUnit: nextUnit,
        uploadLimitKiB: convertUploadLimitToKiB(nextValue, nextUnit),
      },
    });
  };

  const advancedCount = () =>
    Number(props.target.type === "local" && mountPoint().trim().length > 0) +
    Number(!inheritSelection() && props.target.selection.include.length > 0) +
    Number(props.target.recovery.uploadLimitKiB > 0);

  return (
    <div class="stack target-editor-panel">
      <div class="stack target-editor-section">
        <strong class="target-editor-heading">{ui("保存先の設定", "Destination")}</strong>
        <DestinationFields
          lang={props.lang}
          type={props.target.type}
          repoPath={stringOption(props.target.options, "repo_path")}
          onRepoPathChange={(v) => updateOption("repo_path", v)}
          rcloneRemote={stringOption(props.target.options, "rclone_remote")}
          onRcloneRemoteChange={(v) => updateOption("rclone_remote", v)}
          repoSubpath={stringOption(props.target.options, "repo_subpath")}
          onRepoSubpathChange={(v) => updateOption("repo_subpath", v)}
          layout="grid"
        />
      </div>

      <Show when={!isMirror()}>
        <div class="stack target-editor-section">
          <strong class="target-editor-heading">
            {ui("対象のフォルダーと除外設定", "Target folders & exclusions")}
          </strong>
          <Show
            when={inheritSelection()}
            fallback={
              <div class="stack">
                <LineListField
                  label={ui(
                    "対象のフォルダー（1行に1つ・glob 不可・# 始まりはコメント）",
                    "Target folders (one per line, exact paths)",
                  )}
                  ariaLabel={`${props.target.id} ${ui("対象のフォルダー", "Target folders")}`}
                  maxLength={INPUT_LIMITS.pathsTextMaxLen}
                  value={pathsText()}
                  onChange={(v) => {
                    setPathsText(v);
                    updateSelection({ paths: parseConfigLines(v) });
                  }}
                  placeholder={ui("例：~/Documents", "e.g. ~/Documents")}
                  count={props.target.selection.paths.length}
                  maxCount={INPUT_LIMITS.selectionPathsMaxCount}
                />
                <LineListField
                  label={ui(
                    "除外パターン（1行に1つ・glob 対応・# 始まりはコメント）",
                    "Exclusion patterns (one per line, glob)",
                  )}
                  ariaLabel={`${props.target.id} ${ui("除外パターン", "Exclusion patterns")}`}
                  help={{
                    buttonLabel: ui("除外パターンのヘルプ", "Help for exclusions"),
                    title: ui("glob パターンでの除外", "Glob exclusion patterns"),
                    body: ui(
                      "「*」は任意の文字列（/ を除く）、「**」は階層をまたぐ任意のフォルダーを表します。",
                      "'*' matches characters within a path segment; '**' matches across nested folders.",
                    ),
                    example: "**/node_modules/**\n**/*.tmp",
                  }}
                  maxLength={INPUT_LIMITS.patternsTextMaxLen}
                  value={excludeText()}
                  onChange={(v) => {
                    setSavedDefault(false);
                    setExcludeText(v);
                    updateSelection({ exclude: parseConfigLines(v) });
                  }}
                  placeholder={ui("例：**/node_modules/**", "e.g. **/node_modules/**")}
                  count={props.target.selection.exclude.length}
                  maxCount={INPUT_LIMITS.excludePatternsMaxCount}
                  action={
                    <Show when={props.onSaveDefaultExclude}>
                      {(saveDefaultExclude) => (
                        <Button
                          type="button"
                          class="btn-compact"
                          disabled={
                            props.target.selection.exclude.length >
                            INPUT_LIMITS.excludePatternsMaxCount
                          }
                          onClick={() => {
                            saveDefaultExclude()(props.target.selection.exclude);
                            setSavedDefault(true);
                          }}
                        >
                          {savedDefault()
                            ? ui("既定値として保存しました", "Saved as default")
                            : ui("既定値として保存", "Save as default")}
                        </Button>
                      )}
                    </Show>
                  }
                />
                <CheckRow
                  checked={props.target.selection.respectGitignore}
                  onChange={(c) => updateSelection({ respectGitignore: c })}
                >
                  <span>{ui(".gitignore のルールに従う", "Follow .gitignore rules")}</span>
                </CheckRow>
              </div>
            }
          >
            <p class="field-hint" style={{ "margin-top": 0 }}>
              {ui(
                "基本の保存先と同期中です。上の「基本と同じフォルダーを対象にする」スイッチをオフにすると、この保存先だけの対象フォルダーや除外ルールを設定できます。",
                "Synced with primary destination. Turn off the inherit switch above to customize folders and exclusions for this destination.",
              )}
            </p>
            <dl class="detail-grid">
              <dt>{ui("対象のフォルダー", "Target folders")}</dt>
              <dd>{effectiveSelection().paths.join(", ") || ui("指定なし", "None")}</dd>
              <dt>{ui("除外パターン", "Exclusions")}</dt>
              <dd>{effectiveSelection().exclude.join(", ") || ui("指定なし", "None")}</dd>
              <dt>.gitignore</dt>
              <dd>
                {effectiveSelection().respectGitignore
                  ? ui("ルールに従う", "Follow rules")
                  : ui("従わない", "Ignore")}
              </dd>
            </dl>
          </Show>
        </div>
      </Show>

      <div class="stack target-editor-section">
        <strong class="target-editor-heading">
          {isMirror()
            ? ui("同期タイミング", "Sync schedule")
            : ui("実行タイミングと世代管理", "Schedule & retention")}
        </strong>
        <ScheduleFields
          lang={props.lang}
          preset={schedulePreset()}
          customSchedule={props.target.schedule}
          onPresetChange={(val) => {
            setSchedulePreset(val);
            props.onChange({
              ...props.target,
              schedule: buildScheduleExpression(val),
            });
          }}
          onCustomChange={(schedule) => props.onChange({ ...props.target, schedule })}
          selectAriaLabel={`${props.target.id} ${ui("バックアップのタイミング", "Backup schedule")}`}
          label={ui("バックアップのタイミング", "Backup schedule")}
        />
        <Show when={!isMirror()}>
          <Show
            when={inheritRetention()}
            fallback={
              <RetentionFields
                retention={props.target.retention}
                lang={props.lang}
                onChange={(key, value) =>
                  props.onChange({
                    ...props.target,
                    retention: { ...props.target.retention, [key]: value },
                  })
                }
              />
            }
          >
            <dl class="detail-grid">
              <dt>{ui("世代管理", "Retention")}</dt>
              <dd>
                {ui(
                  `直近 ${effectiveRetention().keepLast} / 日次 ${effectiveRetention().keepDaily} / 週次 ${effectiveRetention().keepWeekly} / 月次 ${effectiveRetention().keepMonthly}（基本の保存先と同期中）`,
                  `latest ${effectiveRetention().keepLast} / daily ${effectiveRetention().keepDaily} / weekly ${effectiveRetention().keepWeekly} / monthly ${effectiveRetention().keepMonthly} (synced with primary)`,
                )}
              </dd>
            </dl>
          </Show>
        </Show>
      </div>

      <div class="stack target-editor-section">
        <DisclosureSection
          label={ui("高度な設定", "Advanced settings")}
          badge={
            <Show when={advancedCount() > 0}>
              <span class="badge">{advancedCount()}</span>
            </Show>
          }
        >
          <div class="stack" style={{ "margin-top": "12px" }}>
            <Show when={props.target.type === "local"}>
              <LabeledField label={ui("接続確認パス（任意）", "Mount check path (optional)")}>
                <Input
                  maxlength={INPUT_LIMITS.pathMaxLen}
                  value={mountPoint()}
                  onInput={(e) => updateOption("mount_point", e.currentTarget.value)}
                  onChange={(e) => updateOption("mount_point", e.currentTarget.value)}
                  placeholder={ui("例：/mnt/backup（不要なら空欄）", "e.g. /mnt/backup (optional)")}
                />
              </LabeledField>
            </Show>
            <Show when={!isMirror() && !inheritSelection()}>
              <LineListField
                label={ui(
                  "強制対象パターン（任意・1行に1つ）",
                  "Force-include patterns (optional, one per line)",
                )}
                ariaLabel={`${props.target.id} ${ui("強制対象パターン", "Force-include patterns")}`}
                help={{
                  buttonLabel: ui("強制対象パターンのヘルプ", "Help for force-include"),
                  title: ui("強制対象パターンとは", "Force-include patterns"),
                  body: ui(
                    "除外ルールや .gitignore より優先して必ずバックアップしたいファイルを指定します。",
                    "Files matching these patterns are always backed up even if excluded by exclude patterns or .gitignore.",
                  ),
                  example: "**/.env\n**/.env.local",
                }}
                maxLength={INPUT_LIMITS.patternsTextMaxLen}
                value={includeText()}
                onChange={(v) => {
                  setIncludeText(v);
                  updateSelection({ include: parseConfigLines(v) });
                }}
                placeholder={ui("例：**/.env", "e.g. **/.env")}
              />
            </Show>
            <LabeledField
              label={ui("書き込み速度上限（0 で無制限）", "Write speed limit (0 = unlimited)")}
              hint={speedLimitHint()}
            >
              <div class="row-compact speed-limit-row">
                <Input
                  type="number"
                  min={0}
                  max={10_000_000}
                  aria-label={ui("書き込み速度上限", "Write speed limit")}
                  value={String(limitDisplay().value)}
                  onInput={(e) =>
                    updateUploadLimit(
                      parseClampedInt(e.currentTarget.value, 10_000_000),
                      limitDisplay().unit,
                    )
                  }
                  onChange={(e) =>
                    updateUploadLimit(
                      parseClampedInt(e.currentTarget.value, 10_000_000),
                      limitDisplay().unit,
                    )
                  }
                />
                <SelectBox
                  ariaLabel={ui("書き込み速度の単位", "Write speed limit unit")}
                  class="speed-limit-unit-select"
                  value={limitDisplay().unit}
                  options={UPLOAD_LIMIT_UNIT_OPTIONS}
                  onChange={(unit) => {
                    if (isUploadLimitUnit(unit)) {
                      updateUploadLimit(limitDisplay().value, unit);
                    }
                  }}
                />
              </div>
            </LabeledField>
          </div>
        </DisclosureSection>
      </div>

      <Show when={validationError()}>
        {(err) => (
          <p class="field-error" role="alert">
            {err()}
          </p>
        )}
      </Show>

      <Show when={props.onSave}>
        {(onSave) => (
          <div class="row-between target-editor-footer">
            <span class="field-hint" style={{ margin: 0 }}>
              {validationError()
                ? ui(
                    "上のエラーを修正してから保存してください。",
                    "Fix the error above before saving.",
                  )
                : isDirty()
                  ? ui("未保存の変更があります。", "You have unsaved changes.")
                  : ui("変更すると保存できます。", "Edit fields above to save.")}
            </span>
            <div class="row-compact">
              <Show when={props.onReset}>
                {(onReset) => (
                  <Button type="button" disabled={!isDirty()} onClick={onReset()}>
                    {ui("変更を破棄", "Discard")}
                  </Button>
                )}
              </Show>
              <Button
                type="button"
                data-variant="solid"
                disabled={!isDirty() || Boolean(validationError())}
                onClick={onSave()}
              >
                {ui("この保存先の設定を保存", "Save destination settings")}
              </Button>
            </div>
          </div>
        )}
      </Show>
    </div>
  );
}
