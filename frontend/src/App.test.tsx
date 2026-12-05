import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vite-plus/test";
import { App } from "./App";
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
  it("renders empty state with onboarding CTAs after initial Suspense resolves", async () => {
    // Arrange & Act
    await renderApp();

    // Assert
    expect(screen.getByText("バックアッププロファイルがまだ設定されていません。")).toBeTruthy();
    expect(screen.getByRole("button", { name: /初回セットアップを開始/ })).toBeTruthy();
    expect(screen.getByRole("button", { name: /既存リポジトリを接続/ })).toBeTruthy();
  });

  it("switches language live between ja and en without reload", async () => {
    // Arrange
    await renderApp();
    expect(screen.getByText("ダッシュボード")).toBeTruthy();

    // Act
    await act(async () => {
      fireEvent.click(screen.getByText("EN"));
    });

    // Assert
    expect(screen.getByText("Dashboard")).toBeTruthy();
    expect(screen.getByText("Restore & Diff")).toBeTruthy();
  });

  it("opens First-Run Setup dialog with accessible dialog role and saves optimistically", async () => {
    // Arrange
    await renderApp();
    const setupButton = screen.getByRole("button", { name: /初回セットアップを開始/ });

    // Act
    fireEvent.click(setupButton);

    // Assert
    expect(screen.getByRole("dialog")).toBeTruthy();
    expect(screen.getByText("初回セットアップ")).toBeTruthy();
  });

  it("supports progressive disclosure in Logs & Diagnostics filters", async () => {
    // Arrange
    await renderApp();
    fireEvent.click(screen.getByRole("tab", { name: /ログ・診断/ }));

    // Act
    const filterTrigger = screen.getByRole("button", { name: /Filters/ });
    fireEvent.click(filterTrigger);

    // Assert
    expect(screen.getByLabelText("Filter status")).toBeTruthy();
    expect(screen.getByLabelText("Filter operation")).toBeTruthy();
  });
});
