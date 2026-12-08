export type FileFilterMode = "name" | "ext" | "glob";

/**
 * Matches a normalized lowercase path against a lowercase glob pattern using O(n*m) DP.
 * Supports `**` (matches across `/`), `*` (matches within a single path segment),
 * and `?` (matches any single non-`/` character).
 */
function matchGlobPattern(path: string, pattern: string): boolean {
  const n = path.length;
  const m = pattern.length;
  // dp[j] = whether path[0..i-1] matches pattern[0..j-1]
  let prev = new Uint8Array(m + 1);
  let curr = new Uint8Array(m + 1);
  prev[0] = 1;

  // Handle leading `*` / `**` / `**/` matching empty prefix
  for (let j = 1; j <= m; j++) {
    const ch = pattern[j - 1];
    if (ch === "*") {
      prev[j] = prev[j - 1] ?? 0;
    } else if (ch === "/" && j >= 3 && pattern[j - 2] === "*" && pattern[j - 3] === "*") {
      // `**/` can match zero directory segments
      prev[j] = prev[j - 3] ?? 0;
    }
  }

  for (let i = 1; i <= n; i++) {
    curr.fill(0);
    const pCh = path[i - 1];
    for (let j = 1; j <= m; j++) {
      const gCh = pattern[j - 1];
      if (gCh === "*") {
        const isGlobstar = (j >= 2 && pattern[j - 2] === "*") || pattern[j] === "*";
        if (isGlobstar) {
          // `**` matches empty (curr[j-1]) or any character including `/` (prev[j])
          curr[j] = (curr[j - 1] ?? 0) | (prev[j] ?? 0);
        } else {
          // `*` matches empty (curr[j-1]) or any non-`/` character (prev[j])
          curr[j] = (curr[j - 1] ?? 0) | (pCh !== "/" ? (prev[j] ?? 0) : 0);
        }
      } else if (gCh === "?") {
        curr[j] = pCh !== "/" ? (prev[j - 1] ?? 0) : 0;
      } else if (gCh === "/") {
        let matched = pCh === "/" ? (prev[j - 1] ?? 0) : 0;
        // `**/` can also match zero directory segments (skip `**/`)
        if (!matched && j >= 3 && pattern[j - 2] === "*" && pattern[j - 3] === "*") {
          matched = curr[j - 3] ?? 0;
        }
        curr[j] = matched;
      } else {
        curr[j] = pCh === gCh ? (prev[j - 1] ?? 0) : 0;
      }
    }
    const tmp = prev;
    prev = curr;
    curr = tmp;
  }

  return prev[m] === 1;
}

/**
 * Evaluates whether a snapshot file path matches the user's filter query under the chosen mode.
 */
export function matchesFileFilter(
  filePath: string,
  mode: FileFilterMode,
  rawQuery: string,
): boolean {
  const query = rawQuery.trim().toLowerCase();
  if (!query) {
    return true;
  }
  const normalizedPath = filePath.replaceAll("\\", "/").toLowerCase();

  switch (mode) {
    case "name":
      return normalizedPath.includes(query);
    case "ext": {
      const exts = query
        .split(/[\s,]+/)
        .map((part) => part.replace(/^\.+/, ""))
        .filter((part) => part.length > 0);
      if (exts.length === 0) {
        return true;
      }
      return exts.some((ext) => normalizedPath.endsWith(`.${ext}`));
    }
    case "glob": {
      const normalizedPattern = query.replaceAll("\\", "/");
      if (normalizedPattern.includes("/")) {
        return matchGlobPattern(normalizedPath, normalizedPattern);
      }
      const basename = normalizedPath.slice(normalizedPath.lastIndexOf("/") + 1);
      return (
        matchGlobPattern(basename, normalizedPattern) ||
        matchGlobPattern(normalizedPath, normalizedPattern)
      );
    }
  }
}
