import { describe, expect, it } from "vite-plus/test";
import {
  extractErrorSummaryDetail,
  estimateLogTextWidth,
  formatFieldValue,
  formatLogEntryText,
  formatLogEntryTextLines,
  formatLogTime,
  parseDetailLog,
} from "./detailLog";

describe("parseDetailLog", () => {
  it("parses unified JSONL entries with standard fields, attrs expansion, and unknown keys", () => {
    // Arrange
    const raw = [
      JSON.stringify({
        time: "2026-12-10T03:04:05.123Z",
        level: "info",
        source: "kura",
        msg: "backup started",
        event: "run.start",
        stream: "stdout",
        item: "/home/user/docs",
        attrs: { files: 42, nested: { a: 1 } },
        extra_key: "custom",
      }),
      JSON.stringify({
        time: "2026-12-10T03:04:06Z",
        level: "error",
        source: "restic",
        msg: "permission denied",
        error_code: "error.engine.failed",
      }),
    ].join("\n");

    // Act
    const result = parseDetailLog(raw);

    // Assert
    expect(result.entries).toHaveLength(2);
    expect(result.maxLineLength).toBeGreaterThan(0);

    const first = result.entries[0];
    expect(first.isJson).toBe(true);
    expect(first.lineNumber).toBe(1);
    expect(first.time).toBe("2026-12-10T03:04:05.123Z");
    expect(first.level).toBe("info");
    expect(first.source).toBe("kura");
    expect(first.msg).toBe("backup started");
    expect(first.extraFields).toEqual([
      ["event", "run.start"],
      ["stream", "stdout"],
      ["item", "/home/user/docs"],
      ["files", "42"],
      ["nested", '{"a":1}'],
      ["extra_key", "custom"],
    ]);

    const second = result.entries[1];
    expect(second.level).toBe("error");
    expect(second.source).toBe("restic");
    expect(second.msg).toBe("permission denied");
    expect(second.extraFields).toEqual([["error_code", "error.engine.failed"]]);
  });

  it("normalizes rclone, restic, and syslog JSON variants and level aliases", () => {
    // Arrange
    const raw = [
      JSON.stringify({
        ts: "2026-12-10T04:00:00Z",
        lvl: "warning",
        component: "rclone",
        message: "retrying upload",
      }),
      JSON.stringify({
        timestamp: "2026-12-10T04:00:01Z",
        severity: "NOTICE",
        logger: "sync",
        msg: "file copied",
      }),
      JSON.stringify({
        time: "2026-12-10T04:00:02Z",
        level: "fatal",
        engine: "restic",
        error: "repository locked",
      }),
      JSON.stringify({
        time: "2026-12-10T04:00:03Z",
        level: "critical",
        msg: "disk io error",
      }),
      JSON.stringify({
        time: "2026-12-10T04:00:04Z",
        level: "err",
        msg: "short err alias",
      }),
      JSON.stringify({
        message_type: "error",
        error: { message: "cannot read file" },
        during: "archival",
        item: "/secret",
      }),
      JSON.stringify({ level: "crit", msg: "crit alias" }),
      JSON.stringify({ level: "alert", msg: "alert alias" }),
      JSON.stringify({ level: "emerg", msg: "emerg alias" }),
      JSON.stringify({ level: "emergency", msg: "emergency alias" }),
    ].join("\n");

    // Act
    const { entries } = parseDetailLog(raw);

    // Assert
    expect(entries).toHaveLength(10);
    expect(entries[0]).toMatchObject({
      time: "2026-12-10T04:00:00Z",
      level: "warn",
      source: "rclone",
      msg: "retrying upload",
    });
    expect(entries[1]).toMatchObject({
      time: "2026-12-10T04:00:01Z",
      level: "info",
      source: "sync",
      msg: "file copied",
    });
    expect(entries[2]).toMatchObject({
      level: "error",
      source: "restic",
      msg: "repository locked",
    });
    expect(entries[3].level).toBe("error");
    expect(entries[4].level).toBe("error");
    expect(entries[5]).toMatchObject({
      level: "error",
      source: "error",
      msg: '{"message":"cannot read file"}',
    });
    expect(entries[6].level).toBe("error");
    expect(entries[7].level).toBe("error");
    expect(entries[8].level).toBe("error");
    expect(entries[9].level).toBe("error");
  });

  it("prefixes attrs keys when they collide with top-level keys", () => {
    // Arrange
    const raw = JSON.stringify({
      level: "info",
      msg: "collision test",
      custom: "top-value",
      attrs: { custom: "nested-value", unique: "ok" },
    });

    // Act
    const { entries } = parseDetailLog(raw);

    // Assert
    expect(entries[0].extraFields).toEqual([
      ["attrs.custom", "nested-value"],
      ["unique", "ok"],
      ["custom", "top-value"],
    ]);
  });

  it("counts non-ASCII characters as double width in maxLineLength", () => {
    // Arrange
    const ascii = "abcde";
    const cjk = "日本語";

    // Act
    const result = parseDetailLog(`${ascii}\n${cjk}`);

    // Assert
    expect(result.maxLineLength).toBe(6);
  });

  it("falls back gracefully to plain entries for malformed JSON, non-objects, and plain text", () => {
    // Arrange
    const raw = [
      "{broken json",
      "[1, 2, 3]",
      '"just a json string"',
      "42",
      "disk full on /mnt/backup",
    ].join("\n");

    // Act
    const { entries } = parseDetailLog(raw);

    // Assert
    expect(entries).toHaveLength(5);
    for (const entry of entries) {
      expect(entry.isJson).toBe(false);
      expect(entry.level).toBe("plain");
      expect(entry.extraFields).toEqual([]);
      expect(entry.msg).toBe(entry.raw);
    }
  });

  it("returns empty result for empty or newline-only input", () => {
    // Act & Assert
    expect(parseDetailLog("")).toEqual({ entries: [], maxLineLength: 0 });
    expect(parseDetailLog("\n\r\n")).toEqual({ entries: [], maxLineLength: 0 });
  });
});

