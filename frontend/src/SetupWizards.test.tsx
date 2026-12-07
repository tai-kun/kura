import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import { embeddedCatalogs, kuraApi } from "./api/kura";
import {
  ConnectExistingDialog,
  FirstRunWizardDialog,
  resetClipboardClearTimerForTest,
} from "./components/SetupWizards";
import { VirtualList } from "./components/VirtualList";
import { resetKuraStoreForTest } from "./state/kuraStore";

afterEach(() => {
  resetClipboardClearTimerForTest();
  vi.useRealTimers();
  vi.restoreAllMocks();
  cleanup();
});

const tJa = (key: string) => embeddedCatalogs.ja[key] ?? key;

function selectOption(ariaLabel: string, optionLabel: string | RegExp) {
  const trigger = screen.getByRole("combobox", { name: ariaLabel });
  fireEvent.click(trigger);
  fireEvent.click(screen.getByRole("option", { name: optionLabel }));
}

function advanceFirstRunToPasswordStep() {
  fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
  fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
  fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
  fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
}

describe("SetupWizards contract, validation & generator tests", () => {
  it("generates a valid fallback profile ID, preserves exclusions and .gitignore, and supports password generation", () => {
    // Arrange
    const onComplete = vi.fn();
    render(
      <FirstRunWizardDialog
        open
        onOpenChange={() => {}}
        lang="ja"
        t={tJa}
        onComplete={onComplete}
      />,
    );

    // Act
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));

    const priorityTrigger = screen.getByRole("button", { name: /対象の判定優先順位について/ });
    expect(priorityTrigger.getAttribute("aria-expanded")).toBe("false");
    fireEvent.click(priorityTrigger);
    expect(priorityTrigger.getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByText(/強制対象パターン/)).toBeTruthy();

    const excludeArea = screen.getByPlaceholderText("例：**/node_modules/**");
    fireEvent.change(excludeArea, {
      target: { value: "# Temp & logs\n*.tmp\n  # indented comment\n**/*.log" },
    });

    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    selectOption("バックアップのタイミング", "毎日");
    selectOption("実行する時", "04");
    selectOption("実行する分", "30");
    fireEvent.change(screen.getByLabelText("直近の履歴"), { target: { value: "7" } });
    fireEvent.change(screen.getByLabelText("日次（毎日）"), { target: { value: "30" } });

    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));

    fireEvent.click(screen.getByRole("button", { name: /強力なパスワードを生成/ }));
    const pwInput = screen.getByLabelText("暗号化パスワード");
    expect(pwInput.tagName).toBe("TEXTAREA");
    expect(pwInput.classList.contains("masked")).toBe(true);
    expect(pwInput.getAttribute("autocomplete")).toBe("new-password");

    fireEvent.click(screen.getByRole("button", { name: "パスワード生成設定" }));
    expect(screen.getByText(/紛らわしい文字を省く/)).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "この条件で生成" }));

    fireEvent.click(screen.getByRole("checkbox", { name: /パスワードマネージャー/ }));
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));

    // Assert
    expect(screen.getByText("日次（04:30）")).toBeTruthy();

    // Act
    fireEvent.click(screen.getByRole("button", { name: /この内容で設定を作成/ }));

    // Assert
    expect(onComplete).toHaveBeenCalledTimes(1);
    const [profile, password] = onComplete.mock.calls[0];
    expect(profile.id).toBe("default");
    expect(profile.name).toBe("大切なファイル");
    expect(profile.targets[0]?.selection.paths).toContain("~/Documents");
    expect(profile.targets[0]?.selection.exclude).toEqual(["*.tmp", "**/*.log"]);
    expect(profile.targets[0]?.selection.respectGitignore).toBe(true);
    expect(profile.targets[0]?.schedule).toBe("*-*-* 04:30:00");
    expect(profile.targets[0]?.retention.keepLast).toBe(7);
    expect(profile.targets[0]?.retention.keepDaily).toBe(30);
    expect(password.length).toBe(20);
  });

  it("enforces a minimum password length of 12 characters in FirstRunWizardDialog", () => {
    // Arrange
    render(
      <FirstRunWizardDialog open onOpenChange={() => {}} lang="ja" t={tJa} onComplete={() => {}} />,
    );
    advanceFirstRunToPasswordStep();

    const pwInput = screen.getByLabelText("暗号化パスワード");
    const confirmBox = screen.getByRole("checkbox", { name: /パスワードマネージャー/ });
    const nextBtn = screen.getByRole("button", { name: /次へ/ });

    // Act
    fireEvent.click(confirmBox);
    fireEvent.change(pwInput, { target: { value: "short11char" } });

    // Assert
    expect(screen.getByRole("alert").textContent).toContain("12");
    expect(nextBtn.hasAttribute("disabled")).toBe(true);

    // Act
    fireEvent.change(pwInput, { target: { value: "longEnough12" } });

    // Assert
    expect(screen.queryByRole("alert")).toBeNull();
    expect(nextBtn.hasAttribute("disabled")).toBe(false);
  });

  it("clears password state and resets visibility when FirstRunWizardDialog closes", () => {
    // Arrange
    const { rerender } = render(
      <FirstRunWizardDialog open onOpenChange={() => {}} lang="ja" t={tJa} onComplete={() => {}} />,
    );
    advanceFirstRunToPasswordStep();

    const pwInput = screen.getByLabelText<HTMLInputElement>("暗号化パスワード");
    fireEvent.change(pwInput, { target: { value: "VerySecretPassphrase123!" } });
    fireEvent.click(screen.getByRole("button", { name: "パスワードを表示" }));
    expect(pwInput.classList.contains("masked")).toBe(false);
    expect(pwInput.value).toBe("VerySecretPassphrase123!");

    // Act
    rerender(
      <FirstRunWizardDialog
        open={false}
        onOpenChange={() => {}}
        lang="ja"
        t={tJa}
        onComplete={() => {}}
      />,
    );
    rerender(
      <FirstRunWizardDialog open onOpenChange={() => {}} lang="ja" t={tJa} onComplete={() => {}} />,
    );
    advanceFirstRunToPasswordStep();

    // Assert
    const reopenedInput = screen.getByLabelText<HTMLInputElement>("暗号化パスワード");
    expect(reopenedInput.value).toBe("");
    expect(reopenedInput.tagName).toBe("TEXTAREA");
    expect(reopenedInput.classList.contains("masked")).toBe(true);
  });

  it("auto-clears copied password after 45s even after dialog unmount, preserves overwritten text, and replaces timer on re-copy", async () => {
    // Arrange
    vi.useFakeTimers();
    let clipboardText = "";
    const writeText = vi.fn(async (text: string) => {
      clipboardText = text;
    });
    const readText = vi.fn(async () => clipboardText);
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: { writeText, readText },
    });

    const { unmount } = render(
      <FirstRunWizardDialog open onOpenChange={() => {}} lang="ja" t={tJa} onComplete={() => {}} />,
    );
    advanceFirstRunToPasswordStep();

    const firstSecret = "SuperStrongPassphrase123!";
    const secondSecret = "AnotherStrongPassphrase456!";
    const pwInput = screen.getByLabelText("暗号化パスワード");
    fireEvent.change(pwInput, { target: { value: firstSecret } });

    // Act
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "コピー" }));
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(30_000);
    });
    fireEvent.change(pwInput, { target: { value: secondSecret } });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "コピー" }));
    });
    unmount();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(15_000);
    });

    // Assert
    expect(clipboardText).toBe(secondSecret);
    expect(readText).not.toHaveBeenCalled();

    // Act
    await act(async () => {
      await vi.advanceTimersByTimeAsync(30_000);
    });

    // Assert
    expect(readText).toHaveBeenCalledTimes(1);
    expect(writeText).toHaveBeenLastCalledWith("");
    expect(clipboardText).toBe("");

    // Arrange
    writeText.mockClear();
    readText.mockClear();
    render(
      <FirstRunWizardDialog open onOpenChange={() => {}} lang="ja" t={tJa} onComplete={() => {}} />,
    );
    advanceFirstRunToPasswordStep();
    fireEvent.change(screen.getByLabelText("暗号化パスワード"), { target: { value: firstSecret } });

    // Act
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "コピー" }));
    });
    clipboardText = "user-copied-something-else";
    await act(async () => {
      await vi.advanceTimersByTimeAsync(45_000);
    });

    // Assert
    expect(readText).toHaveBeenCalledTimes(1);
    expect(writeText).toHaveBeenCalledTimes(1);
    expect(writeText).toHaveBeenCalledWith(firstSecret);
    expect(clipboardText).toBe("user-copied-something-else");
  });

  it("blocks proceeding when destination folder is the same as or inside a backup source folder", () => {
    // Arrange
    render(
      <FirstRunWizardDialog open onOpenChange={() => {}} lang="ja" t={tJa} onComplete={() => {}} />,
    );

    // Act
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));

    const destInput = screen.getByPlaceholderText("例：~/Backups/kura/personal");
    fireEvent.change(destInput, { target: { value: "~/Documents/backup" } });

    // Assert
    expect(screen.getByRole("alert")).toBeTruthy();
    const nextBtn = screen.getByRole("button", { name: /次へ/ });
    expect(nextBtn.hasAttribute("disabled")).toBe(true);
  });

  it("creates a Google Drive-only profile with default 10 Mbps write speed limit and displays it on review", () => {
    // Arrange
    const onComplete = vi.fn();
    render(
      <FirstRunWizardDialog
        open
        onOpenChange={() => {}}
        lang="ja"
        t={tJa}
        onComplete={onComplete}
      />,
    );

    // Act
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));

    selectOption("保存先の種類", "Google ドライブ");
    fireEvent.change(screen.getByPlaceholderText("例：KuraBackups/personal"), {
      target: { value: "KuraBackups/cloud-docs" },
    });

    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    fireEvent.click(screen.getByRole("button", { name: /強力なパスワードを生成/ }));
    fireEvent.click(screen.getByRole("checkbox", { name: /パスワードマネージャー/ }));
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));

    // Assert
    expect(screen.getByText(/10 Mbps/)).toBeTruthy();

    // Act
    fireEvent.click(screen.getByRole("button", { name: /この内容で設定を作成/ }));

    // Assert
    expect(onComplete).toHaveBeenCalledTimes(1);
    const [profile] = onComplete.mock.calls[0];
    expect(profile.targets).toHaveLength(1);
    expect(profile.targets[0]?.type).toBe("gdrive");
    expect(profile.targets[0]?.primary).toBe(true);
    expect(profile.targets[0]?.options.repo_subpath).toBe("KuraBackups/cloud-docs");
    expect(profile.targets[0]?.recovery.uploadLimitValue).toBe(10);
    expect(profile.targets[0]?.recovery.uploadLimitUnit).toBe("Mbps");
    expect(profile.targets[0]?.recovery.uploadLimitKiB).toBe(1220);
  });

  it("saves custom default exclusion patterns and blocks proceeding when exclusion count exceeds limit", () => {
    // Arrange
    const onSaveDefaultExclude = vi.fn();
    render(
      <FirstRunWizardDialog
        open
        onOpenChange={() => {}}
        lang="ja"
        t={tJa}
        defaultExcludePatterns={["**/*.log"]}
        onSaveDefaultExclude={onSaveDefaultExclude}
        onComplete={() => {}}
      />,
    );

    // Act
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    const excludeArea = screen.getByPlaceholderText("例：**/node_modules/**");
    expect(screen.getByDisplayValue("**/*.log")).toBe(excludeArea);

    fireEvent.change(excludeArea, { target: { value: "**/*.log\n**/dist/**" } });
    fireEvent.click(screen.getByRole("button", { name: "既定値として保存" }));
    expect(onSaveDefaultExclude).toHaveBeenCalledWith(["**/*.log", "**/dist/**"]);
    expect(screen.getByRole("button", { name: "既定値として保存しました" })).toBeTruthy();

    const tooMany = Array.from({ length: 501 }, (_, i) => `**/*.tmp-${i}`).join("\n");
    fireEvent.change(excludeArea, { target: { value: tooMany } });

    // Assert
    expect(screen.getByRole("alert").textContent).toContain("500");
    expect(screen.getByRole("button", { name: /次へ/ }).hasAttribute("disabled")).toBe(true);
  });

  it("uses OS-detected presetFolders for folder choices and default selection", () => {
    // Arrange
    const onComplete = vi.fn();
    render(
      <FirstRunWizardDialog
        open
        onOpenChange={() => {}}
        lang="ja"
        t={tJa}
        presetFolders={[
          { id: "docs", path: "~/OneDrive/Documents" },
          { id: "pics", path: "~/ピクチャ" },
          { id: "desk", path: String.raw`D:\Desktop` },
        ]}
        onComplete={onComplete}
      />,
    );

    // Act
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    expect(screen.getByText("~/OneDrive/Documents")).toBeTruthy();
    expect(screen.getByText("~/ピクチャ")).toBeTruthy();
    expect(screen.getByText(String.raw`D:\Desktop`)).toBeTruthy();
    expect(screen.getByText("~/Downloads")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    fireEvent.change(screen.getByLabelText("暗号化パスワード"), {
      target: { value: "detected-presets-passphrase" },
    });
    fireEvent.click(screen.getByRole("checkbox"));
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    fireEvent.click(screen.getByRole("button", { name: /この内容で設定を作成/ }));

    // Assert
    expect(onComplete).toHaveBeenCalledTimes(1);
    const [profile] = onComplete.mock.calls[0];
    expect(profile.targets[0]?.selection.paths).toEqual(["~/OneDrive/Documents"]);
  });

  it("emits backend-compatible repo_path and uses secure password input in ConnectExistingDialog", () => {
    // Arrange
    const onComplete = vi.fn();
    render(
      <ConnectExistingDialog
        open
        onOpenChange={() => {}}
        lang="ja"
        t={tJa}
        onComplete={onComplete}
      />,
    );

    // Act
    expect(screen.getByRole("combobox", { name: "保存先の種類" })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    const pwInput = screen.getByLabelText("暗号化パスワード");
    expect(pwInput.tagName).toBe("TEXTAREA");
    expect(pwInput.classList.contains("masked")).toBe(true);
    expect(pwInput.getAttribute("autocomplete")).toBe("current-password");
    fireEvent.change(pwInput, {
      target: { value: "existing-secret-passphrase" },
    });
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    const modeTrigger = screen.getByRole("combobox", { name: "使い方" });
    fireEvent.click(modeTrigger);
    expect(
      screen.getByRole("option", { name: "復元とバックアップ（書き込みも許可）" }),
    ).toBeTruthy();
    fireEvent.click(screen.getByRole("option", { name: "復元専用（読み取りのみ）" }));
    fireEvent.click(screen.getByRole("button", { name: /このバックアップを読み込む/ }));

    // Assert
    expect(onComplete).toHaveBeenCalledTimes(1);
    const [id, _name, target, submittedPassword] = onComplete.mock.calls[0];
    expect(id).toBe("migrated");
    expect(target.options).toEqual({ repo_path: "~/Backups/kura/old" });
    expect(target.recovery.uploadLimitKiB).toBe(0);
    expect(submittedPassword).toBe("existing-secret-passphrase");
  });

  it("sets default 10 Mbps upload limit when ConnectExistingDialog connects to Google Drive", () => {
    // Arrange
    const onComplete = vi.fn();
    render(
      <ConnectExistingDialog
        open
        onOpenChange={() => {}}
        lang="ja"
        t={tJa}
        onComplete={onComplete}
      />,
    );

    // Act
    selectOption("保存先の種類", "Google ドライブ");
    fireEvent.change(screen.getByPlaceholderText("例：KuraBackups/work"), {
      target: { value: "KuraBackups/legacy" },
    });
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    fireEvent.change(screen.getByLabelText("暗号化パスワード"), {
      target: { value: "existing-gdrive-passphrase" },
    });
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    fireEvent.click(screen.getByRole("button", { name: /このバックアップを読み込む/ }));

    // Assert
    expect(onComplete).toHaveBeenCalledTimes(1);
    const [, , target] = onComplete.mock.calls[0];
    expect(target.type).toBe("gdrive");
    expect(target.recovery.uploadLimitValue).toBe(10);
    expect(target.recovery.uploadLimitUnit).toBe("Mbps");
    expect(target.recovery.uploadLimitKiB).toBe(1220);
  });

  it("preserves multiline encryption passwords including newlines", () => {
    // Arrange
    const onComplete = vi.fn();
    render(
      <FirstRunWizardDialog
        open
        onOpenChange={() => {}}
        lang="ja"
        t={tJa}
        onComplete={onComplete}
      />,
    );

    // Act
    for (let i = 0; i < 4; i += 1) {
      fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    }
    const pwArea = screen.getByLabelText<HTMLTextAreaElement>("暗号化パスワード");
    const multilineSecret = "line-one-secret\nline-two-secret\nline-three";
    fireEvent.change(pwArea, { target: { value: multilineSecret } });
    fireEvent.click(screen.getByRole("checkbox"));
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    fireEvent.click(screen.getByRole("button", { name: /この内容で設定を作成/ }));

    // Assert
    expect(pwArea.tagName).toBe("TEXTAREA");
    expect(onComplete).toHaveBeenCalledTimes(1);
    const [, submittedPassword] = onComplete.mock.calls[0];
    expect(submittedPassword).toBe(multilineSecret);
  });

  it("allows initiating Google Drive OAuth directly from the wizard and updates status to connected", async () => {
    // Arrange
    resetKuraStoreForTest();
    const oauthSpy = vi.spyOn(kuraApi.system, "startGDriveOAuth").mockResolvedValueOnce();
    render(
      <FirstRunWizardDialog open onOpenChange={() => {}} lang="ja" t={tJa} onComplete={() => {}} />,
    );

    // Act
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    selectOption("保存先の種類", "Google ドライブ");
    expect(screen.getByText("Google ドライブ未連携")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "Google ドライブと連携する" }));

    // Assert
    await vi.waitFor(() => {
      expect(oauthSpy).toHaveBeenCalledWith("kura-gdrive", "", "");
      expect(screen.getByText("Google ドライブ連携済み（kura-gdrive）")).toBeTruthy();
      expect(screen.getByRole("button", { name: "再認証する" })).toBeTruthy();
    });
    oauthSpy.mockRestore();
    resetKuraStoreForTest();
  });
});

describe("VirtualList shrink-after-scroll & accessibility", () => {
  it("clamps scroll position when items shrink so filtered results never render blank", () => {
    // Arrange
    const bigItems = Array.from({ length: 200 }, (_, i) => ({ id: `i-${i}`, label: `Item ${i}` }));
    const { rerender } = render(
      <VirtualList
        items={bigItems}
        itemHeight={32}
        viewportHeight={160}
        ariaLabel="Test list"
        getKey={(item) => item.id}
        renderItem={(item) => <span>{item.label}</span>}
      />,
    );

    // Act
    const smallItems = bigItems.slice(0, 2);
    rerender(
      <VirtualList
        items={smallItems}
        itemHeight={32}
        viewportHeight={160}
        ariaLabel="Test list"
        getKey={(item) => item.id}
        renderItem={(item) => <span>{item.label}</span>}
      />,
    );

    // Assert
    const rows = screen.getAllByRole("listitem");
    expect(rows.length).toBe(2);
    expect(rows[0]?.getAttribute("aria-setsize")).toBe("2");
    expect(rows[0]?.getAttribute("aria-posinset")).toBe("1");
  });
});
