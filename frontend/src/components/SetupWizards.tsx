import { useState } from "react";
import { Button } from "@ui-sdk/react/button";
import { Checkbox, CheckboxIndicator } from "@ui-sdk/react/checkbox";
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
import {
  PasswordInput,
  PasswordInputControl,
  PasswordInputToggle,
} from "@ui-sdk/react/password-input";
import { Textarea } from "@ui-sdk/react/textarea";
import { createDefaultProfile } from "../api/kura";
import type { Language, Profile, TargetMode } from "../types/kura";
import { FieldHelp } from "./FieldHelp";
import { CheckIcon } from "./Icons";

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
          <span key={label} style={{ display: "inline-flex", alignItems: "center", gap: 8 }}>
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
  { id: "docs", ja: "ドキュメント", en: "Documents", path: "/home/user/Documents" },
  { id: "pics", ja: "写真", en: "Pictures", path: "/home/user/Pictures" },
  { id: "desk", ja: "デスクトップ", en: "Desktop", path: "/home/user/Desktop" },
  { id: "dl", ja: "ダウンロード", en: "Downloads", path: "/home/user/Downloads" },
  { id: "proj", ja: "開発プロジェクト", en: "Projects", path: "/home/user/Projects" },
] as const;

export function FirstRunWizardDialog(props: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  lang: Language;
  t: (k: string) => string;
  onComplete: (profile: Profile, password: string) => void;
}) {
  const isJa = props.lang === "ja";
  const ui = (ja: string, en: string) => (isJa ? ja : en);

  const [step, setStep] = useState(0);
  const [name, setName] = useState(isJa ? "大切なファイル" : "Personal Backup");
  const [selectedPresets, setSelectedPresets] = useState<Array<string>>(["/home/user/Documents"]);
  const [customPathsText, setCustomPathsText] = useState("");
  const [repoPath, setRepoPath] = useState("/mnt/backup/kura/personal");
  const [mountPoint, setMountPoint] = useState("/mnt/backup");
  const [password, setPassword] = useState("");
  const [confirmed, setConfirmed] = useState(false);

  const steps = [
    ui("名前", "Name"),
    ui("守るフォルダ", "Folders"),
    ui("保存先", "Destination"),
    ui("パスワード", "Password"),
    ui("確認", "Review"),
  ];

  const allPaths = [
    ...selectedPresets,
    ...customPathsText
      .split("\n")
      .map((s) => s.trim())
      .filter(Boolean),
  ];

  const canProceed =
    (step === 0 && name.trim().length > 0) ||
    (step === 1 && allPaths.length > 0) ||
    (step === 2 && repoPath.trim().length > 0) ||
    (step === 3 && confirmed && password.length >= 4) ||
    step === 4;

  const handleClose = (open: boolean) => {
    if (!open) {
      setStep(0);
      setPassword("");
      setConfirmed(false);
    }
    props.onOpenChange(open);
  };

  return (
    <Dialog open={props.open} onOpenChange={handleClose}>
      <DialogBackdrop />
      <DialogContent className="wizard-content">
        <DialogTitle>{props.t("wizard.first_run.title")}</DialogTitle>
        <DialogDescription>
          {ui(
            "左から右へ順番に進めるだけで、暗号化バックアップの準備が完了します。",
            "Move left to right through each step to set up your encrypted backup.",
          )}
        </DialogDescription>

        <HorizontalStepper steps={steps} currentStep={step} onSelectStep={setStep} />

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
                    "例: 仕事用ドキュメント / 写真ライブラリ",
                    "e.g. Work Docs / Photo Library",
                  )}
                />
              </span>
              <Input
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder={ui("例: 仕事用ドキュメント", "e.g. Work Documents")}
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
                    {ui("よく使われるフォルダから選択", "Select common folders")}
                  </strong>
                  <FieldHelp
                    buttonLabel={ui("守るフォルダのヘルプ", "Help for folders to back up")}
                    title={ui("守るフォルダの選び方", "Choosing folders to protect")}
                    body={ui(
                      "チェックを入れたフォルダの中身が自動的に暗号化されて保存されます。まずは定番フォルダから選び、足りない場所だけ下の欄に追記できます。",
                      "Every checked folder is encrypted and backed up automatically. Pick common folders here, then optionally add custom paths below.",
                    )}
                    example="/home/user/Documents"
                  />
                </span>
                <div className="folder-choices">
                  {PRESET_FOLDERS.map((folder) => {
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
                      "その他のフォルダパスを入力（任意・1行に1つ）",
                      "Additional folder paths (optional, one per line)",
                    )}
                  </FieldLabel>
                  <FieldHelp
                    buttonLabel={ui("その他のフォルダパスのヘルプ", "Help for custom paths")}
                    title={ui("その他のフォルダを追加する", "Adding custom folders")}
                    body={ui(
                      "上の選択肢にないフォルダも守りたい場合は、フルパスを 1 行に 1 つずつ入力してください。空のままでも次へ進めます。",
                      "Enter one absolute folder path per line for any extra folders not listed above. Leave blank if you only need the folders checked above.",
                    )}
                    example={"/home/user/Work\n/home/user/Notes"}
                  />
                </span>
                <Textarea
                  rows={2}
                  value={customPathsText}
                  onChange={(e) => setCustomPathsText(e.target.value)}
                  placeholder="/home/user/Work"
                />
              </Field>
            </>
          )}

          {step === 2 && (
            <>
              <Field>
                <span className="field-label-row">
                  <FieldLabel>
                    {ui("バックアップの保存先フォルダパスを入力", "Backup destination folder path")}
                  </FieldLabel>
                  <FieldHelp
                    buttonLabel={ui("保存先フォルダのヘルプ", "Help for destination folder")}
                    title={ui("保存先フォルダとは", "Where backups are stored")}
                    body={ui(
                      "暗号化されたバックアップデータを保存する場所です。外付け SSD / HDD や NAS のフォルダを指定すると、パソコン故障時にもデータを守れます。",
                      "The folder where encrypted backup data is stored. Using an external SSD/HDD protects your files even if your computer fails.",
                    )}
                    example="/mnt/backup/kura/personal"
                  />
                </span>
                <Input
                  value={repoPath}
                  onChange={(e) => setRepoPath(e.target.value)}
                  placeholder="/mnt/backup/kura/personal"
                />
              </Field>

              <Field>
                <span className="field-label-row">
                  <FieldLabel>
                    {ui(
                      "外付けドライブの接続確認パスを入力（任意）",
                      "External drive connection check path (optional)",
                    )}
                  </FieldLabel>
                  <FieldHelp
                    buttonLabel={ui("接続確認パスのヘルプ", "Help for drive connection check")}
                    title={ui("外付けドライブの接続確認とは", "Preventing accidental writes")}
                    body={ui(
                      "外付けドライブを抜いているときに、誤ってパソコン本体側へ書き込んで容量を圧迫するのを防ぎます。ここに外付けドライブの接続先（例: /mnt/backup）を入れておくと、未接続時は安全にスキップします。",
                      "Prevents Kura from writing to your internal disk when an external drive is unplugged. If this path is not mounted, the backup safely skips.",
                    )}
                    example="/mnt/backup"
                  />
                </span>
                <Input
                  value={mountPoint}
                  onChange={(e) => setMountPoint(e.target.value)}
                  placeholder="/mnt/backup"
                />
              </Field>
            </>
          )}

          {step === 3 && (
            <>
              <Field>
                <span className="field-label-row">
                  <FieldLabel>
                    {ui(
                      "暗号化パスワードを入力（4文字以上）",
                      "Encryption password (4+ characters)",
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
                <PasswordInput value={password} onValueChange={setPassword}>
                  <PasswordInputControl />
                  <PasswordInputToggle aria-label={ui("パスワードを表示", "Show password")} />
                </PasswordInput>
              </Field>
              <label className="toggle-label">
                <Checkbox checked={confirmed} onCheckedChange={(c) => setConfirmed(c === true)}>
                  <CheckboxIndicator />
                </Checkbox>
                <span>{props.t("wizard.first_run.confirm_backup")}</span>
              </label>
            </>
          )}

          {step === 4 && (
            <dl className="summary-dl">
              <dt>{ui("設定の名前", "Plan name")}</dt>
              <dd>{name}</dd>
              <dt>{ui("守るフォルダ", "Protected folders")}</dt>
              <dd className="mono">{allPaths.join("\n")}</dd>
              <dt>{ui("保存先フォルダ", "Destination")}</dt>
              <dd className="mono">{repoPath}</dd>
              <dt>{ui("ドライブ接続確認", "Drive check path")}</dt>
              <dd className="mono">{mountPoint || ui("指定なし", "None")}</dd>
            </dl>
          )}

          <div className="row-between" style={{ marginTop: 8 }}>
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
                disabled={!confirmed || password.length < 4 || allPaths.length === 0}
                onClick={() => {
                  const id =
                    name
                      .toLowerCase()
                      .replaceAll(/[^a-z0-9]+/g, "-")
                      .replaceAll(/^-+|-+$/g, "") || "default";
                  props.onComplete(
                    createDefaultProfile(
                      id,
                      name.trim(),
                      allPaths,
                      repoPath.trim(),
                      mountPoint.trim(),
                    ),
                    password,
                  );
                  setStep(0);
                }}
              >
                {ui("この内容で設定を作成", "Create backup plan")}
              </Button>
            )}
          </div>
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

  const [step, setStep] = useState(0);
  const [name, setName] = useState(isJa ? "引き継ぎバックアップ" : "Migrated Backup");
  const [provider, setProvider] = useState<"local" | "gdrive">("local");
  const [repoLocation, setRepoLocation] = useState("/mnt/backup/kura/old");
  const [password, setPassword] = useState("");
  const [mode, setMode] = useState<TargetMode>("restore_only");

  const steps = [ui("保存先", "Location"), ui("パスワード", "Password"), ui("使い方", "Mode")];

  const handleClose = (open: boolean) => {
    if (!open) {
      setStep(0);
      setPassword("");
    }
    props.onOpenChange(open);
  };

  return (
    <Dialog open={props.open} onOpenChange={handleClose}>
      <DialogBackdrop />
      <DialogContent className="wizard-content">
        <DialogTitle>{props.t("wizard.connect.title")}</DialogTitle>
        <DialogDescription>
          {ui(
            "別のパソコンや以前使っていた保存先をつないで、復元やバックアップ再開ができます。",
            "Connect an existing backup folder or Google Drive destination to restore or continue backups.",
          )}
        </DialogDescription>

        <HorizontalStepper steps={steps} currentStep={step} onSelectStep={setStep} />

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
                <Input value={name} onChange={(e) => setName(e.target.value)} />
              </Field>
              <Field>
                <span className="field-label-row">
                  <FieldLabel>{ui("保存先の種類を選択", "Select storage type")}</FieldLabel>
                  <FieldHelp
                    buttonLabel={ui("保存先の種類のヘルプ", "Help for storage type")}
                    title={ui("保存先の種類", "Storage type")}
                    body={ui(
                      "外付けドライブやパソコン内なら「パソコン・外付けドライブ」、Google ドライブ上にある場合は「Google ドライブ」を選びます。",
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
                      ? ui("保存先フォルダのパスを入力", "Enter folder path")
                      : ui("Google ドライブ上のフォルダ名を入力", "Enter Google Drive folder")}
                  </FieldLabel>
                  <FieldHelp
                    buttonLabel={ui("保存先の場所のヘルプ", "Help for location")}
                    title={ui("保存先の場所", "Backup location")}
                    body={ui(
                      "すでにバックアップデータが保存されているフォルダの場所を入力してください。",
                      "Enter the exact path or folder containing your existing backup.",
                    )}
                    example={provider === "local" ? "/mnt/backup/kura/old" : "KuraBackups/work"}
                  />
                </span>
                <Input value={repoLocation} onChange={(e) => setRepoLocation(e.target.value)} />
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
              <PasswordInput value={password} onValueChange={setPassword}>
                <PasswordInputControl />
                <PasswordInputToggle aria-label={ui("パスワードを表示", "Show password")} />
              </PasswordInput>
            </Field>
          )}

          {step === 2 && (
            <Field>
              <span className="field-label-row">
                <FieldLabel>{props.t("wizard.connect.step3")}</FieldLabel>
                <FieldHelp
                  buttonLabel={ui("使い方のヘルプ", "Help for mode")}
                  title={ui("復元専用とバックアップ継続の違い", "Restore-only vs Read & Write")}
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

          <div className="row-between" style={{ marginTop: 8 }}>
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
                  (step === 0 && (!name.trim() || !repoLocation.trim())) ||
                  (step === 1 && !password)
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
                  props.onComplete(id, name.trim(), tgt, password);
                  setStep(0);
                  setPassword("");
                }}
              >
                {ui("この保存先をつなぐ", "Connect destination")}
              </Button>
            )}
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}
