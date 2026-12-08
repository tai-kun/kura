import { describe, expect, it } from "vite-plus/test";
import { matchesFileFilter } from "./fileFilter";

describe("matchesFileFilter", () => {
  it("returns true for empty or whitespace queries across all modes", () => {
    expect(matchesFileFilter("~/Documents/notes.md", "name", "")).toBe(true);
    expect(matchesFileFilter("~/Documents/notes.md", "ext", "   ")).toBe(true);
    expect(matchesFileFilter("~/Documents/notes.md", "glob", "")).toBe(true);
  });

  it("matches case-insensitive substrings in name mode", () => {
    expect(matchesFileFilter("~/Documents/Architecture-Notes.md", "name", "arch")).toBe(true);
    expect(matchesFileFilter("~/Documents/Architecture-Notes.md", "name", "tax")).toBe(false);
  });

  it("matches single and comma/space-separated extensions with or without leading dot", () => {
    expect(matchesFileFilter("~/Documents/2026-tax-receipts.pdf", "ext", "pdf")).toBe(true);
    expect(matchesFileFilter("~/Documents/2026-tax-receipts.pdf", "ext", ".PDF")).toBe(true);
    expect(matchesFileFilter("~/Projects/kura/docs/spec.md", "ext", "pdf, md")).toBe(true);
    expect(matchesFileFilter("~/Projects/kura/config.toml", "ext", "pdf md")).toBe(false);
  });

  it("matches basename and full-path glob patterns with *, **, and ?", () => {
    expect(matchesFileFilter("~/Projects/kura/docs/spec.md", "glob", "*.md")).toBe(true);
    expect(matchesFileFilter("~/Projects/kura/docs/spec.md", "glob", "**/*.md")).toBe(true);
    expect(matchesFileFilter("spec.md", "glob", "**/*.md")).toBe(true);
    expect(matchesFileFilter("~/Projects/kura/docs/spec.md", "glob", "**/docs/*.md")).toBe(true);
    expect(matchesFileFilter("~/Documents/2026-tax-receipts.pdf", "glob", "**/docs/*.md")).toBe(
      false,
    );
    expect(matchesFileFilter("~/Documents/a1.txt", "glob", "a?.txt")).toBe(true);
    expect(matchesFileFilter("~/Documents/a12.txt", "glob", "a?.txt")).toBe(false);
    expect(matchesFileFilter("~/Documents/sub/file.pdf", "glob", "~/Documents/*.pdf")).toBe(false);
    expect(matchesFileFilter("~/Documents/sub/file.pdf", "glob", "~/Documents/**/*.pdf")).toBe(
      true,
    );
  });
});
