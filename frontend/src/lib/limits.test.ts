import { describe, expect, it } from "vite-plus/test";
import { INPUT_LIMITS, validateLineItems } from "./limits";

describe("INPUT_LIMITS & validateLineItems", () => {
  it("allows up to maxCount items and rejects exceeding maxCount", () => {
    const exactMax = Array.from(
      { length: INPUT_LIMITS.selectionPathsMaxCount },
      (_, i) => `/home/user/dir-${i}`,
    );
    expect(
      validateLineItems(
        exactMax,
        INPUT_LIMITS.selectionPathsMaxCount,
        INPUT_LIMITS.pathMaxLen,
        "対象のフォルダー",
        "Target folders",
        "ja",
      ),
    ).toBeNull();

    const overMax = [...exactMax, "/home/user/overflow"];
    const err = validateLineItems(
      overMax,
      INPUT_LIMITS.selectionPathsMaxCount,
      INPUT_LIMITS.pathMaxLen,
      "対象のフォルダー",
      "Target folders",
      "ja",
    );
    expect(err).toContain("200");
  });

  it("rejects any single line exceeding maxItemLen", () => {
    const tooLong = ["a".repeat(INPUT_LIMITS.patternMaxLen + 1)];
    const err = validateLineItems(
      tooLong,
      INPUT_LIMITS.excludePatternsMaxCount,
      INPUT_LIMITS.patternMaxLen,
      "除外パターン",
      "Exclusion patterns",
      "ja",
    );
    expect(err).toContain("512");
  });
});