describe("formatFieldValue", () => {
  it("returns [unserializable] without throwing for unserializable objects with broken toString", () => {
    // Arrange
    interface CircularWithBrokenToString {
      toString: string;
      self?: CircularWithBrokenToString;
    }
    const circular: CircularWithBrokenToString = { toString: "x" };
    circular.self = circular;

    // Act & Assert
    expect(formatFieldValue(circular)).toBe("[unserializable]");
    expect(formatFieldValue({ toString: "x" })).toBe('{"toString":"x"}');
  });
});

describe("formatLogTime", () => {
  it("formats timestamps into HH:mm:ss and includes milliseconds when non-zero", () => {
    // Act
    const secOnly = formatLogTime("2026-12-10T03:04:05Z");
    const withMs = formatLogTime("2026-12-10T03:04:05.250Z");

    // Assert
    expect(secOnly).toMatch(/^\d{2}:\d{2}:\d{2}$/);
    expect(withMs).toMatch(/^\d{2}:\d{2}:\d{2}\.\d{3}$/);
    expect(withMs.endsWith(".250")).toBe(true);
  });

  it("returns empty string for missing input and preserves unparseable values", () => {
    // Act & Assert
    expect(formatLogTime(undefined)).toBe("");
    expect(formatLogTime("")).toBe("");
    expect(formatLogTime("not-a-timestamp")).toBe("not-a-timestamp");
  });
});

