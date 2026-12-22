const KEY = "recent-pages";

/** The pages visited lately, newest first: what Find lists under "Recent". */
export const recentPages = (): string[] => {
  try {
    const v = JSON.parse(localStorage.getItem(KEY) ?? "[]") as unknown;
    return Array.isArray(v) ? v.filter((x): x is string => typeof x === "string") : [];
  } catch {
    return [];
  }
};

export const rememberPage = (path: string) => localStorage.setItem(KEY, JSON.stringify([path, ...recentPages().filter((p) => p !== path)].slice(0, 8)));
