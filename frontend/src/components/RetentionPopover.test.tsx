import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vite-plus/test";
import { RetentionPopover } from "./RetentionPopover";

afterEach(() => {
  cleanup();
});

describe("RetentionPopover", () => {
  it("shows unabbreviated retention breakdown when clicking the dotted trigger", () => {
    // Arrange
    render(
      <RetentionPopover
        lang="ja"
        retention={{
          groupBy: "tags",
          keepLast: 5,
          keepDaily: 14,
          keepWeekly: 8,
          keepMonthly: 12,
          minKeepGuard: 1,
        }}
      />,
    );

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
});
