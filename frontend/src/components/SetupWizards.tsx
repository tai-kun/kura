import type { JSX } from "@solidjs/web";
import { Button } from "@ui-sdk/solid/button";
import {
  Dialog,
  DialogBackdrop,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogTitle,
} from "@ui-sdk/solid/dialog";
import { Input } from "@ui-sdk/solid/input";
import { For, Show, createEffect, createMemo, createSignal } from "solid-js";
import { createDefaultProfile } from "../api/kura";
import { formatSchedule } from "../lib/formatters";
import { intlLocale, tLang } from "../lib/i18n";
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
  { id: "docs", labelKey: "wizard.preset.docs", path: "~/Documents" },
  { id: "pics", labelKey: "wizard.preset.pics", path: "~/Pictures" },
  { id: "desk", labelKey: "wizard.preset.desk", path: "~/Desktop" },
  { id: "dl", labelKey: "wizard.preset.dl", path: "~/Downloads" },
  { id: "proj", labelKey: "wizard.preset.proj", path: "~/Projects" },
] as const;

const MIN_PASSWORD_LENGTH = 12;
const MAX_PROFILE_ID_LENGTH = 64;

function toProfileId(name: string, fallback: string, existingIds?: ReadonlyArray<string>): string {
  const normalized = name
    .toLowerCase()
    .replaceAll(/[^a-z0-9]+/g, "-")
    .replaceAll(/^-+|-+$/g, "")
    .slice(0, MAX_PROFILE_ID_LENGTH)
    .replaceAll(/[-_]+$/g, "");
  const base = normalized || fallback;
  if (!existingIds || existingIds.length === 0) {
    return base;
  }
  const taken = new Set(existingIds);
  if (!taken.has(base)) {
    return base;
  }
  for (let i = 2; ; i += 1) {
    const suffix = `-${i}`;
    const candidate = `${base.slice(0, MAX_PROFILE_ID_LENGTH - suffix.length)}${suffix}`;
    if (!taken.has(candidate)) {
      return candidate;
    }
  }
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
  submitting?: boolean;
  submitError?: string | null;
  onFinish: () => void;
  children: JSX.Element;
}) {
  return (
    <Dialog open={props.open} onOpenChange={props.onOpenChange}>
      <DialogBackdrop />
      <DialogContent class="wizard-content">
        <div class="stack wizard-header">
          <DialogTitle>{props.title}</DialogTitle>
          <DialogDescription>{props.description}</DialogDescription>
          <nav class="stepper" aria-label="Setup steps">
            <For each={props.steps}>
              {(label, idx) => {
                const isDone = () => idx() < props.step;
                const isActive = () => idx() === props.step;
                return (
                  <span style={{ display: "inline-flex", "align-items": "center", gap: "4px" }}>
                    <button
                      type="button"
                      class={`stepper-item${isActive() ? " active" : ""}${isDone() ? " done" : ""}`}
                      aria-current={isActive() ? "step" : undefined}
                      disabled={idx() > props.step || Boolean(props.submitting)}
                      onClick={() => idx() <= props.step && props.onSelectStep(idx())}
                    >
                      <span class="stepper-badge">
                        <Show when={isDone()} fallback={idx() + 1}>
                          <CheckIcon size={12} />
                        </Show>
                      </span>
                      <span>{label}</span>
                    </button>
                    <Show when={idx() < props.steps.length - 1}>
                      <span class="stepper-sep" aria-hidden="true">
                        →
                      </span>
                    </Show>
                  </span>
                );
              }}
            </For>
          </nav>
        </div>
        <div class="wizard-body">
          <div class="stack">
            {props.children}
            <Show when={props.submitError}>
              {(err) => (
                <p class="field-error" role="alert">
                  {err()}
                </p>
              )}
            </Show>
          </div>
        </div>
        <div class="row-between wizard-footer">
          <div class="row-compact">
            <DialogClose>{props.cancelLabel}</DialogClose>
            <Show when={props.step > 0}>
              <Button
                disabled={Boolean(props.submitting)}
                onClick={() => props.onSelectStep(Math.max(0, props.step - 1))}
              >
                {props.backLabel}
              </Button>
            </Show>
          </div>
          <Show
            when={props.step < props.steps.length - 1}
            fallback={
              <Button
                data-variant="solid"
                disabled={!props.canFinish || Boolean(props.submitting)}
                onClick={props.onFinish}
              >
                {props.finishLabel}
              </Button>
            }
          >
            <Button
              data-variant="solid"
              disabled={!props.canNext || Boolean(props.submitting)}
              onClick={() => props.onSelectStep(Math.min(props.steps.length - 1, props.step + 1))}
            >
              {props.nextLabel}
            </Button>
          </Show>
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
  existingProfileIds?: ReadonlyArray<string>;
  onSaveDefaultExclude?: (patterns: ReadonlyArray<string>) => void;
  onComplete: (profile: Profile, password: string) => Promise<void> | void;
}) {
  const t = (key: string, params?: Record<string, string | number>) =>
    tLang(props.lang, key, params);

  const presetFolders = createMemo(() => {
    const detectedById = new Map((props.presetFolders ?? []).map((f) => [f.id, f.path]));
    return PRESET_FOLDERS.map((f) => ({
      ...f,
      path: detectedById.get(f.id) ?? f.path,
    }));
  });
  const defaultDocsPath = createMemo(
    () => presetFolders().find((f) => f.id === "docs")?.path ?? "~/Documents",
  );

  const [step, setStep] = createSignal(0);
  const [name, setName] = createSignal<string>(() => t("wizard.first_run.default_name"));
  const [selectedPresets, setSelectedPresets] = createSignal<Array<string>>(() => [
    defaultDocsPath(),
  ]);
  const [customPathsText, setCustomPathsText] = createSignal("");
  const [excludeText, setExcludeText] = createSignal(() =>
    (props.defaultExcludePatterns ?? BUILTIN_DEFAULT_EXCLUDE_PATTERNS).join("\n"),
  );
  const [savedDefaultExclude, setSavedDefaultExclude] = createSignal(false);
  const [respectGitignore, setRespectGitignore] = createSignal(true);
  const [destinationType, setDestinationType] = createSignal<"local" | "gdrive">("local");
  const [repoPath, setRepoPath] = createSignal("~/Backups/kura/personal");
  const [mountPoint, setMountPoint] = createSignal("");
  const [rcloneRemote, setRcloneRemote] = createSignal("kura-gdrive");
  const [repoSubpath, setRepoSubpath] = createSignal("KuraBackups/personal");
  const [schedulePreset, setSchedulePreset] = createSignal<SchedulePreset>("hourly");
  const [scheduleExpr, setScheduleExpr] = createSignal("hourly");
  const [retention, setRetention] = createSignal({
    keepLast: 5,
    keepDaily: 14,
    keepWeekly: 8,
    keepMonthly: 12,
  });
  const [password, setPassword] = createSignal("");
  const [showPassword, setShowPassword] = createSignal(false);
  const [confirmed, setConfirmed] = createSignal(false);
  const [submitting, setSubmitting] = createSignal(false);
  const [submitError, setSubmitError] = createSignal<string | null>(null);

  const resetSecrets = () => {
    setPassword("");
    setShowPassword(false);
    setConfirmed(false);
  };

  let initializedOpen = false;
  let prevOpen = false;
  createEffect(
    () => props.open,
    (isOpen) => {
      if (!initializedOpen) {
        initializedOpen = true;
        prevOpen = isOpen;
        return;
      }
      if (isOpen !== prevOpen) {
        prevOpen = isOpen;
        if (isOpen) {
          setStep(0);
          setName(t("wizard.first_run.default_name"));
          setSelectedPresets([defaultDocsPath()]);
          setCustomPathsText("");
          setExcludeText(
            (props.defaultExcludePatterns ?? BUILTIN_DEFAULT_EXCLUDE_PATTERNS).join("\n"),
          );
          setSavedDefaultExclude(false);
          setRespectGitignore(true);
          setDestinationType("local");
          setRepoPath("~/Backups/kura/personal");
          setMountPoint("");
          setRcloneRemote("kura-gdrive");
          setRepoSubpath("KuraBackups/personal");
          setSchedulePreset("hourly");
          setScheduleExpr("hourly");
          setRetention({
            keepLast: 5,
            keepDaily: 14,
            keepWeekly: 8,
            keepMonthly: 12,
          });
          setSubmitting(false);
          setSubmitError(null);
        }
        resetSecrets();
      }
    },
  );

  const allPaths = createMemo(() => [...selectedPresets(), ...parseConfigLines(customPathsText())]);
  const excludePatterns = createMemo(() => parseConfigLines(excludeText()));
  const conflictingSource = createMemo(() =>
    destinationType() === "local"
      ? allPaths().find((src) => isSameOrSubpath(src, repoPath()))
      : undefined,
  );
  const isDestinationValid = createMemo(() =>
    destinationType() === "local"
      ? repoPath().trim().length > 0 && !conflictingSource()
      : rcloneRemote().trim().length > 0 && repoSubpath().trim().length > 0,
  );
  const effectiveSchedule = createMemo(() =>
    schedulePreset() === "manual" ? "" : scheduleExpr().trim(),
  );
  const hasRetentionError = createMemo(() => {
    const r = retention();
    return r.keepLast + r.keepDaily + r.keepWeekly + r.keepMonthly < 1;
  });
  const hasScheduleError = createMemo(
    () => schedulePreset() === "custom" && scheduleExpr().trim().length === 0,
  );
  const passwordTooShort = createMemo(
    () => password().length > 0 && password().length < MIN_PASSWORD_LENGTH,
  );

  const pathsLimitError = createMemo(
    () =>
      validateTextareaRawSize(
        customPathsText(),
        INPUT_LIMITS.pathsTextMaxLen,
        t("target.field.folders"),
        props.lang,
      ) ??
      validateLineItems(
        allPaths(),
        INPUT_LIMITS.selectionPathsMaxCount,
        INPUT_LIMITS.pathMaxLen,
        t("target.field.folders"),
        props.lang,
      ),
  );
  const excludeLimitError = createMemo(
    () =>
      validateTextareaRawSize(
        excludeText(),
        INPUT_LIMITS.patternsTextMaxLen,
        t("target.field.exclusions"),
        props.lang,
      ) ??
      validateLineItems(
        excludePatterns(),
        INPUT_LIMITS.excludePatternsMaxCount,
        INPUT_LIMITS.patternMaxLen,
        t("target.field.exclusions"),
        props.lang,
      ),
  );

  const canProceed = createMemo(() => {
    const s = step();
    return (
      (s === 0 &&
        name().trim().length > 0 &&
        name().trim().length <= INPUT_LIMITS.profileNameMaxLen) ||
      (s === 1 && allPaths().length > 0 && !pathsLimitError() && !excludeLimitError()) ||
      (s === 2 && isDestinationValid()) ||
      (s === 3 && !hasRetentionError() && !hasScheduleError()) ||
      (s === 4 && confirmed() && password().length >= MIN_PASSWORD_LENGTH) ||
      s === 5
    );
  });

  const priorityRules = createMemo(() => [
    t("wizard.first_run.priority_1"),
    t("wizard.first_run.priority_2"),
    t("wizard.first_run.priority_3"),
    t("wizard.first_run.priority_4"),
  ]);

  const reviewRows = createMemo<ReadonlyArray<readonly [string, string, boolean?]>>(() => {
    const r = retention();
    const destType = destinationType();
    return [
      [t("wizard.review.plan_name"), name()],
      [t("target.field.folders"), allPaths().join("\n"), true],
      [
        t("target.field.exclusions"),
        excludePatterns().length > 0 ? excludePatterns().join("\n") : t("common.none"),
        excludePatterns().length > 0,
      ],
      [
        ".gitignore",
        respectGitignore()
          ? t("target.field.gitignore_follow")
          : t("target.field.gitignore_ignore"),
      ],
      [t("wizard.connect.storage_type_aria"), props.t(`provider.${destType}.name`)],
      [
        t("wizard.review.dest_folder"),
        destType === "local" ? repoPath() : `${rcloneRemote()}:${repoSubpath()}`,
        true,
      ],
      ...(destType === "local"
        ? ([
            [
              t("wizard.review.mount_point"),
              mountPoint() || t("common.none"),
              Boolean(mountPoint()),
            ],
          ] as const)
        : ([
            [
              t("target.field.speed_limit_aria"),
              `${DEFAULT_GDRIVE_UPLOAD_LIMIT.value} ${DEFAULT_GDRIVE_UPLOAD_LIMIT.unit} (${t(
                "wizard.review.approx_kib",
                { kib: DEFAULT_GDRIVE_UPLOAD_LIMIT.kib.toLocaleString(intlLocale(props.lang)) },
              )})`,
              true,
            ],
          ] as const)),
      [t("wizard.review.schedule"), formatSchedule(effectiveSchedule(), props.lang)],
      [
        t("target.field.retention"),
        t("retention.summary_inline", {
          last: r.keepLast,
          daily: r.keepDaily,
          weekly: r.keepWeekly,
          monthly: r.keepMonthly,
        }),
        true,
      ],
    ];
  });

  const providerOptions = createMemo<ReadonlyArray<readonly [string, string]>>(() => [
    ["local", props.t("provider.local.name")],
    ["gdrive", props.t("provider.gdrive.name")],
  ]);

  return (
    <WizardDialog
      open={props.open}
      onOpenChange={(open) => {
        if (!open && submitting()) {
          return;
        }
        if (!open) {
          resetSecrets();
          setSubmitError(null);
        }
        props.onOpenChange(open);
      }}
      title={props.t("wizard.first_run.title")}
      description={t("wizard.first_run.desc")}
      steps={[
        t("wizard.first_run.step_name"),
        t("target.field.folders"),
        t("dashboard.kpi.destinations_unit"),
        t("wizard.first_run.step_schedule"),
        t("wizard.connect.step_password"),
        t("wizard.first_run.step_review"),
      ]}
      step={step()}
      onSelectStep={setStep}
      cancelLabel={props.t("dashboard.cancel")}
      backLabel={t("common.back")}
      nextLabel={t("common.next")}
      finishLabel={t("wizard.first_run.finish")}
      canNext={canProceed()}
      submitting={submitting()}
      submitError={submitError()}
      canFinish={
        confirmed() &&
        password().length >= MIN_PASSWORD_LENGTH &&
        allPaths().length > 0 &&
        !pathsLimitError() &&
        !excludeLimitError() &&
        isDestinationValid() &&
        !hasRetentionError() &&
        !hasScheduleError()
      }
      onFinish={() => {
        if (submitting()) {
          return;
        }
        const submittedPassword = password();
        const submittedName = name();
        const submittedPaths = allPaths();
        const submittedRepoPath = repoPath().trim();
        const submittedMountPoint = mountPoint().trim();
        const submittedDestType = destinationType();
        const submittedRemote = rcloneRemote().trim();
        const submittedSubpath = repoSubpath().trim();
        const submittedExclude = excludePatterns();
        const submittedGitignore = respectGitignore();
        const submittedSchedule = effectiveSchedule();
        const submittedRetention = retention();
        const profile = createDefaultProfile(
          toProfileId(submittedName, "default", props.existingProfileIds),
          submittedName.trim(),
          submittedPaths,
          submittedRepoPath,
          submittedMountPoint,
          ".kura-target",
          {
            primaryType: submittedDestType,
            rcloneRemote: submittedRemote,
            repoSubpath: submittedSubpath,
            exclude: submittedExclude,
            respectGitignore: submittedGitignore,
            schedule: submittedSchedule,
            retention: { ...submittedRetention, minKeepGuard: 1 },
          },
        );
        setSubmitting(true);
        setSubmitError(null);
        void (async () => {
          try {
            await props.onComplete(profile, submittedPassword);
            resetSecrets();
            props.onOpenChange(false);
          } catch (error) {
            setSubmitError(error instanceof Error ? error.message : String(error));
          } finally {
            setSubmitting(false);
          }
        })();
      }}
    >
      <Show when={step() === 0}>
        <LabeledField
          label={t("wizard.connect.name_label")}
          hint={t("wizard.first_run.name_hint")}
          help={{
            buttonLabel: t("wizard.connect.name_help_btn"),
            title: t("wizard.first_run.name_help_title"),
            body: t("wizard.first_run.name_help_body"),
            example: t("wizard.first_run.name_help_example"),
          }}
        >
          <Input
            value={name()}
            onValueChange={setName}
            onChange={(e) => setName(e.currentTarget.value)}
            maxlength={INPUT_LIMITS.profileNameMaxLen}
            placeholder={t("wizard.first_run.name_placeholder")}
          />
        </LabeledField>
      </Show>

      <Show when={step() === 1}>
        <div class="stack">
          <span class="row-compact field-label-row">
            <strong style={{ "font-size": "13px" }}>{t("wizard.first_run.common_folders")}</strong>
            <FieldHelp
              buttonLabel={t("wizard.first_run.folders_help_btn")}
              title={t("wizard.first_run.folders_help_title")}
              body={t("wizard.first_run.folders_help_body")}
              example={defaultDocsPath()}
            />
          </span>
          <div class="folder-choices">
            <For each={presetFolders()}>
              {(folder) => (
                <CheckRow
                  class="card-nested folder-choice"
                  checked={selectedPresets().includes(folder.path)}
                  onChange={(c) =>
                    setSelectedPresets((prev) =>
                      c
                        ? prev.includes(folder.path)
                          ? prev
                          : [...prev, folder.path]
                        : prev.filter((p) => p !== folder.path),
                    )
                  }
                >
                  <span class="stack folder-choice-text">
                    <strong>{t(folder.labelKey)}</strong>
                    <span title={folder.path}>{folder.path}</span>
                  </span>
                </CheckRow>
              )}
            </For>
          </div>
        </div>

        <LineListField
          label={t("wizard.first_run.extra_paths_label")}
          help={{
            buttonLabel: t("wizard.first_run.extra_paths_help_btn"),
            title: t("wizard.first_run.extra_paths_help_title"),
            body: t("wizard.first_run.extra_paths_help_body"),
            example: "~/Work\n~/.gitconfig",
          }}
          hint={t("wizard.first_run.extra_paths_hint")}
          error={pathsLimitError()}
          rows={2}
          maxLength={INPUT_LIMITS.pathsTextMaxLen}
          value={customPathsText()}
          onChange={setCustomPathsText}
          placeholder={t("wizard.first_run.extra_paths_placeholder")}
          count={allPaths().length}
          maxCount={INPUT_LIMITS.selectionPathsMaxCount}
        />

        <LineListField
          label={t("wizard.first_run.exclusions_label")}
          help={{
            buttonLabel: t("target.field.exclusions_help_btn"),
            title: t("wizard.first_run.exclusions_help_title"),
            body: t("wizard.first_run.exclusions_help_body"),
            example: "*.tmp\n**/node_modules/**\n**/*.log",
          }}
          hint={t("wizard.first_run.exclusions_hint")}
          error={excludeLimitError()}
          maxLength={INPUT_LIMITS.patternsTextMaxLen}
          value={excludeText()}
          onChange={(v) => {
            setExcludeText(v);
            setSavedDefaultExclude(false);
          }}
          placeholder={t("target.field.exclusions_placeholder")}
          count={excludePatterns().length}
          maxCount={INPUT_LIMITS.excludePatternsMaxCount}
          action={
            <Show when={props.onSaveDefaultExclude}>
              {(saveDefault) => (
                <Button
                  type="button"
                  class="btn-compact"
                  disabled={Boolean(excludeLimitError())}
                  onClick={() => {
                    saveDefault()(excludePatterns());
                    setSavedDefaultExclude(true);
                  }}
                >
                  {savedDefaultExclude()
                    ? t("target.field.saved_as_default")
                    : t("target.field.save_as_default")}
                </Button>
              )}
            </Show>
          }
        />

        <div class="row-compact">
          <CheckRow checked={respectGitignore()} onChange={setRespectGitignore} checkboxOnly>
            <span>{t("target.field.gitignore")}</span>
          </CheckRow>
          <FieldHelp
            buttonLabel={t("wizard.first_run.gitignore_help_btn")}
            title={t("wizard.first_run.gitignore_help_title")}
            body={t("wizard.first_run.gitignore_help_body")}
            example={t("wizard.first_run.gitignore_help_example")}
          />
        </div>

        <DisclosureSection label={t("wizard.first_run.priority_title")}>
          <div class="card-nested priority-box">
            <p style={{ margin: "0 0 6px" }}>{t("wizard.first_run.priority_intro")}</p>
            <ol class="priority-list">
              <For each={priorityRules()}>{(rule) => <li>{rule}</li>}</For>
            </ol>
          </div>
        </DisclosureSection>
      </Show>

      <Show when={step() === 2}>
        <LabeledField
          label={t("wizard.connect.storage_type_label")}
          help={{
            buttonLabel: t("wizard.connect.storage_type_help_btn"),
            title: t("wizard.first_run.dest_type_help_title"),
            body: t("wizard.first_run.dest_type_help_body"),
          }}
        >
          <SelectBox
            ariaLabel={t("wizard.connect.storage_type_aria")}
            value={destinationType()}
            options={providerOptions()}
            onChange={(v) => {
              if (v === "local" || v === "gdrive") {
                setDestinationType(v);
              }
            }}
          />
        </LabeledField>
        <DestinationFields
          lang={props.lang}
          type={destinationType()}
          repoPath={repoPath()}
          onRepoPathChange={setRepoPath}
          mountPoint={mountPoint()}
          onMountPointChange={setMountPoint}
          rcloneRemote={rcloneRemote()}
          onRcloneRemoteChange={setRcloneRemote}
          repoSubpath={repoSubpath()}
          onRepoSubpathChange={setRepoSubpath}
          conflictError={
            conflictingSource()
              ? t("wizard.first_run.dest_conflict", { path: conflictingSource() ?? "" })
              : null
          }
          showHelp
        />
      </Show>

      <Show when={step() === 3}>
        <ScheduleFields
          lang={props.lang}
          preset={schedulePreset()}
          customSchedule={scheduleExpr()}
          onPresetChange={(nextPreset) => {
            setSchedulePreset(nextPreset);
            setScheduleExpr(buildScheduleExpression(nextPreset));
          }}
          onCustomChange={setScheduleExpr}
          selectAriaLabel={t("target.field.schedule")}
          label={t("wizard.first_run.schedule_label")}
          recommendedLabel
          help={{
            buttonLabel: t("wizard.first_run.schedule_help_btn"),
            title: t("wizard.first_run.schedule_help_title"),
            body: t("wizard.first_run.schedule_help_body"),
            example: t("wizard.first_run.schedule_help_example"),
          }}
          customError={hasScheduleError() ? t("wizard.first_run.schedule_custom_error") : null}
          customHint={t("wizard.first_run.schedule_custom_hint")}
        />
        <div class="stack">
          <span class="row-compact field-label-row">
            <strong style={{ "font-size": "13px" }}>
              {t("wizard.first_run.retention_heading")}
            </strong>
            <FieldHelp
              buttonLabel={t("wizard.first_run.retention_help_btn")}
              title={t("wizard.first_run.retention_help_title")}
              body={t("wizard.first_run.retention_help_body")}
              example={t("wizard.first_run.retention_help_example")}
            />
          </span>
          <RetentionFields
            retention={retention()}
            lang={props.lang}
            onChange={(k, v) => setRetention((p) => ({ ...p, [k]: v }))}
          />
          <Show
            when={hasRetentionError()}
            fallback={<p class="field-hint">{t("wizard.first_run.retention_guard_note")}</p>}
          >
            <p class="field-error" role="alert">
              {t("target.validation.retention_min_one")}
            </p>
          </Show>
        </div>
      </Show>

      <Show when={step() === 4}>
        <PasswordField
          lang={props.lang}
          label={t("wizard.first_run.password_label")}
          help={{
            buttonLabel: t("wizard.connect.password_help_btn"),
            title: t("wizard.first_run.password_help_title"),
            body: t("wizard.first_run.password_help_body"),
          }}
          value={password()}
          onChange={setPassword}
          showPassword={showPassword()}
          onToggleShow={() => setShowPassword((prev) => !prev)}
          autoComplete="new-password"
          placeholder={t("wizard.first_run.password_placeholder")}
          error={passwordTooShort() ? t("wizard.first_run.password_too_short") : null}
          withGenerator
        />
        <CheckRow checked={confirmed()} onChange={setConfirmed}>
          <span>{props.t("wizard.first_run.confirm_backup")}</span>
        </CheckRow>
      </Show>

      <Show when={step() === 5}>
        <dl class="card-nested summary-dl">
          <For each={reviewRows()}>
            {([label, value, mono]) => (
              <span style={{ display: "contents" }}>
                <dt>{label}</dt>
                <dd class={mono ? "mono" : undefined}>{value}</dd>
              </span>
            )}
          </For>
        </dl>
      </Show>
    </WizardDialog>
  );
}

