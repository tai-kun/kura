import { Popover, PopoverContent, PopoverTitle, PopoverTrigger } from "@ui-sdk/solid/popover";
import { createSignal, onCleanup } from "solid-js";
import { tLang } from "../lib/i18n";
import type { Language, RetentionConfig } from "../types/kura";

export function RetentionPopover(props: { retention: RetentionConfig; lang: Language }) {
  const t = (key: string, params?: Record<string, string | number>) =>
    tLang(props.lang, key, params);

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
          aria-label={t("retention.popover.aria", { summary: compactLabel() })}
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
          <PopoverTitle>{t("retention.popover.title")}</PopoverTitle>
          <dl class="retention-popover-dl">
            <dt>{t("retention.latest")}</dt>
            <dd>{t("retention.popover.runs_val", { count: props.retention.keepLast })}</dd>
            <dt>{t("retention.daily")}</dt>
            <dd>{t("retention.popover.days_val", { count: props.retention.keepDaily })}</dd>
            <dt>{t("retention.weekly")}</dt>
            <dd>{t("retention.popover.weeks_val", { count: props.retention.keepWeekly })}</dd>
            <dt>{t("retention.monthly")}</dt>
            <dd>{t("retention.popover.months_val", { count: props.retention.keepMonthly })}</dd>
          </dl>
          <p class="field-hint">
            {t("retention.popover.guard", { count: Math.max(1, props.retention.minKeepGuard) })}
          </p>
        </PopoverContent>
      </Popover>
    </span>
  );
}