describe("extractErrorSummaryDetail", () => {
  it("prefers the first error-level JSONL entry msg over earlier info and warn lines", () => {
    // Arrange
    const raw = [
      JSON.stringify({ time: "2026-12-10T03:00:00Z", level: "info", msg: "starting backup" }),
      JSON.stringify({ time: "2026-12-10T03:00:00Z", level: "warn", msg: "retrying chunk" }),
      JSON.stringify({ time: "2026-12-10T03:00:01Z", level: "error", msg: "disk full on /mnt" }),
      JSON.stringify({ time: "2026-12-10T03:00:02Z", level: "error", msg: "second error" }),
    ].join("\n");

    // Act & Assert
    expect(extractErrorSummaryDetail(raw)).toBe("disk full on /mnt");
  });

  it("prefers the first warn-level JSONL entry msg over earlier info lines when no error exists", () => {
    // Arrange
    const raw = [
      JSON.stringify({ time: "2026-12-10T03:00:00Z", level: "info", msg: "starting backup" }),
      JSON.stringify({ time: "2026-12-10T03:00:01Z", level: "warn", msg: "partial warning" }),
      JSON.stringify({ time: "2026-12-10T03:00:02Z", level: "warn", msg: "second warning" }),
    ].join("\n");

    // Act & Assert
    expect(extractErrorSummaryDetail(raw)).toBe("partial warning");
  });

  it("truncates overly long extracted messages to 500 characters", () => {
    // Arrange
    const longMsg = "x".repeat(800);
    const raw = JSON.stringify({ level: "error", msg: longMsg });

    // Act
    const result = extractErrorSummaryDetail(raw);

    // Assert
    expect(result.length).toBe(500);
    expect(result.endsWith("…")).toBe(true);
  });

  it("returns the first non-empty line for plain-text logs and empty string for blank logs", () => {
    // Act & Assert
    expect(extractErrorSummaryDetail("\n  disk full on /mnt/backup  \nsecond line")).toBe(
      "disk full on /mnt/backup",
    );
    expect(extractErrorSummaryDetail("")).toBe("");
    expect(extractErrorSummaryDetail(undefined)).toBe("");
  });
});

describe("formatLogEntryText", () => {
  it("formats structured JSONL entries into readable single-line plain text and preserves plain lines", () => {
    const raw = [
      JSON.stringify({
        time: "2026-12-10T03:04:05.120Z",
        level: "warn",
        source: "restic",
        msg: "retrying chunk",
        event: "chunk.retry",
        attrs: { attempt: 2 },
      }),
      "raw plain line",
    ].join("\n");
    const parsed = parseDetailLog(raw);

    const line0 = formatLogEntryText(parsed.entries[0]);
    expect(line0).toContain("[WARN]");
    expect(line0).toContain("[restic]");
    expect(line0).toContain("retrying chunk");
    expect(line0).toContain("event=chunk.retry");
    expect(line0).toContain("attempt=2");
    expect(formatLogEntryText(parsed.entries[1])).toBe("raw plain line");
    expect(estimateLogTextWidth("abc")).toBe(3);
    expect(estimateLogTextWidth("日本語")).toBe(6);
  });

  it("splits multiline rclone stats messages into single-line rows without embedded newlines or tabs", () => {
    const raw = JSON.stringify({
      time: "2026-12-10T03:04:05Z",
      level: "info",
      source: "rclone",
      msg: "\nTransferred:   \t 0 B / 0 B, -, 0 B/s\r\nChecks: 42 / 42, 100%\nElapsed time: 1.2s\n\n",
      stats: { transfers: 0 },
    });
    const parsed = parseDetailLog(raw);

    const lines = formatLogEntryTextLines(parsed.entries[0]);

    expect(lines).toHaveLength(4);
    for (const line of lines) {
      expect(line).not.toMatch(/[\r\n\t]/);
    }
    expect(lines[0]).toContain("[INFO] [rclone] Transferred:      0 B / 0 B, -, 0 B/s");
    expect(lines[1]).toBe("  Checks: 42 / 42, 100%");
    expect(lines[2]).toBe("  Elapsed time: 1.2s");
    expect(lines[3]).toContain('stats={"transfers":0}');
  });

  it("unwraps legacy JSONL entries whose msg is itself structured JSONL", () => {
    const inner = JSON.stringify({
      time: "2026-12-12T09:00:01.000Z",
      level: "warn",
      source: "rclone",
      event: "sync",
      msg: "retrying upload",
      attrs: { attempt: 2 },
    });
    const wrapped = JSON.stringify({
      time: "2026-12-12T10:00:00.000Z",
      level: "info",
      source: "legacy",
      event: "raw_line",
      msg: inner,
    });

    const parsed = parseDetailLog(wrapped);
    expect(parsed.entries).toHaveLength(1);
    const entry = parsed.entries[0];
    expect(entry?.time).toBe("2026-12-12T09:00:01.000Z");
    expect(entry?.level).toBe("warn");
    expect(entry?.source).toBe("rclone");
    expect(entry?.msg).toBe("retrying upload");
    expect(entry?.extraFields).toContainEqual(["event", "sync"]);
    expect(entry?.extraFields).toContainEqual(["attempt", "2"]);
    expect(entry?.extraFields).not.toContainEqual(["event", "raw_line"]);
  });
});