export function ConnectExistingDialog(props: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  lang: Language;
  t: (k: string) => string;
  existingProfileIds?: ReadonlyArray<string>;
  onComplete: (
    id: string,
    name: string,
    target: Profile["targets"][0],
    password: string,
  ) => Promise<void> | void;
}) {
  const t = (key: string, params?: Record<string, string | number>) =>
    tLang(props.lang, key, params);
  const [step, setStep] = createSignal(0);
  const [name, setName] = createSignal<string>(() => t("wizard.connect.default_name"));
  const [provider, setProvider] = createSignal<"local" | "gdrive">("local");
  const [repoLocation, setRepoLocation] = createSignal("~/Backups/kura/old");
  const [password, setPassword] = createSignal("");
  const [showPassword, setShowPassword] = createSignal(false);
  const [mode, setMode] = createSignal<TargetMode>("restore_only");
  const [submitting, setSubmitting] = createSignal(false);
  const [submitError, setSubmitError] = createSignal<string | null>(null);

  let initializedOpen = false;
  let prevOpen = false;
  createEffect(
    () => props.open,
    (isOpen) => {
      if (!initializedOpen) {
        initializedOpen = true;
        prevOpen = isOpen;
        return;
      }
      if (isOpen !== prevOpen) {
        prevOpen = isOpen;
        if (isOpen) {
          setStep(0);
          setName(t("wizard.connect.default_name"));
          setProvider("local");
          setRepoLocation("~/Backups/kura/old");
          setMode("restore_only");
          setSubmitting(false);
          setSubmitError(null);
        }
        setPassword("");
        setShowPassword(false);
      }
    },
  );

  return (
    <WizardDialog
      open={props.open}
      onOpenChange={(open) => {
        if (!open && submitting()) {
          return;
        }
        if (!open) {
          setPassword("");
          setShowPassword(false);
          setSubmitError(null);
        }
        props.onOpenChange(open);
      }}
      title={props.t("wizard.connect.title")}
      description={t("wizard.connect.desc")}
      steps={[
        t("dashboard.kpi.destinations_unit"),
        t("wizard.connect.step_password"),
        t("wizard.connect.mode_aria"),
      ]}
      step={step()}
      onSelectStep={setStep}
      cancelLabel={props.t("dashboard.cancel")}
      backLabel={t("common.back")}
      nextLabel={t("common.next")}
      finishLabel={t("wizard.connect.finish")}
      canNext={
        (step() === 0 && Boolean(name().trim() && repoLocation().trim())) ||
        (step() === 1 && Boolean(password()))
      }
      submitting={submitting()}
      submitError={submitError()}
      canFinish={Boolean(name().trim() && repoLocation().trim() && password())}
      onFinish={() => {
        if (submitting()) {
          return;
        }
        const submittedName = name();
        const submittedProvider = provider();
        const submittedLocation = repoLocation().trim();
        const submittedMode = mode();
        const submittedPassword = password();
        const id = toProfileId(submittedName, "migrated", props.existingProfileIds);
        const tgt = createDefaultProfile(
          id,
          submittedName.trim(),
          [],
          submittedLocation,
          "",
          ".kura-target",
          {
            primaryType: submittedProvider,
            rcloneRemote: "kura-gdrive",
            repoSubpath: submittedLocation,
          },
        ).targets[0];
        if (!tgt) {
          return;
        }
        tgt.type = submittedProvider;
        tgt.mode = submittedMode;
        tgt.options =
          submittedProvider === "local"
            ? { repo_path: submittedLocation }
            : { rclone_remote: "kura-gdrive", repo_subpath: submittedLocation };
        setSubmitting(true);
        setSubmitError(null);
        void (async () => {
          try {
            await props.onComplete(id, submittedName.trim(), tgt, submittedPassword);
            setPassword("");
            setShowPassword(false);
            props.onOpenChange(false);
          } catch (error) {
            setSubmitError(error instanceof Error ? error.message : String(error));
          } finally {
            setSubmitting(false);
          }
        })();
      }}
    >
      <Show when={step() === 0}>
        <LabeledField
          label={t("wizard.connect.name_label")}
          help={{
            buttonLabel: t("wizard.connect.name_help_btn"),
            title: t("wizard.connect.name_help_title"),
            body: t("wizard.connect.name_help_body"),
          }}
        >
          <Input
            maxlength={INPUT_LIMITS.profileNameMaxLen}
            value={name()}
            onValueChange={setName}
            onChange={(e) => setName(e.currentTarget.value)}
            placeholder={t("wizard.connect.name_placeholder")}
          />
        </LabeledField>
        <LabeledField
          label={t("wizard.connect.storage_type_label")}
          help={{
            buttonLabel: t("wizard.connect.storage_type_help_btn"),
            title: t("wizard.connect.storage_type_aria"),
            body: t("wizard.connect.storage_type_help_body"),
          }}
        >
          <SelectBox
            ariaLabel={t("wizard.connect.storage_type_aria")}
            value={provider()}
            options={[
              ["local", props.t("provider.local.name")],
              ["gdrive", props.t("provider.gdrive.name")],
            ]}
            onChange={(v) => {
              if (v === "local" || v === "gdrive") {
                setProvider(v);
              }
            }}
          />
        </LabeledField>
        <LabeledField
          label={
            provider() === "local"
              ? t("wizard.connect.local_path_label")
              : t("wizard.connect.gdrive_path_label")
          }
          help={{
            buttonLabel: t("wizard.connect.location_help_btn"),
            title: t("wizard.connect.location_help_title"),
            body: t("wizard.connect.location_help_body"),
            example: provider() === "local" ? "~/Backups/kura/old" : "KuraBackups/work",
          }}
        >
          <Input
            maxlength={INPUT_LIMITS.pathMaxLen}
            value={repoLocation()}
            onValueChange={setRepoLocation}
            onChange={(e) => setRepoLocation(e.currentTarget.value)}
            placeholder={
              provider() === "local"
                ? t("wizard.connect.local_placeholder")
                : t("wizard.connect.gdrive_placeholder")
            }
          />
        </LabeledField>
      </Show>

      <Show when={step() === 1}>
        <PasswordField
          lang={props.lang}
          label={props.t("wizard.connect.step2")}
          help={{
            buttonLabel: t("wizard.connect.password_help_btn"),
            title: t("wizard.connect.password_help_title"),
            body: t("wizard.connect.password_help_body"),
          }}
          value={password()}
          onChange={setPassword}
          showPassword={showPassword()}
          onToggleShow={() => setShowPassword((prev) => !prev)}
          autoComplete="current-password"
          placeholder={t("wizard.connect.password_placeholder")}
        />
      </Show>

      <Show when={step() === 2}>
        <LabeledField
          label={props.t("wizard.connect.step3")}
          help={{
            buttonLabel: t("wizard.connect.mode_help_btn"),
            title: t("wizard.connect.mode_help_title"),
            body: t("wizard.connect.mode_help_body"),
          }}
        >
          <SelectBox
            ariaLabel={t("wizard.connect.mode_aria")}
            value={mode()}
            options={[
              ["restore_only", props.t("profiles.mode.restore_only")],
              ["read_write", props.t("profiles.mode.read_write")],
            ]}
            onChange={(v) => {
              if (v === "restore_only" || v === "read_write") {
                setMode(v);
              }
            }}
          />
        </LabeledField>
      </Show>
    </WizardDialog>
  );
}
