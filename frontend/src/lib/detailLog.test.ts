import { describe, expect, it } from "vite-plus/test";
import { extractErrorSummaryDetail, formatLogTime, parseDetailLog } from "./detailLog";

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

  it("normalizes rclone and restic JSON variants and level aliases", () => {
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
    ].join("\n");

    // Act
    const { entries } = parseDetailLog(raw);

    // Assert
    expect(entries).toHaveLength(6);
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
  it("prefers the first error-level JSONL entry msg over earlier info lines", () => {
    // Arrange
    const raw = [
      JSON.stringify({ time: "2026-12-10T03:00:00Z", level: "info", msg: "starting backup" }),
      JSON.stringify({ time: "2026-12-10T03:00:01Z", level: "error", msg: "disk full on /mnt" }),
      JSON.stringify({ time: "2026-12-10T03:00:02Z", level: "error", msg: "second error" }),
    ].join("\n");

    // Act & Assert
    expect(extractErrorSummaryDetail(raw)).toBe("disk full on /mnt");
  });

  it("falls back to the first JSONL entry msg when no error line exists", () => {
    // Arrange
    const raw = JSON.stringify({
      time: "2026-12-10T03:00:00Z",
      level: "warn",
      msg: "partial warning",
    });

    // Act & Assert
    expect(extractErrorSummaryDetail(raw)).toBe("partial warning");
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
