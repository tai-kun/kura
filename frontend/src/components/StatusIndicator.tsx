import { AlertTriangleIcon, SpinnerIcon, XCircleIcon } from "./Icons";

export type StatusIndicatorState = "ok" | "running" | "warn" | "err" | "muted";

export interface StatusIndicatorProps {
  state: StatusIndicatorState;
  size?: number;
  label?: string;
  className?: string;
}

const STATE_COLOR: Record<StatusIndicatorState, string> = {
  ok: "var(--indicator-ok)",
  running: "var(--accent)",
  warn: "var(--indicator-warn)",
  err: "var(--err)",
  muted: "var(--text-muted)",
};

function DotSvg({ size, radius }: { size: number; radius: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 16 16" fill="currentColor" aria-hidden="true">
      <circle cx="8" cy="8" r={radius} />
    </svg>
  );
}

function StatusGlyph({ state, size }: { state: StatusIndicatorState; size: number }) {
  switch (state) {
    case "ok": {
      return <DotSvg size={size} radius={4.5} />;
    }
    case "running": {
      return <SpinnerIcon size={size} />;
    }
    case "warn": {
      return <AlertTriangleIcon size={size} />;
    }
    case "err": {
      return <XCircleIcon size={size} />;
    }
    case "muted": {
      return <DotSvg size={size} radius={3.5} />;
    }
  }
}

export function StatusIndicator({ state, size = 14, label, className }: StatusIndicatorProps) {
  const mergedClassName = className
    ? `status-indicator status-indicator-${state} ${className}`
    : `status-indicator status-indicator-${state}`;
  const hasLabel = Boolean(label);

  return (
    <span
      className={mergedClassName}
      data-status={state}
      role={hasLabel ? "img" : undefined}
      aria-label={hasLabel ? label : undefined}
      aria-hidden={hasLabel ? undefined : true}
      style={{
        display: "inline-flex",
        alignItems: "center",
        justifyContent: "center",
        flexShrink: 0,
        color: STATE_COLOR[state],
        lineHeight: 0,
      }}
    >
      <StatusGlyph state={state} size={size} />
    </span>
  );
}
