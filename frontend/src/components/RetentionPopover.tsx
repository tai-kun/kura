import { Popover, PopoverContent, PopoverTitle, PopoverTrigger } from "@ui-sdk/solid/popover";
import { createSignal, onCleanup } from "solid-js";
import type { Language, RetentionConfig } from "../types/kura";

export function RetentionPopover(props: { retention: RetentionConfig; lang: Language }) {
  const isJa = () => props.lang === "ja";
  const ui = (ja: string, en: string) => (isJa() ? ja : en);

  const [open, setOpen] = createSignal(false);
  let openTimer: number | null = null;
  let closeTimer: number | null = null;

  const clearTimers = () => {
    if (openTimer !== null) {
      window.clearTimeout(openTimer);
      openTimer = null;
    }
    if (closeTimer !== null) {
      window.clearTimeout(closeTimer);
      closeTimer = null;
    }
  };

  onCleanup(clearTimers);

  const scheduleOpen = () => {
    clearTimers();
    openTimer = window.setTimeout(() => {
      setOpen(true);
      openTimer = null;
    }, 220);
  };

  const scheduleClose = () => {
    clearTimers();
    closeTimer = window.setTimeout(() => {
      setOpen(false);
      closeTimer = null;
    }, 160);
  };

  const compactLabel = () =>
    `${props.retention.keepLast}/${props.retention.keepDaily}/${props.retention.keepWeekly}/${props.retention.keepMonthly}`;

  return (
    <span>
      <Popover
        open={open()}
        onOpenChange={(next) => {
          clearTimers();
          setOpen(next);
        }}
      >
        <PopoverTrigger
          class="dotted-trigger"
          aria-label={ui(
            `保存期間の詳細を表示 (${compactLabel()})`,
            `Show retention details (${compactLabel()})`,
          )}
          onClick={(e) => {
            e.stopPropagation();
          }}
          onMouseEnter={scheduleOpen}
          onMouseLeave={scheduleClose}
        >
          {compactLabel()}
        </PopoverTrigger>
        <PopoverContent
          class="retention-popover"
          side="bottom"
          align="end"
          sideOffset={6}
          collisionPadding={12}
          onClick={(e) => e.stopPropagation()}
          onMouseEnter={clearTimers}
          onMouseLeave={scheduleClose}
        >
          <PopoverTitle>{ui("世代管理（保存期間）の内訳", "Retention breakdown")}</PopoverTitle>
          <dl class="retention-popover-dl">
            <dt>{ui("直近の履歴", "Latest snapshots")}</dt>
            <dd>{ui(`${props.retention.keepLast} 件`, `${props.retention.keepLast} runs`)}</dd>
            <dt>{ui("日次（毎日）", "Daily")}</dt>
            <dd>{ui(`${props.retention.keepDaily} 日分`, `${props.retention.keepDaily} days`)}</dd>
            <dt>{ui("週次（毎週）", "Weekly")}</dt>
            <dd>
              {ui(`${props.retention.keepWeekly} 週分`, `${props.retention.keepWeekly} weeks`)}
            </dd>
            <dt>{ui("月次（毎月）", "Monthly")}</dt>
            <dd>
              {ui(`${props.retention.keepMonthly} か月分`, `${props.retention.keepMonthly} months`)}
            </dd>
          </dl>
          <p class="field-hint">
            {ui(
              `最低 ${Math.max(1, props.retention.minKeepGuard)} 件の最新履歴は安全ガードで常に保護されます。`,
              `At least ${Math.max(1, props.retention.minKeepGuard)} latest snapshot is always protected.`,
            )}
          </p>
        </PopoverContent>
      </Popover>
    </span>
  );
}
