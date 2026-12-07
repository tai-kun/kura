import { Button } from "@ui-sdk/react/button";
import { Collapsible, CollapsiblePanel, CollapsibleTrigger } from "@ui-sdk/react/collapsible";
import { Popover, PopoverContent, PopoverTitle, PopoverTrigger } from "@ui-sdk/react/popover";
import { Toast, ToastClose, ToastDescription, ToastRegion, ToastTitle } from "@ui-sdk/react/toast";
import { useCallback, useRef, useState } from "react";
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

function SeverityIcon({ severity }: { severity: NotificationSeverity }) {
  switch (severity) {
    case "success":
      return (
        <span className="notif-icon notif-icon-success" aria-hidden="true">
          <CheckCircleIcon size={16} />
        </span>
      );
    case "warning":
      return (
        <span className="notif-icon notif-icon-warning" aria-hidden="true">
          <AlertTriangleIcon size={16} />
        </span>
      );
    case "error":
      return (
        <span className="notif-icon notif-icon-error" aria-hidden="true">
          <XCircleIcon size={16} />
        </span>
      );
    default:
      return (
        <span className="notif-icon notif-icon-info" aria-hidden="true">
          <InfoCircleIcon size={16} />
        </span>
      );
  }
}

function NotificationDetailCollapsible({ detail, lang }: { detail: string; lang: Language }) {
  const isJa = lang === "ja";
  const [copied, setCopied] = useState(false);
  const copyTimerRef = useRef<number | null>(null);

  const rootRef = useCallback((_node: HTMLDivElement | null) => {
    return () => {
      if (copyTimerRef.current !== null) {
        window.clearTimeout(copyTimerRef.current);
        copyTimerRef.current = null;
      }
    };
  }, []);

  const handleCopy = () => {
    if (!navigator.clipboard?.writeText) {
      return;
    }
    void navigator.clipboard
      .writeText(detail)
      .then(() => {
        setCopied(true);
        if (copyTimerRef.current !== null) {
          window.clearTimeout(copyTimerRef.current);
        }
        copyTimerRef.current = window.setTimeout(() => {
          copyTimerRef.current = null;
          setCopied(false);
        }, 2000);
      })
      .catch(() => undefined);
  };

  return (
    <div ref={rootRef} className="notif-detail-wrap">
      <Collapsible className="notif-detail-collapsible">
        <div className="notif-detail-actions">
          <CollapsibleTrigger className="notif-detail-toggle">
            {(state) =>
              state.open
                ? isJa
                  ? "詳細を隠す"
                  : "Hide details"
                : isJa
                  ? "詳細を表示"
                  : "Show details"
            }
          </CollapsibleTrigger>
          <Button
            type="button"
            className="notif-detail-copy"
            aria-label={isJa ? "詳細をコピー" : "Copy details"}
            onClick={handleCopy}
          >
            {copied ? <CheckIcon size={12} /> : <CopyIcon size={12} />}
            <span>{copied ? (isJa ? "コピー済み" : "Copied") : isJa ? "コピー" : "Copy"}</span>
          </Button>
        </div>
        <CollapsiblePanel className="notif-detail-panel">
          <pre className="notif-detail-pre">{detail}</pre>
        </CollapsiblePanel>
      </Collapsible>
    </div>
  );
}

export function KuraToastRegion({ lang }: { lang: Language }) {
  const isJa = lang === "ja";
  return (
    <ToastRegion
      toaster={kuraToaster}
      side="bottom"
      align="end"
      maxVisible={4}
      className="kura-toast-region"
      aria-label={isJa ? "通知" : "Notifications"}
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
          <Toast className="kura-toast">
            <SeverityIcon severity={severity} />
            <div className="kura-toast-body">
              <ToastTitle className="kura-toast-title" />
              {item.description && <ToastDescription className="kura-toast-desc" />}
            </div>
            <ToastClose className="kura-toast-close" aria-label={isJa ? "閉じる" : "Dismiss"}>
              <XIcon size={14} />
            </ToastClose>
          </Toast>
        );
      }}
    </ToastRegion>
  );
}

export function NotificationCenterButton({
  lang,
  notifications,
}: {
  lang: Language;
  notifications: ReadonlyArray<NotificationItem>;
}) {
  const [open, setOpen] = useState(false);
  const isJa = lang === "ja";
  const unread = notifications.filter((n) => !n.read);
  const unreadCount = unread.length;
  const badgeTone = unread.some((n) => n.severity === "error")
    ? "error"
    : unread.some((n) => n.severity === "warning")
      ? "warning"
      : "info";
  const hasLowSeverity = notifications.some(
    (n) => n.severity === "info" || n.severity === "success",
  );

  const handleOpenChange = (next: boolean) => {
    setOpen(next);
    if (next) {
      kuraToaster.dismiss();
      if (unreadCount > 0) {
        markAllNotificationsRead();
      }
    }
  };

  return (
    <Popover open={open} onOpenChange={handleOpenChange}>
      <PopoverTrigger
        className="notif-trigger"
        data-testid="notification-center-trigger"
        aria-label={
          unreadCount > 0
            ? isJa
              ? `通知（未読 ${unreadCount} 件）`
              : `Notifications (${unreadCount} unread)`
            : isJa
              ? "通知"
              : "Notifications"
        }
      >
        <BellIcon size={14} />
        <span>{isJa ? "通知" : "Notifications"}</span>
        {unreadCount > 0 && (
          <span
            className={`notif-badge notif-badge-${badgeTone}`}
            data-testid="notification-unread-badge"
          >
            {unreadCount > 99 ? "99+" : unreadCount}
          </span>
        )}
      </PopoverTrigger>
      <PopoverContent
        className="notif-popover"
        side="top"
        align="end"
        data-testid="notification-center-popover"
      >
        <div className="row-between notif-popover-head">
          <PopoverTitle className="notif-popover-title">
            {isJa ? "通知" : "Notifications"}
            {notifications.length > 0 && (
              <span className="notif-popover-count">{notifications.length}</span>
            )}
          </PopoverTitle>
          {notifications.length > 0 && (
            <Button type="button" className="notif-clear-btn" onClick={() => clearNotifications()}>
              {isJa ? "すべてクリア" : "Clear all"}
            </Button>
          )}
        </div>

        {notifications.length === 0 ? (
          <div className="notif-empty">
            <BellIcon size={20} />
            <span>{isJa ? "通知はありません" : "No notifications"}</span>
          </div>
        ) : (
          <ul className="notif-list" aria-label={isJa ? "過去の通知" : "Notification history"}>
            {notifications.map((n) => (
              <li key={n.id} className={`notif-item notif-item-${n.severity}`}>
                <SeverityIcon severity={n.severity} />
                <div className="notif-item-body">
                  <div className="notif-item-title">{n.title}</div>
                  {n.description && <div className="notif-item-desc">{n.description}</div>}
                  {n.detail && <NotificationDetailCollapsible detail={n.detail} lang={lang} />}
                  <div className="notif-item-time">{formatDateTime(n.createdAt, lang)}</div>
                </div>
                <Button
                  type="button"
                  className="notif-item-close"
                  aria-label={isJa ? "この通知を削除" : "Remove notification"}
                  onClick={() => dismissNotification(n.id)}
                >
                  <XIcon size={12} />
                </Button>
              </li>
            ))}
          </ul>
        )}

        {hasLowSeverity && (
          <div className="notif-popover-foot">
            {isJa
              ? "完了・情報通知は一定時間で自動消去されます"
              : "Info and success notifications expire automatically."}
          </div>
        )}
      </PopoverContent>
    </Popover>
  );
}
