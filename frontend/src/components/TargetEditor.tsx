import { intlLocale, tLang } from "../lib/i18n";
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
  const t = (key: string, params?: Record<string, string | number>) => tLang(lang, key, params);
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
      return t("target.validation.repo_path_required");
    }
    const conflict = effectiveSelection.paths.find((src) => isSameOrSubpath(src, repoPath));
    if (conflict) {
      return t("target.validation.repo_conflict", { path: conflict });
    }
  } else if (target.type === "gdrive") {
    if (!stringOption(target.options, "rclone_remote").trim()) {
      return t("target.validation.rclone_remote_required");
    }
    if (!stringOption(target.options, "repo_subpath").trim()) {
      return t("target.validation.gdrive_path_required");
    }
  }

  const lineErr =
    validateLineItems(
      effectiveSelection.paths,
      INPUT_LIMITS.selectionPathsMaxCount,
      INPUT_LIMITS.pathMaxLen,
      t("target.field.folders"),
      lang,
    ) ??
    validateLineItems(
      effectiveSelection.exclude,
      INPUT_LIMITS.excludePatternsMaxCount,
      INPUT_LIMITS.patternMaxLen,
      t("target.field.exclusions"),
      lang,
    ) ??
    validateLineItems(
      effectiveSelection.include,
      INPUT_LIMITS.includePatternsMaxCount,
      INPUT_LIMITS.patternMaxLen,
      t("target.field.force_include"),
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
    return t("target.validation.retention_min_one");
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
  const t = (key: string, params?: Record<string, string | number>) =>
    tLang(props.lang, key, params);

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
  const [limitDraft, setLimitDraft] = createSignal(() => String(limitDisplay().value));
  const effectiveLimitKiB = createMemo(() =>
    convertUploadLimitToKiB(limitDisplay().value, limitDisplay().unit),
  );
  const speedLimitHint = createMemo(() => {
    const ld = limitDisplay();
    const show = (ld.unit === "kbps" || ld.unit === "Mbps") && ld.value > 0;
    return show
      ? t("target.field.effective_limit", {
          kib: effectiveLimitKiB().toLocaleString(intlLocale(props.lang)),
        })
      : undefined;
  });

  const validationError = createMemo(
    () =>
      validateTextareaRawSize(
        pathsText(),
        INPUT_LIMITS.pathsTextMaxLen,
        t("target.field.folders"),
        props.lang,
      ) ??
      validateTextareaRawSize(
        excludeText(),
        INPUT_LIMITS.patternsTextMaxLen,
        t("target.field.exclusions"),
        props.lang,
      ) ??
      validateTextareaRawSize(
        includeText(),
        INPUT_LIMITS.patternsTextMaxLen,
        t("target.field.force_include"),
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
        <strong class="target-editor-heading">{t("target.section.destination")}</strong>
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
          <strong class="target-editor-heading">{t("target.section.selection")}</strong>
          <Show
            when={inheritSelection()}
            fallback={
              <div class="stack">
                <LineListField
                  label={t("target.field.folders_multiline")}
                  ariaLabel={`${props.target.id} ${t("target.field.folders")}`}
                  maxLength={INPUT_LIMITS.pathsTextMaxLen}
                  value={pathsText()}
                  onChange={(v) => {
                    setPathsText(v);
                    updateSelection({ paths: parseConfigLines(v) });
                  }}
                  placeholder={t("target.field.folders_placeholder")}
                  count={props.target.selection.paths.length}
                  maxCount={INPUT_LIMITS.selectionPathsMaxCount}
                />
                <LineListField
                  label={t("target.field.exclusions_multiline")}
                  ariaLabel={`${props.target.id} ${t("target.field.exclusions")}`}
                  help={{
                    buttonLabel: t("target.field.exclusions_help_btn"),
                    title: t("target.field.exclusions_help_title"),
                    body: t("target.field.exclusions_help_body"),
                    example: "**/node_modules/**\n**/*.tmp",
                  }}
                  maxLength={INPUT_LIMITS.patternsTextMaxLen}
                  value={excludeText()}
                  onChange={(v) => {
                    setSavedDefault(false);
                    setExcludeText(v);
                    updateSelection({ exclude: parseConfigLines(v) });
                  }}
                  placeholder={t("target.field.exclusions_placeholder")}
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
                            ? t("target.field.saved_as_default")
                            : t("target.field.save_as_default")}
                        </Button>
                      )}
                    </Show>
                  }
                />
                <CheckRow
                  checked={props.target.selection.respectGitignore}
                  onChange={(c) => updateSelection({ respectGitignore: c })}
                  checkboxOnly
                >
                  <span>{t("target.field.gitignore")}</span>
                </CheckRow>
              </div>
            }
          >
            <p class="field-hint" style={{ "margin-top": 0 }}>
              {t("target.field.inherited_selection_note")}
            </p>
            <dl class="detail-grid">
              <dt>{t("target.field.folders")}</dt>
              <dd>{effectiveSelection().paths.join(", ") || t("common.none")}</dd>
              <dt>{t("target.field.exclusions")}</dt>
              <dd>{effectiveSelection().exclude.join(", ") || t("common.none")}</dd>
              <dt>.gitignore</dt>
              <dd>
                {effectiveSelection().respectGitignore
                  ? t("target.field.gitignore_follow")
                  : t("target.field.gitignore_ignore")}
              </dd>
            </dl>
          </Show>
        </div>
      </Show>

      <div class="stack target-editor-section">
        <strong class="target-editor-heading">
          {isMirror() ? t("target.section.sync_schedule") : t("target.section.schedule_retention")}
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
          selectAriaLabel={`${props.target.id} ${t("target.field.schedule")}`}
          label={t("target.field.schedule")}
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
              <dt>{t("target.field.retention")}</dt>
              <dd>
                {t("retention.summary_inherited", {
                  last: effectiveRetention().keepLast,
                  daily: effectiveRetention().keepDaily,
                  weekly: effectiveRetention().keepWeekly,
                  monthly: effectiveRetention().keepMonthly,
                })}
              </dd>
            </dl>
          </Show>
        </Show>
      </div>

      <div class="stack target-editor-section">
        <DisclosureSection
          label={t("target.field.advanced")}
          badge={
            <Show when={advancedCount() > 0}>
              <span class="badge">{advancedCount()}</span>
            </Show>
          }
        >
          <div class="stack" style={{ "margin-top": "12px" }}>
            <Show when={props.target.type === "local"}>
              <LabeledField label={t("target.field.mount_point_optional")}>
                <Input
                  maxlength={INPUT_LIMITS.pathMaxLen}
                  value={mountPoint()}
                  onValueChange={(value) => updateOption("mount_point", value)}
                  onChange={(e) => updateOption("mount_point", e.currentTarget.value)}
                  placeholder={t("target.field.mount_point_placeholder")}
                />
              </LabeledField>
            </Show>
            <Show when={!isMirror() && !inheritSelection()}>
              <LineListField
                label={t("target.field.force_include_multiline")}
                ariaLabel={`${props.target.id} ${t("target.field.force_include")}`}
                help={{
                  buttonLabel: t("target.field.force_include_help_btn"),
                  title: t("target.field.force_include_help_title"),
                  body: t("target.field.force_include_help_body"),
                  example: "**/.env\n**/.env.local",
                }}
                maxLength={INPUT_LIMITS.patternsTextMaxLen}
                value={includeText()}
                onChange={(v) => {
                  setIncludeText(v);
                  updateSelection({ include: parseConfigLines(v) });
                }}
                placeholder={t("target.field.force_include_placeholder")}
              />
            </Show>
            <LabeledField label={t("target.field.speed_limit_label")} hint={speedLimitHint()}>
              <div class="row-compact speed-limit-row">
                <Input
                  type="number"
                  min={0}
                  max={10_000_000}
                  aria-label={t("target.field.speed_limit_aria")}
                  value={limitDraft()}
                  onValueChange={(value) => {
                    setLimitDraft(value);
                    if (value.trim() !== "") {
                      updateUploadLimit(parseClampedInt(value, 10_000_000), limitDisplay().unit);
                    }
                  }}
                  onChange={(e) => {
                    const value = e.currentTarget.value;
                    setLimitDraft(value);
                    if (value.trim() !== "") {
                      updateUploadLimit(parseClampedInt(value, 10_000_000), limitDisplay().unit);
                    }
                  }}
                  onBlur={(e) => {
                    const next = parseClampedInt(e.currentTarget.value, 10_000_000);
                    setLimitDraft(String(next));
                    updateUploadLimit(next, limitDisplay().unit);
                  }}
                />
                <SelectBox
                  ariaLabel={t("target.field.speed_limit_unit_aria")}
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
                ? t("target.footer.fix_error")
                : isDirty()
                  ? t("target.footer.dirty")
                  : t("target.footer.clean")}
            </span>
            <div class="row-compact">
              <Show when={props.onReset}>
                {(onReset) => (
                  <Button type="button" disabled={!isDirty()} onClick={onReset()}>
                    {t("target.footer.discard")}
                  </Button>
                )}
              </Show>
              <Button
                type="button"
                data-variant="solid"
                disabled={!isDirty() || Boolean(validationError())}
                onClick={onSave()}
              >
                {t("target.footer.save")}
              </Button>
            </div>
          </div>
        )}
      </Show>
    </div>
  );
}
