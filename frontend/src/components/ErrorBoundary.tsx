import { Component } from "react";
import type { ErrorInfo, ReactNode } from "react";
import { Button } from "@ui-sdk/react/button";
import { getKuraSnapshot } from "../state/kuraStore";

interface ErrorBoundaryProps {
  children: ReactNode;
  onReset?: () => void;
}

interface ErrorBoundaryState {
  error: Error | null;
}

export class ErrorBoundary extends Component<ErrorBoundaryProps, ErrorBoundaryState> {
  state: ErrorBoundaryState = { error: null };

  static getDerivedStateFromError(error: Error): ErrorBoundaryState {
    return { error };
  }

  componentDidCatch(_error: Error, _info: ErrorInfo): void {
    return;
  }

  private handleReload = () => {
    this.setState({ error: null });
    this.props.onReset?.();
    if (!this.props.onReset && typeof window !== "undefined") {
      window.location.reload();
    }
  };

  render() {
    if (!this.state.error) {
      return this.props.children;
    }
    const isJa = getKuraSnapshot().lang === "ja";
    const ui = (ja: string, en: string) => (isJa ? ja : en);
    return (
      <div className="app-shell error-boundary" role="alert">
        <div className="card stack error-boundary-card">
          <h2 style={{ margin: 0 }}>
            {ui("画面の表示中に問題が発生しました", "Something went wrong")}
          </h2>
          <p className="field-hint" style={{ margin: 0 }}>
            {ui(
              "バックアップデータ自体は安全に保護されています。再読み込みしても解決しない場合は、以下のコマンドで Kura を使わずに復元できます。",
              "Your backup data remains safe. If reloading does not resolve the issue, you can restore directly without Kura using the commands below.",
            )}
          </p>
          <div className="pre-box">{this.state.error.message}</div>
          <div className="stack">
            <strong>{ui("オフライン緊急復元ガイド", "Offline Emergency Recovery Guide")}</strong>
            <div className="pre-box">
              {`restic -r <repo_path> snapshots\nrestic -r <repo_path> restore latest --target ~/kura-emergency-restore`}
            </div>
          </div>
          <div className="row">
            <Button data-variant="solid" onClick={this.handleReload}>
              {ui("再読み込み", "Reload")}
            </Button>
          </div>
        </div>
      </div>
    );
  }
}
