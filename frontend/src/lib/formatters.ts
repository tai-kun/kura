import type { Language } from "../types/kura";
import { intlLocale, tLang } from "./i18n";

function weekdayLabel(dayKey: string, lang: Language): string {
  switch (dayKey) {
    case "sun":
    case "mon":
    case "tue":
    case "wed":
    case "thu":
    case "fri":
    case "sat": {
      return tLang(lang, `weekday.${dayKey}`);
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

  if (lang === "en") {
    return new Intl.DateTimeFormat("en-US", {
      year: "numeric",
      month: "short",
      day: "numeric",
      hour: "numeric",
      minute: "2-digit",
    }).format(date);
  }

  return new Intl.DateTimeFormat(intlLocale(lang), {
    year: "numeric",
    month: "long",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  }).format(date);
}

export function formatSchedule(raw: string | undefined, lang: Language): string {
  const value = (raw ?? "").trim();

  if (!value || value.toLowerCase() === "manual") {
    return tLang(lang, "schedule.manual");
  }

  const lower = value.toLowerCase();
  if (lower === "hourly" || lower === "daily" || lower === "weekly" || lower === "monthly") {
    return tLang(lang, `schedule.${lower}`);
  }

  const hourlyMinuteMatch = /^\*-\*-\*\s+\*:(\d{2})(?::\d{2})?$/i.exec(value);
  if (hourlyMinuteMatch?.[1]) {
    return tLang(lang, "schedule.hourly_at", { minute: hourlyMinuteMatch[1] });
  }

  const dailyMatch = /^(?:daily\s+|(?:\*-\*-\*\s+))(\d{1,2}:\d{2})(?::\d{2})?$/i.exec(value);
  if (dailyMatch?.[1]) {
    return tLang(lang, "schedule.daily_at", { time: dailyMatch[1] });
  }

  const weeklyMatch =
    /^(?:weekly\s+)?(sun|mon|tue|wed|thu|fri|sat)(?:\s+\*-\*-\*)?\s+(\d{1,2}:\d{2})(?::\d{2})?$/i.exec(
      value,
    );
  if (weeklyMatch?.[1] && weeklyMatch[2]) {
    const dayKey = weeklyMatch[1].toLowerCase();
    const time = weeklyMatch[2];
    const dayLabel = weekdayLabel(dayKey, lang);
    return tLang(lang, "schedule.weekly_at", { day: dayLabel, time });
  }

  const monthlyMatch = /^\*-\*-(\d{2})\s+(\d{1,2}:\d{2})(?::\d{2})?$/i.exec(value);
  if (monthlyMatch?.[1] && monthlyMatch[2]) {
    const dayNum = Number.parseInt(monthlyMatch[1], 10);
    const time = monthlyMatch[2];
    return tLang(lang, "schedule.monthly_at", { day: dayNum, time });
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
