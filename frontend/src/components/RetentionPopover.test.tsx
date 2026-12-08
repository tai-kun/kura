import { cleanup, fireEvent, render, screen } from "../testUtils";
import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import { RetentionPopover } from "./RetentionPopover";

afterEach(() => {
  vi.useRealTimers();
  cleanup();
});

const SAMPLE_RETENTION = {
  groupBy: "tags",
  keepLast: 5,
  keepDaily: 14,
  keepWeekly: 8,
  keepMonthly: 12,
  minKeepGuard: 1,
};

describe("RetentionPopover", () => {
  it("shows unabbreviated retention breakdown when clicking the dotted trigger", () => {
    // Arrange
    render(() => <RetentionPopover lang="ja" retention={SAMPLE_RETENTION} />);

    // Act
    const trigger = screen.getByRole("button", { name: /5\/14\/8\/12/ });
    fireEvent.click(trigger);

    // Assert
    expect(screen.getByText("世代管理（保存期間）の内訳")).toBeTruthy();
    expect(screen.getByText("5 件")).toBeTruthy();
    expect(screen.getByText("14 日分")).toBeTruthy();
    expect(screen.getByText("8 週分")).toBeTruthy();
    expect(screen.getByText("12 か月分")).toBeTruthy();
  });

  it("clears pending hover timers via ref cleanup on unmount", () => {
    // Arrange
    vi.useFakeTimers();
    const clearSpy = vi.spyOn(window, "clearTimeout");
    const { unmount } = render(() => <RetentionPopover lang="ja" retention={SAMPLE_RETENTION} />);

    // Act
    fireEvent.mouseEnter(screen.getByRole("button", { name: /5\/14\/8\/12/ }));
    unmount();

    // Assert
    expect(clearSpy).toHaveBeenCalled();
    clearSpy.mockRestore();
  });
});
