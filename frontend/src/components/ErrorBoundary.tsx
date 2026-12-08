import type { JSX } from "@solidjs/web";
import { Button } from "@ui-sdk/solid/button";
import { Errored } from "solid-js";
import { getKuraSnapshot } from "../state/kuraStore";

interface ErrorBoundaryProps {
  children: JSX.Element;
  onReset?: () => void;
}

function isJapanese(): boolean {
  return getKuraSnapshot().lang === "ja";
}

function ui(ja: string, en: string): string {
  return isJapanese() ? ja : en;
}

export function ErrorBoundary(props: ErrorBoundaryProps) {
  return (
    <Errored
      fallback={(error, reset) => {
        const message = () => {
          const err = error();
          return err instanceof Error ? err.message : String(err);
        };
        const handleReload = () => {
          reset();
          props.onReset?.();
          if (!props.onReset && typeof window !== "undefined") {
            window.location.reload();
          }
        };
        return (
          <div class="app-shell error-boundary" role="alert">
            <div class="card stack error-boundary-card">
              <h2 style={{ margin: 0 }}>
                {ui("画面の表示中に問題が発生しました", "Something went wrong")}
              </h2>
              <p class="field-hint" style={{ margin: 0 }}>
                {ui(
                  "バックアップデータ自体は安全に保護されています。再読み込みしても解決しない場合は、以下のコマンドで Kura を使わずに復元できます。",
                  "Your backup data remains safe. If reloading does not resolve the issue, you can restore directly without Kura using the commands below.",
                )}
              </p>
              <div class="pre-box">{message()}</div>
              <div class="stack">
                <strong>
                  {ui("オフライン緊急復元ガイド", "Offline Emergency Recovery Guide")}
                </strong>
                <div class="pre-box">
                  {`restic -r <repo_path> snapshots\nrestic -r <repo_path> restore latest --target ~/kura-emergency-restore`}
                </div>
              </div>
              <div class="row">
                <Button data-variant="solid" onClick={handleReload}>
                  {ui("再読み込み", "Reload")}
                </Button>
              </div>
            </div>
          </div>
        );
      }}
    >
      {props.children}
    </Errored>
  );
}
