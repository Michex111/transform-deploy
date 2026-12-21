export interface EnvPair {
  key: string;
  value: string;
}

const KEY = /^[A-Za-z_][A-Za-z0-9_]*$/;

/** A valid environment variable name: letters, digits and underscores, not starting with a digit. */
export const isEnvKey = (k: string) => KEY.test(k);

/**
 * Parse `.env` text: `KEY=value` lines, blank lines and `#` comments skipped, an optional `export ` prefix, values in
 * single or double quotes (quotes removed; `\n` in double quotes becomes a newline), and ` # comment` after an unquoted
 * value dropped. Lines that are not a valid pair are ignored; a later duplicate key wins.
 */
export function parseDotenv(text: string): EnvPair[] {
  const out = new Map<string, string>();
  for (const raw of text.split(/\r?\n/)) {
    const line = raw.trim();
    if (!line || line.startsWith("#")) continue;
    const eq = line.replace(/^export\s+/, "").indexOf("=");
    const body = line.replace(/^export\s+/, "");
    if (eq < 1) continue;
    const key = body.slice(0, eq).trim();
    if (!isEnvKey(key)) continue;
    let value = body.slice(eq + 1).trim();
    const q = value[0];
    if ((q === '"' || q === "'") && value.lastIndexOf(q) > 0) {
      const end = value.lastIndexOf(q);
      value = value.slice(1, end);
      if (q === '"') value = value.replace(/\\n/g, "\n");
    } else {
      value = value.replace(/\s+#.*$/, "");
    }
    out.set(key, value);
  }
  return [...out].map(([key, value]) => ({ key, value }));
}
