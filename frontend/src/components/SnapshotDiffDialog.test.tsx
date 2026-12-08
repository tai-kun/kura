import { cleanup, fireEvent, render, screen } from "../testUtils";
import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import type { DiffEntry } from "../types/kura";
import { SnapshotDiffDialog } from "./SnapshotDiffDialog";

describe("SnapshotDiffDialog (virtualized Tree)", () => {
  afterEach(() => cleanup());

  it("virtualizes 2,000 diff entries using visibleTreeRows so only nearby DOM nodes mount", () => {
    const entries: Array<DiffEntry> = Array.from({ length: 2000 }, (_, i) => ({
      modifier: i % 3 === 0 ? "+" : i % 3 === 1 ? "M" : "-",
      path: `~/Archive/folder-${Math.floor(i / 100)}/file-${i}.txt`,
      sizeDiff: i % 3 === 2 ? -512 : 1024,
    }));

    render(() => (
      <SnapshotDiffDialog
        open
        onOpenChange={vi.fn()}
        title="2つの履歴の違いを見る"
        entries={entries}
        loading={false}
        lang="ja"
      />
    ));

    const tree = screen.getByRole("tree", { name: "差分ツリー" });
    const renderedItems = tree.querySelectorAll('[data-slot="tree-item"]');
    expect(renderedItems.length).toBeGreaterThan(0);
    expect(renderedItems.length).toBeLessThan(60);

    // Collapsing the root folder reduces visible rows to 1
    fireEvent.click(screen.getByText("~/Archive"));
    expect(tree.querySelectorAll('[data-slot="tree-item"]').length).toBe(1);
  });

  it("renders a full-layout skeleton and disables action buttons while loading", () => {
    render(() => (
      <SnapshotDiffDialog
        open
        onOpenChange={() => undefined}
        title="2つの履歴の違いを見る"
        entries={[]}
        loading
        lang="ja"
      />
    ));

    expect(document.querySelector(".restore-diff-skeleton-tree")).not.toBeNull();
    const copyBtn = screen.getByRole("button", { name: "差分をコピー" });
    expect(copyBtn.hasAttribute("disabled")).toBe(true);
    const searchInput = screen.getByLabelText("差分をパスで絞り込み");
    expect(searchInput.hasAttribute("disabled")).toBe(true);
  });
});
