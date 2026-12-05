import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import { embeddedCatalogs } from "./api/kura";
import { ConnectExistingDialog, FirstRunWizardDialog } from "./components/SetupWizards";
import { VirtualList } from "./components/VirtualList";

afterEach(() => {
  cleanup();
});

const tJa = (key: string) => embeddedCatalogs.ja[key] ?? key;

describe("SetupWizards contract & Japanese ID regression tests", () => {
  it("generates a valid fallback profile ID for Japanese names and emits selected folders", () => {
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

    // Act: Step 0 (Japanese default name) -> Step 1 -> Step 2 -> Step 3 -> Step 4 -> Create
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));

    const pwInput = document.querySelector<HTMLInputElement>('input[type="password"]');
    expect(pwInput).not.toBeNull();
    if (pwInput) {
      fireEvent.input(pwInput, { target: { value: "strong-passphrase" } });
    }
    fireEvent.click(screen.getByRole("checkbox"));
    fireEvent.click(screen.getByRole("button", { name: /次へ/ }));
    fireEvent.click(screen.getByRole("button", { name: /この内容で設定を作成/ }));

    // Assert
    expect(onComplete).toHaveBeenCalledTimes(1);
    const [profile, password] = onComplete.mock.calls[0];
    expect(profile.id).toBe("default");
    expect(profile.name).toBe("大切なファイル");
    expect(profile.targets[0]?.selection.paths).toContain("/home/user/Documents");
    expect(password).toBe("strong-passphrase");
  });

  it("emits backend-compatible repo_path for local existing destinations", () => {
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
    fireEvent.click(screen.getByRole("button", { name: /この保存先をつなぐ/ }));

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
