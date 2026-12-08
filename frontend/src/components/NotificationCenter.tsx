import { Button } from "@ui-sdk/solid/button";
import { Collapsible, CollapsiblePanel, CollapsibleTrigger } from "@ui-sdk/solid/collapsible";
import { Popover, PopoverContent, PopoverTitle, PopoverTrigger } from "@ui-sdk/solid/popover";
import { Toast, ToastClose, ToastDescription, ToastRegion, ToastTitle } from "@ui-sdk/solid/toast";
import { For, Match, Show, Switch, createMemo, createSignal, onCleanup } from "solid-js";
import { formatDateTime } from "../lib/formatters";
import {
  clearNotifications,
  dismissNotification,
  kuraToaster,
  markAllNotificationsRead,
} from "../state/kuraStore";
import type { Language, NotificationItem, NotificationSeverity } from "../types/kura";
import {
  AlertTriangleIcon,
  BellIcon,
  CheckCircleIcon,
  CheckIcon,
  CopyIcon,
  InfoCircleIcon,
  XCircleIcon,
  XIcon,
} from "./Icons";

function SeverityIcon(props: { severity: NotificationSeverity }) {
  return (
    <Switch
      fallback={
        <span class="notif-icon notif-icon-info" aria-hidden="true">
          <InfoCircleIcon size={16} />
        </span>
      }
    >
      <Match when={props.severity === "success"}>
        <span class="notif-icon notif-icon-success" aria-hidden="true">
          <CheckCircleIcon size={16} />
        </span>
      </Match>
      <Match when={props.severity === "warning"}>
        <span class="notif-icon notif-icon-warning" aria-hidden="true">
          <AlertTriangleIcon size={16} />
        </span>
      </Match>
      <Match when={props.severity === "error"}>
        <span class="notif-icon notif-icon-error" aria-hidden="true">
          <XCircleIcon size={16} />
        </span>
      </Match>
    </Switch>
  );
}

function NotificationDetailCollapsible(props: { detail: string; lang: Language }) {
  const isJa = () => props.lang === "ja";
  const [copied, setCopied] = createSignal(false);
  let copyTimer: number | null = null;

  onCleanup(() => {
    if (copyTimer !== null) {
      window.clearTimeout(copyTimer);
      copyTimer = null;
    }
  });

  const handleCopy = () => {
    if (!navigator.clipboard?.writeText) {
      return;
    }
    void navigator.clipboard
      .writeText(props.detail)
      .then(() => {
        setCopied(true);
        if (copyTimer !== null) {
          window.clearTimeout(copyTimer);
        }
        copyTimer = window.setTimeout(() => {
          copyTimer = null;
          setCopied(false);
        }, 2000);
      })
      .catch(() => undefined);
  };

  return (
    <div class="notif-detail-wrap">
      <Collapsible class="notif-detail-collapsible">
        <div class="notif-detail-actions">
          <CollapsibleTrigger class="notif-detail-toggle">
            {(state) =>
              state.open
                ? isJa()
                  ? "詳細を隠す"
                  : "Hide details"
                : isJa()
                  ? "詳細を表示"
                  : "Show details"
            }
          </CollapsibleTrigger>
          <Button
            type="button"
            class="notif-detail-copy"
            aria-label={isJa() ? "詳細をコピー" : "Copy details"}
            onClick={handleCopy}
          >
            <Show when={copied()} fallback={<CopyIcon size={12} />}>
              <CheckIcon size={12} />
            </Show>
            <span>
              {copied() ? (isJa() ? "コピー済み" : "Copied") : isJa() ? "コピー" : "Copy"}
            </span>
          </Button>
        </div>
        <CollapsiblePanel class="notif-detail-panel">
          <pre class="notif-detail-pre">{props.detail}</pre>
        </CollapsiblePanel>
      </Collapsible>
    </div>
  );
}

export function KuraToastRegion(props: { lang: Language }) {
  const isJa = () => props.lang === "ja";
  return (
    <ToastRegion
      toaster={kuraToaster}
      side="bottom"
      align="end"
      maxVisible={4}
      class="kura-toast-region"
      aria-label={isJa() ? "通知" : "Notifications"}
    >
      {(item) => {
        const severity: NotificationSeverity =
          item.type === "success" ||
          item.type === "warning" ||
          item.type === "error" ||
          item.type === "info"
            ? item.type
            : "info";
        return (
          <Toast class="kura-toast">
            <SeverityIcon severity={severity} />
            <div class="kura-toast-body">
              <ToastTitle class="kura-toast-title" />
              <Show when={item.description}>
                <ToastDescription class="kura-toast-desc" />
              </Show>
            </div>
            <ToastClose class="kura-toast-close" aria-label={isJa() ? "閉じる" : "Dismiss"}>
              <XIcon size={14} />
            </ToastClose>
          </Toast>
        );
      }}
    </ToastRegion>
  );
}

