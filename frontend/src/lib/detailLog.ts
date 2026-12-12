export type LogLevel = "debug" | "info" | "warn" | "error" | "plain";

export interface ParsedLogEntry {
  index: number;
  lineNumber: number;
  raw: string;
  isJson: boolean;
  time?: string;
  level: LogLevel;
  source?: string;
  msg: string;
  extraFields: ReadonlyArray<readonly [string, string]>;
}

export interface ParsedDetailLog {
  entries: ReadonlyArray<ParsedLogEntry>;
  maxLineLength: number;
}

const TIME_KEYS = ["time", "ts", "timestamp"] as const;
const LEVEL_KEYS = ["level", "lvl", "severity"] as const;
const SOURCE_KEYS = ["source", "component", "logger", "engine"] as const;
const MSG_KEYS = ["msg", "message", "error"] as const;
const PRIORITY_EXTRA_KEYS = ["event", "stream", "error_code", "item"] as const;
const MAX_ERROR_SUMMARY_LENGTH = 500;

const TIME_HMS_FORMATTER = new Intl.DateTimeFormat(undefined, {
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
  hourCycle: "h23",
});

const TIME_HMS_MS_FORMATTER = new Intl.DateTimeFormat(undefined, {
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
  fractionalSecondDigits: 3,
  hourCycle: "h23",
});

type JsonPrimitive = string | number | boolean | null;
type JsonValue = JsonPrimitive | JsonObject | ReadonlyArray<JsonValue>;
interface JsonObject {
  [key: string]: JsonValue | undefined;
}

