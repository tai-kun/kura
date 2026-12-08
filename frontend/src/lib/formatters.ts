import type { Language } from "../types/kura";

function weekdayLabel(dayKey: string, isJa: boolean): string {
  switch (dayKey) {
    case "sun": {
      return isJa ? "日曜" : "Sun";
    }
    case "mon": {
      return isJa ? "月曜" : "Mon";
    }
    case "tue": {
      return isJa ? "火曜" : "Tue";
    }
    case "wed": {
      return isJa ? "水曜" : "Wed";
    }
    case "thu": {
      return isJa ? "木曜" : "Thu";
    }
    case "fri": {
      return isJa ? "金曜" : "Fri";
    }
    case "sat": {
      return isJa ? "土曜" : "Sat";
    }
    default: {
      return dayKey;
    }
  }
}

export function formatDateTime(iso: string | undefined, lang: Language): string {
  if (!iso) {
    return "—";
  }
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) {
    return iso;
  }

  if (lang === "ja") {
    return new Intl.DateTimeFormat("ja-JP", {
      year: "numeric",
      month: "long",
      day: "numeric",
      hour: "2-digit",
      minute: "2-digit",
      hour12: false,
    }).format(date);
  }

  return new Intl.DateTimeFormat("en-US", {
    year: "numeric",
    month: "short",
    day: "numeric",
    hour: "numeric",
    minute: "2-digit",
  }).format(date);
}

export function formatSchedule(raw: string | undefined, lang: Language): string {
  const value = (raw ?? "").trim();
  const isJa = lang === "ja";

  if (!value || value.toLowerCase() === "manual") {
    return isJa ? "手動のみ" : "Manual only";
  }

  const lower = value.toLowerCase();
  if (lower === "hourly") {
    return isJa ? "毎時" : "Hourly";
  }
  if (lower === "daily") {
    return isJa ? "日次" : "Daily";
  }
  if (lower === "weekly") {
    return isJa ? "週次" : "Weekly";
  }
  if (lower === "monthly") {
    return isJa ? "月次" : "Monthly";
  }

  const hourlyMinuteMatch = /^\*-\*-\*\s+\*:(\d{2})(?::\d{2})?$/i.exec(value);
  if (hourlyMinuteMatch?.[1]) {
    const minute = hourlyMinuteMatch[1];
    return isJa ? `毎時（${minute}分）` : `Hourly (:${minute})`;
  }

  const dailyMatch = /^(?:daily\s+|(?:\*-\*-\*\s+))(\d{1,2}:\d{2})(?::\d{2})?$/i.exec(value);
  if (dailyMatch?.[1]) {
    const time = dailyMatch[1];
    return isJa ? `日次（${time}）` : `Daily (${time})`;
  }

  const weeklyMatch =
    /^(?:weekly\s+)?(sun|mon|tue|wed|thu|fri|sat)(?:\s+\*-\*-\*)?\s+(\d{1,2}:\d{2})(?::\d{2})?$/i.exec(
      value,
    );
  if (weeklyMatch?.[1] && weeklyMatch[2]) {
    const dayKey = weeklyMatch[1].toLowerCase();
    const time = weeklyMatch[2];
    const dayLabel = weekdayLabel(dayKey, isJa);
    return isJa ? `週次（${dayLabel} ${time}）` : `Weekly (${dayLabel} ${time})`;
  }

  const monthlyMatch = /^\*-\*-(\d{2})\s+(\d{1,2}:\d{2})(?::\d{2})?$/i.exec(value);
  if (monthlyMatch?.[1] && monthlyMatch[2]) {
    const dayNum = Number.parseInt(monthlyMatch[1], 10);
    const time = monthlyMatch[2];
    return isJa ? `月次（${dayNum}日 ${time}）` : `Monthly (Day ${dayNum}, ${time})`;
  }

  return value;
}

export interface MiddleEllipsisPath {
  start: string;
  end: string;
}

/**
 * Splits a file/folder path into start and end parts so CSS flexbox truncates
 * the middle with an ellipsis while keeping both prefix and trailing filename visible.
 */
export function splitPathForMiddleEllipsis(path: string): MiddleEllipsisPath {
  if (path.length <= 12) {
    return { start: path, end: "" };
  }
  const normalized = path.replaceAll("\\", "/");
  const lastSlash = normalized.lastIndexOf("/");
  if (lastSlash >= 4 && lastSlash < path.length - 1) {
    const tailLen = path.length - lastSlash;
    if (tailLen <= 32) {
      return {
        start: path.slice(0, lastSlash),
        end: path.slice(lastSlash),
      };
    }
  }
  const tailLen = Math.min(18, Math.max(6, Math.floor(path.length * 0.4)));
  const splitAt = path.length - tailLen;
  return {
    start: path.slice(0, splitAt),
    end: path.slice(splitAt),
  };
}