export function NotificationCenterButton(props: {
  lang: Language;
  notifications: ReadonlyArray<NotificationItem>;
}) {
  const [open, setOpen] = createSignal(false);
  const isJa = () => props.lang === "ja";
  const unread = createMemo(() => props.notifications.filter((n) => !n.read));
  const unreadCount = () => unread().length;
  const badgeTone = createMemo(() =>
    unread().some((n) => n.severity === "error")
      ? "error"
      : unread().some((n) => n.severity === "warning")
        ? "warning"
        : "info",
  );
  const hasLowSeverity = createMemo(() =>
    props.notifications.some((n) => n.severity === "info" || n.severity === "success"),
  );

  const handleOpenChange = (next: boolean) => {
    setOpen(next);
    if (next) {
      kuraToaster.dismiss();
      if (unreadCount() > 0) {
        markAllNotificationsRead();
      }
    }
  };

  return (
    <Popover open={open()} onOpenChange={handleOpenChange}>
      <PopoverTrigger
        class="notif-trigger"
        data-testid="notification-center-trigger"
        aria-label={
          unreadCount() > 0
            ? isJa()
              ? `通知（未読 ${unreadCount()} 件）`
              : `Notifications (${unreadCount()} unread)`
            : isJa()
              ? "通知"
              : "Notifications"
        }
      >
        <BellIcon size={14} />
        <span>{isJa() ? "通知" : "Notifications"}</span>
        <Show when={unreadCount() > 0}>
          <span
            class={`notif-badge notif-badge-${badgeTone()}`}
            data-testid="notification-unread-badge"
          >
            {unreadCount() > 99 ? "99+" : unreadCount()}
          </span>
        </Show>
      </PopoverTrigger>
      <PopoverContent
        class="notif-popover"
        side="top"
        align="end"
        data-testid="notification-center-popover"
      >
        <div class="row-between notif-popover-head">
          <PopoverTitle class="notif-popover-title">
            {isJa() ? "通知" : "Notifications"}
            <Show when={props.notifications.length > 0}>
              <span class="notif-popover-count">{props.notifications.length}</span>
            </Show>
          </PopoverTitle>
          <Show when={props.notifications.length > 0}>
            <Button type="button" class="notif-clear-btn" onClick={() => clearNotifications()}>
              {isJa() ? "すべてクリア" : "Clear all"}
            </Button>
          </Show>
        </div>

        <Show
          when={props.notifications.length > 0}
          fallback={
            <div class="notif-empty">
              <BellIcon size={20} />
              <span>{isJa() ? "通知はありません" : "No notifications"}</span>
            </div>
          }
        >
          <ul class="notif-list" aria-label={isJa() ? "過去の通知" : "Notification history"}>
            <For each={props.notifications}>
              {(n) => (
                <li class={`notif-item notif-item-${n.severity}`}>
                  <SeverityIcon severity={n.severity} />
                  <div class="notif-item-body">
                    <div class="notif-item-title">{n.title}</div>
                    <Show when={n.description}>
                      {(desc) => <div class="notif-item-desc">{desc()}</div>}
                    </Show>
                    <Show when={n.detail}>
                      {(detail) => (
                        <NotificationDetailCollapsible detail={detail()} lang={props.lang} />
                      )}
                    </Show>
                    <div class="notif-item-time">{formatDateTime(n.createdAt, props.lang)}</div>
                  </div>
                  <Button
                    type="button"
                    class="notif-item-close"
                    aria-label={isJa() ? "この通知を削除" : "Remove notification"}
                    onClick={() => dismissNotification(n.id)}
                  >
                    <XIcon size={12} />
                  </Button>
                </li>
              )}
            </For>
          </ul>
        </Show>

        <Show when={hasLowSeverity()}>
          <div class="notif-popover-foot">
            {isJa()
              ? "完了・情報通知は一定時間で自動消去されます"
              : "Info and success notifications expire automatically."}
          </div>
        </Show>
      </PopoverContent>
    </Popover>
  );
}
