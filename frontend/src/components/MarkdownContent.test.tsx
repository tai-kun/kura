import { cleanup, fireEvent, render, screen } from "@solidjs/testing-library";
import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import { MarkdownContent } from "./MarkdownContent";

afterEach(cleanup);

describe("MarkdownContent", () => {
  it("renders headings, lists, code, bold, and safe links from GitHub release notes", () => {
    const onOpenUrl = vi.fn();
    const md = [
      "## What's Changed",
      "",
      "- **feat(i18n)**: add `locales/*.json` support by [tai-kun](https://github.com/tai-kun)",
      "- fix(ui): preserve `snake_case_var` without italics",
      "",
      "**Full Changelog**: https://github.com/tai-kun/kura/compare/v0.5.0...v0.5.1",
    ].join("\n");

    const { container } = render(() => <MarkdownContent source={md} onOpenUrl={onOpenUrl} />);

    expect(screen.getByRole("heading", { name: "What's Changed" })).toBeTruthy();
    expect(container.querySelectorAll("ul.md-list > li")).toHaveLength(2);
    expect(container.querySelector("code.md-inline-code")?.textContent).toBe("locales/*.json");
    expect(container.querySelector("em")).toBeNull();

    const links = container.querySelectorAll("a.md-link");
    expect(links).toHaveLength(2);
    expect(links[0]?.getAttribute("href")).toBe("https://github.com/tai-kun");
    expect(links[1]?.getAttribute("href")).toBe(
      "https://github.com/tai-kun/kura/compare/v0.5.0...v0.5.1",
    );

    if (links[0]) {
      fireEvent.click(links[0]);
    }
    expect(onOpenUrl).toHaveBeenCalledWith("https://github.com/tai-kun");
  });

  it("blocks unsafe javascript: URLs and renders them as plain text", () => {
    const { container } = render(() => (
      <MarkdownContent source="[click](javascript:alert(1)) and **bold**" />
    ));
    expect(container.querySelector("a")).toBeNull();
    expect(container.textContent).toContain("click");
    expect(container.querySelector("strong")?.textContent).toBe("bold");
  });
});
