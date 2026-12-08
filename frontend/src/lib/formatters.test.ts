import { describe, expect, it } from "vite-plus/test";
import { formatDateTime, formatSchedule } from "./formatters";
import { splitPathForMiddleEllipsis } from "./formatters";

describe("formatDateTime & formatSchedule localization", () => {
  it("formats ISO UTC timestamps into natural localized strings without raw T/Z", () => {
    // Act
    const ja = formatDateTime("2026-12-04T03:00:02Z", "ja");
    const en = formatDateTime("2026-12-04T03:00:02Z", "en");

    // Assert
    expect(ja).toContain("2026年12月");
    expect(ja).not.toContain("T");
    expect(ja).not.toContain("Z");
    expect(en).toContain("2026");
    expect(en).not.toContain("T");
  });

  it("localizes schedule presets and systemd OnCalendar expressions", () => {
    // Act & Assert
    expect(formatSchedule("hourly", "ja")).toBe("毎時");
    expect(formatSchedule("hourly", "en")).toBe("Hourly");
    expect(formatSchedule("*-*-* *:00:00", "ja")).toBe("毎時（00分）");
    expect(formatSchedule("*-*-* *:00:00", "en")).toBe("Hourly (:00)");
    expect(formatSchedule("*-*-* *:15:00", "ja")).toBe("毎時（15分）");
    expect(formatSchedule("*-*-* *:15:00", "en")).toBe("Hourly (:15)");
    expect(formatSchedule("*-*-* *:45:00", "ja")).toBe("毎時（45分）");
    expect(formatSchedule("*-*-* *:45:00", "en")).toBe("Hourly (:45)");
    expect(formatSchedule("daily", "ja")).toBe("日次");
    expect(formatSchedule("daily 03:00", "ja")).toBe("日次（03:00）");
    expect(formatSchedule("*-*-* 03:00:00", "ja")).toBe("日次（03:00）");
    expect(formatSchedule("weekly sun 02:30", "ja")).toBe("週次（日曜 02:30）");
    expect(formatSchedule("Sun *-*-* 02:30:00", "ja")).toBe("週次（日曜 02:30）");
    expect(formatSchedule("*-*-01 04:00:00", "ja")).toBe("月次（1日 04:00）");
    expect(formatSchedule("manual", "ja")).toBe("手動のみ");
    expect(formatSchedule("", "en")).toBe("Manual only");
    expect(formatSchedule("daily 03:00", "en")).toBe("Daily (03:00)");
  });
});

describe("splitPathForMiddleEllipsis", () => {
  it("keeps short paths intact in start", () => {
    expect(splitPathForMiddleEllipsis("README.md")).toEqual({ start: "README.md", end: "" });
  });

  it("splits normal nested paths at the last slash so prefix and filename stay visible", () => {
    const res = splitPathForMiddleEllipsis("~/Documents/Projects/kura/architecture-notes.md");
    expect(res).toEqual({
      start: "~/Documents/Projects/kura",
      end: "/architecture-notes.md",
    });
    expect(res.start + res.end).toBe("~/Documents/Projects/kura/architecture-notes.md");
  });

  it("splits very long filenames without losing the prefix or extension", () => {
    const p = "~/Docs/very-long-quarterly-financial-report-2026-final-signed.pdf";
    const res = splitPathForMiddleEllipsis(p);
    expect(res.start.startsWith("~/Docs/")).toBe(true);
    expect(res.end.endsWith(".pdf")).toBe(true);
    expect(res.start + res.end).toBe(p);
  });
});
