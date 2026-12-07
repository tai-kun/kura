export interface PasswordGenOptions {
  length: number;
  uppercase: boolean;
  lowercase: boolean;
  digits: boolean;
  symbols: boolean;
  excludeAmbiguous: boolean;
}

export const DEFAULT_PASSWORD_GEN_OPTIONS: PasswordGenOptions = {
  length: 20,
  uppercase: true,
  lowercase: true,
  digits: true,
  symbols: true,
  excludeAmbiguous: true,
};

const AMBIGUOUS_CHARS = new Set(["0", "O", "o", "1", "l", "I", "|"]);

const CHARSETS = {
  uppercase: "ABCDEFGHIJKLMNOPQRSTUVWXYZ",
  lowercase: "abcdefghijklmnopqrstuvwxyz",
  digits: "0123456789",
  symbols: "!@#$%^&*-_=+?",
} as const;

function filterAmbiguous(chars: string, exclude: boolean): string {
  if (!exclude) {
    return chars;
  }
  return chars
    .split("")
    .filter((ch) => !AMBIGUOUS_CHARS.has(ch))
    .join("");
}

function randomInt(maxExclusive: number): number {
  if (maxExclusive <= 1) {
    return 0;
  }
  const limit = Math.floor(4_294_967_296 / maxExclusive) * maxExclusive;
  const buf = new Uint32Array(1);
  while (true) {
    crypto.getRandomValues(buf);
    const val = buf[0] ?? 0;
    if (val < limit) {
      return val % maxExclusive;
    }
  }
}

export function generateStrongPassword(options: PasswordGenOptions): string {
  const safeLength = Math.min(64, Math.max(8, Math.round(options.length)));
  const activePools: Array<string> = [];

  if (options.uppercase) {
    activePools.push(filterAmbiguous(CHARSETS.uppercase, options.excludeAmbiguous));
  }
  if (options.lowercase) {
    activePools.push(filterAmbiguous(CHARSETS.lowercase, options.excludeAmbiguous));
  }
  if (options.digits) {
    activePools.push(filterAmbiguous(CHARSETS.digits, options.excludeAmbiguous));
  }
  if (options.symbols) {
    activePools.push(filterAmbiguous(CHARSETS.symbols, options.excludeAmbiguous));
  }

  if (activePools.length === 0) {
    activePools.push(filterAmbiguous(CHARSETS.lowercase, options.excludeAmbiguous));
  }

  const combined = activePools.join("");
  const chars: Array<string> = [];

  for (const pool of activePools) {
    if (chars.length < safeLength && pool.length > 0) {
      const ch = pool[randomInt(pool.length)];
      if (ch !== undefined) {
        chars.push(ch);
      }
    }
  }

  while (chars.length < safeLength) {
    const ch = combined[randomInt(combined.length)];
    if (ch !== undefined) {
      chars.push(ch);
    }
  }

  // Fisher-Yates shuffle using CSPRNG
  for (let i = chars.length - 1; i > 0; i--) {
    const j = randomInt(i + 1);
    const a = chars[i];
    const b = chars[j];
    if (a !== undefined && b !== undefined) {
      chars[i] = b;
      chars[j] = a;
    }
  }

  return chars.join("");
}

function normalizePath(p: string): string {
  const collapsed = p.trim().replaceAll("\\", "/").replaceAll(/\/+/g, "/");
  if (collapsed === "/" || /^[a-zA-Z]:\/$/.test(collapsed)) {
    return collapsed;
  }
  return collapsed.replace(/\/$/, "");
}

export function isSameOrSubpath(source: string, candidate: string): boolean {
  const src = normalizePath(source);
  const dst = normalizePath(candidate);
  if (!src || !dst) {
    return false;
  }
  const prefix = src.endsWith("/") ? src : `${src}/`;
  return dst === src || dst.startsWith(prefix);
}