function isPlainRecord(value: unknown): value is JsonObject {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function estimateDisplayWidth(text: string): number {
  let width = 0;
  for (let i = 0; i < text.length; i += 1) {
    width += text.charCodeAt(i) > 0x7f ? 2 : 1;
  }
  return width;
}

function truncateSummary(text: string): string {
  if (text.length <= MAX_ERROR_SUMMARY_LENGTH) {
    return text;
  }
  return `${text.slice(0, MAX_ERROR_SUMMARY_LENGTH - 1)}…`;
}

/** Formats an arbitrary log field value safely into a display string. */
export function formatFieldValue(value: unknown): string {
  if (typeof value === "string") {
    return value;
  }
  if (typeof value === "number" || typeof value === "boolean") {
    return String(value);
  }
  if (value === null) {
    return "null";
  }
  try {
    return JSON.stringify(value) ?? "[unserializable]";
  } catch {
    return "[unserializable]";
  }
}

function pickStringField(
  obj: JsonObject,
  keys: ReadonlyArray<string>,
  consumed?: Set<string>,
): string | undefined {
  for (const key of keys) {
    if (!Object.hasOwn(obj, key)) {
      continue;
    }
    const value = obj[key];
    if (value === undefined || value === null) {
      continue;
    }
    if (typeof value === "string") {
      const trimmed = value.trim();
      if (trimmed.length > 0) {
        consumed?.add(key);
        return value;
      }
      continue;
    }
    if (typeof value === "number" || typeof value === "boolean") {
      consumed?.add(key);
      return String(value);
    }
    if (isPlainRecord(value) || Array.isArray(value)) {
      consumed?.add(key);
      return formatFieldValue(value);
    }
  }
  return undefined;
}

function normalizeLevel(rawLevel: string | undefined, messageType: unknown): LogLevel {
  if (rawLevel) {
    switch (rawLevel.trim().toLowerCase()) {
      case "debug":
      case "trace": {
        return "debug";
      }
      case "info":
      case "information":
      case "notice": {
        return "info";
      }
      case "warn":
      case "warning": {
        return "warn";
      }
      case "error":
      case "err":
      case "fatal":
      case "crit":
      case "critical":
      case "alert":
      case "emerg":
      case "emergency":
      case "panic": {
        return "error";
      }
      default: {
        break;
      }
    }
  }
  if (typeof messageType === "string" && messageType.trim().toLowerCase() === "error") {
    return "error";
  }
  return rawLevel ? "plain" : "info";
}

const MAX_UNWRAP_DEPTH = 4;

const STRUCTURED_LOG_HINT_KEYS = [
  ...TIME_KEYS,
  ...LEVEL_KEYS,
  ...SOURCE_KEYS,
  ...MSG_KEYS,
  "message_type",
  "event",
] as const;

function isStructuredLogRecord(obj: JsonObject): boolean {
  for (const key of STRUCTURED_LOG_HINT_KEYS) {
    if (!Object.hasOwn(obj, key)) {
      continue;
    }
    const val = obj[key];
    if (typeof val === "string" && val.trim().length > 0) {
      return true;
    }
    if (key === "error" && isPlainRecord(val) && Object.keys(val).length > 0) {
      return true;
    }
  }
  return false;
}

function tryParseStructuredJsonObject(raw: string): JsonObject | null {
  const trimmed = raw.trim();
  if (!trimmed.startsWith("{") || !trimmed.endsWith("}")) {
    return null;
  }
  let parsed: unknown;
  try {
    parsed = JSON.parse(trimmed);
  } catch {
    return null;
  }
  if (!isPlainRecord(parsed) || !isStructuredLogRecord(parsed)) {
    return null;
  }
  return parsed;
}

function parseJsonObject(
  parsed: JsonObject,
  raw: string,
  index: number,
  depth: number,
): ParsedLogEntry {
  const lineNumber = index + 1;
  const trimmed = raw.trim();
  const consumed = new Set<string>();
  const time = pickStringField(parsed, TIME_KEYS, consumed);
  const rawLevel = pickStringField(parsed, LEVEL_KEYS, consumed);
  const level = normalizeLevel(rawLevel, parsed.message_type);

  let source = pickStringField(parsed, SOURCE_KEYS, consumed);
  if (!source && typeof parsed.message_type === "string" && parsed.message_type.trim().length > 0) {
    source = parsed.message_type.trim();
    consumed.add("message_type");
  }

  let msgFromString = false;
  for (const key of MSG_KEYS) {
    if (!Object.hasOwn(parsed, key)) {
      continue;
    }
    const val = parsed[key];
    if (val === undefined || val === null) {
      continue;
    }
    if (typeof val === "string") {
      if (val.trim().length > 0) {
        msgFromString = true;
        break;
      }
      continue;
    }
    break;
  }
  let msg = pickStringField(parsed, MSG_KEYS, consumed);
  if (!msg) {
    if (typeof parsed.event === "string" && parsed.event.trim().length > 0) {
      msg = parsed.event;
    } else {
      msg = trimmed;
    }
  }

  const extraFields: Array<readonly [string, string]> = [];
  const addedExtraKeys = new Set<string>();

  const pushExtra = (key: string, value: unknown) => {
    if (value === undefined) {
      return;
    }
    const formatted = formatFieldValue(value);
    extraFields.push([key, formatted]);
    addedExtraKeys.add(key);
  };

  for (const key of PRIORITY_EXTRA_KEYS) {
    if (Object.hasOwn(parsed, key) && !consumed.has(key)) {
      consumed.add(key);
      pushExtra(key, parsed[key]);
    }
  }

  if (Object.hasOwn(parsed, "attrs") && !consumed.has("attrs")) {
    consumed.add("attrs");
    const attrs = parsed.attrs;
    if (isPlainRecord(attrs)) {
      for (const [k, v] of Object.entries(attrs)) {
        const collidesWithTopLevel = Object.hasOwn(parsed, k) && !consumed.has(k);
        const displayKey = addedExtraKeys.has(k) || collidesWithTopLevel ? `attrs.${k}` : k;
        pushExtra(displayKey, v);
      }
    } else if (attrs !== undefined && attrs !== null) {
      pushExtra("attrs", attrs);
    }
  }

  for (const [key, value] of Object.entries(parsed)) {
    if (consumed.has(key)) {
      continue;
    }
    pushExtra(key, value);
  }

  if (depth < MAX_UNWRAP_DEPTH && msgFromString) {
    const innerObj = tryParseStructuredJsonObject(msg);
    if (innerObj) {
      const innerHasExplicitLevel =
        pickStringField(innerObj, LEVEL_KEYS) !== undefined ||
        (typeof innerObj.message_type === "string" &&
          innerObj.message_type.trim().toLowerCase() === "error");
      const inner = parseJsonObject(innerObj, raw, index, depth + 1);
      const mergedExtras: Array<readonly [string, string]> = [...inner.extraFields];
      const innerKeys = new Set(inner.extraFields.map(([k]) => k));
      for (const [k, v] of extraFields) {
        if (k === "event" && v === "raw_line") {
          continue;
        }
        if (!innerKeys.has(k)) {
          mergedExtras.push([k, v]);
        }
      }
      const resolvedSource =
        inner.source && inner.source.toLowerCase() !== "legacy"
          ? inner.source
          : (source ?? inner.source);
      const resolvedLevel = innerHasExplicitLevel && inner.level !== "plain" ? inner.level : level;
      return {
        index,
        lineNumber,
        raw,
        isJson: true,
        time: inner.time ?? time,
        level: resolvedLevel,
        source: resolvedSource,
        msg: inner.msg,
        extraFields: mergedExtras,
      };
    }
  }

  return {
    index,
    lineNumber,
    raw,
    isJson: true,
    time,
    level,
    source,
    msg,
    extraFields,
  };
}

function parseJsonLine(raw: string, index: number): ParsedLogEntry {
  const lineNumber = index + 1;
  const trimmed = raw.trim();
  if (!trimmed.startsWith("{")) {
    return {
      index,
      lineNumber,
      raw,
      isJson: false,
      level: "plain",
      msg: raw,
      extraFields: [],
    };
  }

  let parsed: unknown;
  try {
    parsed = JSON.parse(trimmed);
  } catch {
    return {
      index,
      lineNumber,
      raw,
      isJson: false,
      level: "plain",
      msg: raw,
      extraFields: [],
    };
  }

  if (!isPlainRecord(parsed)) {
    return {
      index,
      lineNumber,
      raw,
      isJson: false,
      level: "plain",
      msg: raw,
      extraFields: [],
    };
  }

  return parseJsonObject(parsed, raw, index, 0);
}

/** Parses a JSONL or legacy plain-text detail log into structured entries. */
export function parseDetailLog(raw: string): ParsedDetailLog {
  const normalized = raw.replace(/(?:\r?\n)+$/, "");
  if (normalized.length === 0) {
    return { entries: [], maxLineLength: 0 };
  }
  const lines = normalized.split(/\r?\n/);
  const entries: Array<ParsedLogEntry> = [];
  let maxLineLength = 0;

  for (let i = 0; i < lines.length; i += 1) {
    const line = lines[i] ?? "";
    const lineWidth = estimateDisplayWidth(line);
    if (lineWidth > maxLineLength) {
      maxLineLength = lineWidth;
    }
    entries.push(parseJsonLine(line, i));
  }

  return { entries, maxLineLength };
}

function splitNormalizedLines(text: string): Array<string> {
  return text.replaceAll(/\r\n?/g, "\n").replaceAll("\t", "  ").split("\n");
}

function normalizeMessageLines(msg: string): Array<string> {
  const lines = splitNormalizedLines(msg);
  let start = 0;
  let end = lines.length;
  while (start < end && (lines[start] ?? "").trim().length === 0) {
    start += 1;
  }
  while (end > start && (lines[end - 1] ?? "").trim().length === 0) {
    end -= 1;
  }
  return lines.slice(start, end);
}

/** Formats a parsed log entry into one or more guaranteed single-line plain-text rows. */
export function formatLogEntryTextLines(entry: ParsedLogEntry): ReadonlyArray<string> {
  if (!entry.isJson) {
    return splitNormalizedLines(entry.raw);
  }
  const prefixParts: Array<string> = [];
  const formattedTime = formatLogTime(entry.time);
  if (formattedTime) {
    prefixParts.push(formattedTime);
  }
  if (entry.level !== "plain") {
    prefixParts.push(`[${entry.level.toUpperCase()}]`);
  }
  if (entry.source) {
    prefixParts.push(`[${entry.source}]`);
  }

  const extraParts: Array<string> = [];
  for (const [key, value] of entry.extraFields) {
    const safeKey = key.replaceAll(/[\r\n\t]+/g, " ");
    const formattedVal = /\s/.test(value) ? JSON.stringify(value) : value;
    extraParts.push(`${safeKey}=${formattedVal}`);
  }

  const msgLines = entry.msg ? normalizeMessageLines(entry.msg) : [];
  if (msgLines.length <= 1) {
    const parts = [...prefixParts, ...msgLines, ...extraParts];
    if (parts.length > 0) {
      return [parts.join(" ")];
    }
    return splitNormalizedLines(entry.raw);
  }

  const firstLineParts = [...prefixParts, msgLines[0] ?? ""];
  const output: Array<string> = [firstLineParts.join(" ")];
  for (let i = 1; i < msgLines.length; i += 1) {
    const line = msgLines[i] ?? "";
    output.push(line.length > 0 ? `  ${line}` : "");
  }
  if (extraParts.length > 0) {
    output.push(`  ${extraParts.join(" ")}`);
  }
  return output;
}

/** Formats a single parsed log entry as human-readable plain text. */
export function formatLogEntryText(entry: ParsedLogEntry): string {
  return formatLogEntryTextLines(entry).join("\n");
}

/** Estimates monospace display width of a formatted text log line. */
export function estimateLogTextWidth(text: string): number {
  return estimateDisplayWidth(text);
}

/** Formats an ISO timestamp string into local HH:mm:ss (or HH:mm:ss.SSS when fractional ms are present). */
export function formatLogTime(iso?: string): string {
  if (!iso) {
    return "";
  }
  const trimmed = iso.trim();
  if (trimmed.length === 0) {
    return "";
  }
  const date = new Date(trimmed);
  if (Number.isNaN(date.getTime())) {
    return trimmed;
  }
  if (date.getMilliseconds() !== 0) {
    return TIME_HMS_MS_FORMATTER.format(date);
  }
  return TIME_HMS_FORMATTER.format(date);
}

/** Extracts a concise human-readable error message from a JSONL or plain-text detail log. */
export function extractErrorSummaryDetail(detailLog?: string): string {
  if (!detailLog) {
    return "";
  }

  let firstWarn = "";
  let firstFallback = "";
  let pos = 0;
  const len = detailLog.length;

  while (pos < len) {
    const nl = detailLog.indexOf("\n", pos);
    const end = nl === -1 ? len : nl;
    const line = detailLog.slice(pos, end);
    pos = nl === -1 ? len : nl + 1;

    const trimmed = line.trim();
    if (trimmed.length === 0) {
      continue;
    }

    if (trimmed.startsWith("{")) {
      let parsed: unknown;
      try {
        parsed = JSON.parse(trimmed);
      } catch {
        parsed = undefined;
      }
      if (isPlainRecord(parsed)) {
        const rawLevel = pickStringField(parsed, LEVEL_KEYS);
        const level = normalizeLevel(rawLevel, parsed.message_type);
        const rawMsg = pickStringField(parsed, MSG_KEYS);
        const msg =
          rawMsg?.trim() ||
          (typeof parsed.event === "string" && parsed.event.trim().length > 0
            ? parsed.event.trim()
            : trimmed);

        if (level === "error" && msg.length > 0) {
          return truncateSummary(msg);
        }
        if (level === "warn" && firstWarn.length === 0 && msg.length > 0) {
          firstWarn = msg;
        }
        if (firstFallback.length === 0) {
          firstFallback = msg.length > 0 ? msg : trimmed;
        }
        continue;
      }
    }

    if (firstFallback.length === 0) {
      firstFallback = trimmed;
    }
  }

  const selected = firstWarn || firstFallback;
  return selected ? truncateSummary(selected) : "";
}
