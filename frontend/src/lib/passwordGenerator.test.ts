import { describe, expect, it } from "vite-plus/test";
import {
  DEFAULT_PASSWORD_GEN_OPTIONS,
  generateStrongPassword,
  isSameOrSubpath,
} from "./passwordGenerator";

describe("generateStrongPassword", () => {
  it("generates a password of the requested length excluding ambiguous characters", () => {
    // Arrange
    const opts = { ...DEFAULT_PASSWORD_GEN_OPTIONS, length: 24, excludeAmbiguous: true };

    // Act
    const pw = generateStrongPassword(opts);

    // Assert
    expect(pw.length).toBe(24);
    expect(/[0Oo1lI|]/.test(pw)).toBe(false);
    expect(/[A-Z]/.test(pw)).toBe(true);
    expect(/[a-z]/.test(pw)).toBe(true);
    expect(/[0-9]/.test(pw)).toBe(true);
    expect(/[!@#$%^&*\-_=+?]/.test(pw)).toBe(true);
  });

  it("respects character-class toggles (digits only)", () => {
    // Arrange & Act
    const pw = generateStrongPassword({
      length: 16,
      uppercase: false,
      lowercase: false,
      digits: true,
      symbols: false,
      excludeAmbiguous: false,
    });

    // Assert
    expect(pw.length).toBe(16);
    expect(/^[0-9]+$/.test(pw)).toBe(true);
  });
});

describe("isSameOrSubpath", () => {
  it("detects identical path and child paths without false positives on sibling prefixes", () => {
    expect(isSameOrSubpath("/home/user/Documents", "/home/user/Documents")).toBe(true);
    expect(isSameOrSubpath("/home/user/Documents", "/home/user/Documents/backup")).toBe(true);
    expect(isSameOrSubpath("/home/user/Documents/", "/home/user/Documents/sub/dir")).toBe(true);
    expect(isSameOrSubpath("/home/user/Documents", "/home/user/Documents-backup")).toBe(false);
    expect(isSameOrSubpath("/home/user/Documents", "/mnt/backup")).toBe(false);
  });
});
