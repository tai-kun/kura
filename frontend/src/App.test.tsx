import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import { App } from "./App";
import { VirtualList } from "./components/VirtualList";
import { resetKuraStoreForTest } from "./state/kuraStore";

afterEach(() => {
  cleanup();
  resetKuraStoreForTest();
});

async function renderApp(): Promise<void> {
  await act(async () => {
    render(<App />);
  });
}

describe("Kura App (React 19, no useEffect, ui-sdk)", () => {
  it("renders empty state with 3-step onboarding guide and clear Japanese CTAs", async () => {
    // Arrange & Act
    await renderApp();

    // Assert
    expect(screen.getByText("まだバックアップ設定がありません")).toBeTruthy();
    expect(screen.getByText("対象のフォルダーを選ぶ")).toBeTruthy();
    expect(screen.getByRole("button", { name: /バックアップの設定/ })).toBeTruthy();
    expect(screen.getByRole("button", { name: /既存のバックアップを読み込む/ })).toBeTruthy();
  });

  it("switches language and theme via top-nav selects without reload", async () => {
    // Arrange
    await renderApp();
    expect(screen.getByText("ホーム")).toBeTruthy();

    // Act: switch theme to dark, then light, then system
    const themeSelect = screen.getByLabelText("テーマ");
    await act(async () => {
      fireEvent.change(themeSelect, { target: { value: "dark" } });
    });
    expect(document.documentElement.dataset.theme).toBe("dark");

    await act(async () => {
      fireEvent.change(themeSelect, { target: { value: "light" } });
    });
    expect(document.documentElement.dataset.theme).toBe("light");

    await act(async () => {
      fireEvent.change(themeSelect, { target: { value: "system" } });
    });
    expect(document.documentElement.dataset.theme).toBeUndefined();

    // Act: switch language via select
    const langSelect = screen.getByLabelText("言語");
    await act(async () => {
      fireEvent.change(langSelect, { target: { value: "en" } });
    });

    // Assert
    expect(screen.getByText("Dashboard")).toBeTruthy();
    expect(screen.getByText("Restore & Diff")).toBeTruthy();
  });

  it("walks through the Timeshift-style horizontal stepper wizard with selectable folders and field help", async () => {
    // Arrange
    await renderApp();
    fireEvent.click(screen.getByRole("button", { name: /バックアップの設定/ }));

    // Assert Step 1 (Name) + Help popover
    expect(screen.getByRole("dialog")).toBeTruthy();
    expect(screen.getByRole("heading", { name: "バックアップの設定" })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "設定の名前のヘルプ" }));
    expect(screen.getByText("設定の名前とは")).toBeTruthy();

    // Act: Move to Step 2 (Target folders, exclusions, .gitignore, priority disclosure)
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    expect(screen.getByText("よく使われるフォルダーから選択")).toBeTruthy();
    expect(screen.getByText("ドキュメント")).toBeTruthy();
    expect(screen.getByText("写真")).toBeTruthy();
    expect(screen.getByPlaceholderText("例：~/Work")).toBeTruthy();
    expect(screen.getByText(/glob パターン不可・# 始まりはコメント/)).toBeTruthy();
    expect(screen.getByText(/除外パターンを入力/)).toBeTruthy();
    expect(screen.getByText(".gitignore のルールに従う")).toBeTruthy();

    // Act: Move to Step 3 (Destination + optional mount check)
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    expect(screen.getByText("バックアップの保存先フォルダーパスを入力")).toBeTruthy();
    expect(screen.getByText(/接続確認パス/)).toBeTruthy();
  });

  it("supports progressive disclosure in History & Diagnostics filters", async () => {
    // Arrange
    await renderApp();
    fireEvent.click(screen.getByRole("tab", { name: /履歴・診断/ }));

    // Act
    const filterTrigger = screen.getByRole("button", { name: /絞り込み/ });
    fireEvent.click(filterTrigger);

    // Assert
    expect(screen.getByLabelText("Filter status")).toBeTruthy();
    expect(screen.getByLabelText("Filter operation")).toBeTruthy();
  });

  it("displays app version and opens GitHub repository link via Wails Browser.OpenURL", async () => {
    const openUrl = vi.fn().mockResolvedValue(undefined);
    const prevWails = window.wails;
    window.wails = { ...prevWails, Browser: { OpenURL: openUrl } };
    try {
      await renderApp();
      expect(screen.getByText("バックアップ: 待機中")).toBeTruthy();
      const versionEl = screen.getByTestId("status-app-version");
      expect(versionEl.textContent).toMatch(/^v/);
      const repoLink = screen.getByRole("link", { name: /GitHub/i });
      expect(repoLink.getAttribute("href")).toBe("https://github.com/tai-kun/kura");
      expect(repoLink.getAttribute("target")).toBe("_blank");
      expect(repoLink.getAttribute("rel")).toContain("noopener");
      fireEvent.click(repoLink);
      expect(openUrl).toHaveBeenCalledWith("https://github.com/tai-kun/kura");
    } finally {
      window.wails = prevWails;
    }
  });
});

describe("VirtualList (virtualization & layout thrashing prevention)", () => {
  it("renders only visible window DOM nodes for 5,000 log rows", () => {
    // Arrange
    const items = Array.from({ length: 5000 }, (_, i) => ({ id: `row-${i}`, label: `Log #${i}` }));

    // Act
    render(
      <VirtualList
        items={items}
        itemHeight={32}
        viewportHeight={320}
        overscan={2}
        ariaLabel="Large log list"
        getKey={(item) => item.id}
        renderItem={(item) => <span>{item.label}</span>}
      />,
    );
    const rendered = screen.getAllByRole("listitem");

    // Assert (guard against vacuously true empty list)
    expect(rendered.length).toBeGreaterThan(0);
    expect(rendered.length).toBeLessThan(25);
  });
});
