import type { JSX } from "@solidjs/web";
import { Button } from "@ui-sdk/solid/button";
import { Errored } from "solid-js";
import { tLang } from "../lib/i18n";
import { getKuraSnapshot } from "../state/kuraStore";

interface ErrorBoundaryProps {
  children: JSX.Element;
  onReset?: () => void;
}

function t(key: string): string {
  return tLang(getKuraSnapshot().lang, key);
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
              <h2 style={{ margin: 0 }}>{t("error_boundary.title")}</h2>
              <p class="field-hint" style={{ margin: 0 }}>
                {t("error_boundary.body")}
              </p>
              <div class="pre-box">{message()}</div>
              <div class="stack">
                <strong>{t("error_boundary.guide_title")}</strong>
                <div class="pre-box">
                  {`restic -r <repo_path> snapshots\nrestic -r <repo_path> restore latest --target ~/kura-emergency-restore`}
                </div>
              </div>
              <div class="row">
                <Button data-variant="solid" onClick={handleReload}>
                  {t("error_boundary.reload")}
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
