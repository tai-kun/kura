import { cleanup, render, screen } from "../testUtils";
import { afterEach, describe, expect, it } from "vite-plus/test";
import { StatusIndicator } from "./StatusIndicator";
import type { StatusIndicatorState } from "./StatusIndicator";

afterEach(() => {
  cleanup();
});

describe("StatusIndicator", () => {
  const states: Array<{ state: StatusIndicatorState; label: string }> = [
    { state: "ok", label: "成功" },
    { state: "running", label: "バックアップ中" },
    { state: "warn", label: "警告あり" },
    { state: "err", label: "失敗" },
    { state: "muted", label: "待機中" },
  ];

  it("renders all five states with role='img' and aria-label when label is provided", () => {
    for (const { state, label } of states) {
      // Arrange & Act
      const { unmount } = render(() => <StatusIndicator state={state} label={label} />);
      const indicator = screen.getByRole("img", { name: label });

      // Assert
      expect(indicator.getAttribute("data-status")).toBe(state);
      expect(indicator.getAttribute("aria-hidden")).toBeNull();
      const svg = indicator.querySelector("svg");
      expect(svg).not.toBeNull();
      expect(svg?.getAttribute("aria-hidden")).toBe("true");
      if (state === "running") {
        expect(svg?.classList.contains("kura-spinner")).toBe(true);
      }

      unmount();
    }
  });

  it("sets aria-hidden='true' and omits role/aria-label when label is omitted", () => {
    // Arrange & Act
    const { container } = render(() => <StatusIndicator state="ok" />);
    const indicator = container.querySelector("[data-status='ok']");

    // Assert
    expect(indicator).not.toBeNull();
    expect(indicator?.getAttribute("aria-hidden")).toBe("true");
    expect(indicator?.getAttribute("role")).toBeNull();
    expect(indicator?.getAttribute("aria-label")).toBeNull();
  });

  it("uses distinct SVG primitives for ok/muted dots, running spinner, warn triangle, and err circle-x", () => {
    // Arrange & Act
    const { container: okContainer } = render(() => <StatusIndicator state="ok" />);
    const { container: runningContainer } = render(() => <StatusIndicator state="running" />);
    const { container: warnContainer } = render(() => <StatusIndicator state="warn" />);
    const { container: errContainer } = render(() => <StatusIndicator state="err" />);
    const { container: mutedContainer } = render(() => <StatusIndicator state="muted" />);

    // Assert
    expect(okContainer.querySelector("circle")).not.toBeNull();
    expect(runningContainer.querySelector("svg.kura-spinner")).not.toBeNull();
    expect(warnContainer.querySelector("path")?.getAttribute("d")).toContain("21.73");
    expect(errContainer.querySelector("path")?.getAttribute("d")).toContain("m15 9-6 6");
    expect(mutedContainer.querySelector("circle")).not.toBeNull();
  });
});
