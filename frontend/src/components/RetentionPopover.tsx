import { useRef, useState } from "react";
import { Popover, PopoverContent, PopoverTitle, PopoverTrigger } from "@ui-sdk/react/popover";
import type { Language, RetentionConfig } from "../types/kura";

export function RetentionPopover(props: { retention: RetentionConfig; lang: Language }) {
  const { retention, lang } = props;
  const isJa = lang === "ja";
  const ui = (ja: string, en: string) => (isJa ? ja : en);

  const [open, setOpen] = useState(false);
  const openTimerRef = useRef<number | null>(null);
  const closeTimerRef = useRef<number | null>(null);

  const clearTimers = () => {
    if (openTimerRef.current !== null) {
      window.clearTimeout(openTimerRef.current);
      openTimerRef.current = null;
    }
    if (closeTimerRef.current !== null) {
      window.clearTimeout(closeTimerRef.current);
      closeTimerRef.current = null;
    }
  };

  const cleanupRef = () => () => {
    clearTimers();
  };

  const scheduleOpen = () => {
    clearTimers();
    openTimerRef.current = window.setTimeout(() => {
      setOpen(true);
      openTimerRef.current = null;
    }, 220);
  };

  const scheduleClose = () => {
    clearTimers();
    closeTimerRef.current = window.setTimeout(() => {
      setOpen(false);
      closeTimerRef.current = null;
    }, 160);
  };

  const compactLabel = `${retention.keepLast}/${retention.keepDaily}/${retention.keepWeekly}/${retention.keepMonthly}`;

  return (
    <span ref={cleanupRef}>
      <Popover
        open={open}
        onOpenChange={(next) => {
          clearTimers();
          setOpen(next);
        }}
      >
        <PopoverTrigger
          className="dotted-trigger"
          aria-label={ui(
            `保存期間の詳細を表示 (${compactLabel})`,
            `Show retention details (${compactLabel})`,
          )}
          onClick={(e) => {
            e.stopPropagation();
          }}
          onMouseEnter={scheduleOpen}
          onMouseLeave={scheduleClose}
        >
          {compactLabel}
        </PopoverTrigger>
        <PopoverContent
          className="retention-popover"
          side="bottom"
          align="end"
          sideOffset={6}
          collisionPadding={12}
          onClick={(e) => e.stopPropagation()}
          onMouseEnter={clearTimers}
          onMouseLeave={scheduleClose}
        >
          <PopoverTitle>{ui("世代管理（保存期間）の内訳", "Retention breakdown")}</PopoverTitle>
          <dl className="retention-popover-dl">
            <dt>{ui("直近の履歴", "Latest snapshots")}</dt>
            <dd>{ui(`${retention.keepLast} 件`, `${retention.keepLast} runs`)}</dd>
            <dt>{ui("日次（毎日）", "Daily")}</dt>
            <dd>{ui(`${retention.keepDaily} 日分`, `${retention.keepDaily} days`)}</dd>
            <dt>{ui("週次（毎週）", "Weekly")}</dt>
            <dd>{ui(`${retention.keepWeekly} 週分`, `${retention.keepWeekly} weeks`)}</dd>
            <dt>{ui("月次（毎月）", "Monthly")}</dt>
            <dd>{ui(`${retention.keepMonthly} か月分`, `${retention.keepMonthly} months`)}</dd>
          </dl>
          <p className="field-hint" style={{ marginTop: 8 }}>
            {ui(
              `最低 ${Math.max(1, retention.minKeepGuard)} 件の最新履歴は安全ガードで常に保護されます。`,
              `At least ${Math.max(1, retention.minKeepGuard)} latest snapshot is always protected.`,
            )}
          </p>
        </PopoverContent>
      </Popover>
    </span>
  );
}
