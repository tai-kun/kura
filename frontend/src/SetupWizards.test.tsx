import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import { embeddedCatalogs } from "./api/kura";
import { ConnectExistingDialog, FirstRunWizardDialog } from "./components/SetupWizards";
import { VirtualList } from "./components/VirtualList";

afterEach(() => {
  cleanup();
});

const tJa = (key: string) => embeddedCatalogs.ja[key] ?? key;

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

    // Step 0 -> Step 1
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));

    // Assert .gitignore is checked by default & priority collapsible starts collapsed
    const priorityTrigger = screen.getByRole("button", { name: /対象の判定優先順位について/ });
    expect(priorityTrigger.getAttribute("aria-expanded")).toBe("false");
    fireEvent.click(priorityTrigger);
    expect(priorityTrigger.getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByText(/強制対象パターン/)).toBeTruthy();

    // Update exclusion patterns
    const excludeArea = screen.getByPlaceholderText("例：**/node_modules/**");
    fireEvent.change(excludeArea, { target: { value: "*.tmp\n**/*.log" } });

    // Step 1 -> Step 2 (Destination)
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));

    // Step 2 -> Step 3 (Schedule & Retention)
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    fireEvent.change(screen.getByLabelText("バックアップのタイミング"), {
      target: { value: "daily" },
    });
    fireEvent.change(screen.getByLabelText("直近の履歴"), { target: { value: "7" } });
    fireEvent.change(screen.getByLabelText("日次（毎日）"), { target: { value: "30" } });

    // Step 3 -> Step 4 (Password)
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));

    // Generate strong password via button
    fireEvent.click(screen.getByRole("button", { name: /強力なパスワードを生成/ }));
    const pwInput = document.querySelector<HTMLInputElement>('input[type="password"]');
    expect(pwInput).not.toBeNull();
    expect(pwInput?.value.length).toBe(20);

    // Open generator settings popover and verify ambiguous toggle exists
    fireEvent.click(screen.getByRole("button", { name: "パスワード生成設定" }));
    expect(screen.getByText(/紛らわしい文字を省く/)).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "この条件で生成" }));

    // Confirm password backup checkbox -> Step 4 -> Create
    fireEvent.click(screen.getByRole("checkbox", { name: /パスワードマネージャー/ }));
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    fireEvent.click(screen.getByRole("button", { name: /この内容で設定を作成/ }));

    // Assert
    expect(onComplete).toHaveBeenCalledTimes(1);
    const [profile, password] = onComplete.mock.calls[0];
    expect(profile.id).toBe("default");
    expect(profile.name).toBe("大切なファイル");
    expect(profile.targets[0]?.selection.paths).toContain("/home/user/Documents");
    expect(profile.targets[0]?.selection.exclude).toEqual(["*.tmp", "**/*.log"]);
    expect(profile.targets[0]?.selection.respectGitignore).toBe(true);
    expect(profile.targets[0]?.schedule).toBe("daily");
    expect(profile.targets[0]?.retention.keepLast).toBe(7);
    expect(profile.targets[0]?.retention.keepDaily).toBe(30);
    expect(password.length).toBe(20);
  });

  it("blocks proceeding when destination folder is the same as or inside a backup source folder", () => {
    // Arrange
    render(
      <FirstRunWizardDialog open onOpenChange={() => {}} lang="ja" t={tJa} onComplete={() => {}} />,
    );

    // Step 0 -> Step 1 -> Step 2
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));

    // Act: enter a destination inside /home/user/Documents (selected by default)
    const destInput = screen.getByPlaceholderText("例：/var/backups/kura/personal");
    fireEvent.change(destInput, { target: { value: "/home/user/Documents/backup" } });

    // Assert
    expect(screen.getByRole("alert")).toBeTruthy();
    const nextBtn = screen.getByRole("button", { name: /次へ/ });
    expect(nextBtn.hasAttribute("disabled")).toBe(true);
  });

  it("creates a Google Drive-only profile without any local target when Google Drive is selected", () => {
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

    // Step 0 -> Step 1 -> Step 2 (Destination)
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));

    // Choose Google Drive as primary destination
    fireEvent.change(screen.getByLabelText("保存先の種類"), { target: { value: "gdrive" } });
    fireEvent.change(screen.getByPlaceholderText("例：KuraBackups/personal"), {
      target: { value: "KuraBackups/cloud-docs" },
    });

    // Step 2 -> Step 3 -> Step 4 (Password) -> Step 5 (Review) -> Create
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    fireEvent.click(screen.getByRole("button", { name: /強力なパスワードを生成/ }));
    fireEvent.click(screen.getByRole("checkbox", { name: /パスワードマネージャー/ }));
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    fireEvent.click(screen.getByRole("button", { name: /この内容で設定を作成/ }));

    // Assert
    expect(onComplete).toHaveBeenCalledTimes(1);
    const [profile] = onComplete.mock.calls[0];
    expect(profile.targets).toHaveLength(1);
    expect(profile.targets[0]?.type).toBe("gdrive");
    expect(profile.targets[0]?.primary).toBe(true);
    expect(profile.targets[0]?.options.repo_subpath).toBe("KuraBackups/cloud-docs");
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

    // Step 0 -> Step 1
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    const excludeArea = screen.getByPlaceholderText("例：**/node_modules/**");
    expect(screen.getByDisplayValue("**/*.log")).toBe(excludeArea);

    // Save updated default
    fireEvent.change(excludeArea, { target: { value: "**/*.log\n**/dist/**" } });
    fireEvent.click(screen.getByRole("button", { name: "既定値として保存" }));
    expect(onSaveDefaultExclude).toHaveBeenCalledWith(["**/*.log", "**/dist/**"]);
    expect(screen.getByRole("button", { name: "既定値として保存しました" })).toBeTruthy();

    // Exceed 500 exclusion patterns -> blocks Next button & shows alert
    const tooMany = Array.from({ length: 501 }, (_, i) => `**/*.tmp-${i}`).join("\n");
    fireEvent.change(excludeArea, { target: { value: tooMany } });
    expect(screen.getByRole("alert").textContent).toContain("500");
    expect(screen.getByRole("button", { name: /次へ/ }).hasAttribute("disabled")).toBe(true);
  });

  it("emits backend-compatible repo_path and displays updated read_write label in ConnectExistingDialog", () => {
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
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    const pwInput = document.querySelector<HTMLInputElement>('input[type="password"]');
    expect(pwInput).not.toBeNull();
    if (pwInput) {
      fireEvent.input(pwInput, { target: { value: "existing-secret" } });
    }
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    expect(screen.getByText("復元とバックアップ（書き込みも許可）")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: /このバックアップを読み込む/ }));

    // Assert
    expect(onComplete).toHaveBeenCalledTimes(1);
    const [id, _name, target] = onComplete.mock.calls[0];
    expect(id).toBe("migrated");
    expect(target.options).toEqual({ repo_path: "/mnt/backup/kura/old" });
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

    // Act: shrink list down to 2 items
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
