import { Match, Switch } from "solid-js";
import { AlertTriangleIcon, SpinnerIcon, XCircleIcon } from "./Icons";

export type StatusIndicatorState = "ok" | "running" | "warn" | "err" | "muted";

export interface StatusIndicatorProps {
  state: StatusIndicatorState;
  size?: number;
  label?: string;
  class?: string;
}

const STATE_COLOR: Record<StatusIndicatorState, string> = {
  ok: "var(--indicator-ok)",
  running: "var(--accent)",
  warn: "var(--indicator-warn)",
  err: "var(--err)",
  muted: "var(--text-muted)",
};

function DotSvg(props: { size: number; radius: number }) {
  return (
    <svg
      width={props.size}
      height={props.size}
      viewBox="0 0 16 16"
      fill="currentColor"
      aria-hidden="true"
    >
      <circle cx="8" cy="8" r={props.radius} />
    </svg>
  );
}

function StatusGlyph(props: { state: StatusIndicatorState; size: number }) {
  return (
    <Switch>
      <Match when={props.state === "ok"}>
        <DotSvg size={props.size} radius={4.5} />
      </Match>
      <Match when={props.state === "running"}>
        <SpinnerIcon size={props.size} />
      </Match>
      <Match when={props.state === "warn"}>
        <AlertTriangleIcon size={props.size} />
      </Match>
      <Match when={props.state === "err"}>
        <XCircleIcon size={props.size} />
      </Match>
      <Match when={props.state === "muted"}>
        <DotSvg size={props.size} radius={3.5} />
      </Match>
    </Switch>
  );
}

export function StatusIndicator(props: StatusIndicatorProps) {
  const size = () => props.size ?? 14;
  const hasLabel = () => Boolean(props.label);

  return (
    <span
      class={
        props.class
          ? `status-indicator status-indicator-${props.state} ${props.class}`
          : `status-indicator status-indicator-${props.state}`
      }
      data-status={props.state}
      role={hasLabel() ? "img" : undefined}
      aria-label={hasLabel() ? props.label : undefined}
      aria-hidden={hasLabel() ? undefined : "true"}
      style={{
        display: "inline-flex",
        "align-items": "center",
        "justify-content": "center",
        "flex-shrink": 0,
        color: STATE_COLOR[props.state],
        "line-height": 0,
      }}
    >
      <StatusGlyph state={props.state} size={size()} />
    </span>
  );
}
