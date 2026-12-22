import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import type { Plugin } from "vite";

/** Serves every docs page as plain Markdown at /docs/<slug>.md, in development and in the build. */
export function docsMarkdown(root = new URL("./docs", import.meta.url).pathname): Plugin {
  const pages = () =>
    new Map(
      readdirSync(root, { withFileTypes: true })
        .filter((g) => g.isDirectory() && g.name !== "changelog")
        .flatMap((g) => readdirSync(join(root, g.name)).filter((f) => f.endsWith(".md")).map((f) => [f, join(root, g.name, f)] as const)),
    );
  /** The page as a reader sees it: its title and description in place of the front matter. */
  const plain = (file: string) => {
    const src = readFileSync(file, "utf8");
    const m = /^---\r?\n([\s\S]*?)\r?\n---\r?\n\s*([\s\S]*)$/.exec(src);
    if (!m) return src;
    const meta = (key: string) => new RegExp(`^${key}:\\s*(.*)$`, "m").exec(m[1]!)?.[1]?.trim();
    return [meta("title") && `# ${meta("title")}`, meta("description"), m[2]].filter(Boolean).join("\n\n");
  };
  return {
    name: "docs-markdown",
    configureServer(server) {
      server.middlewares.use((req, res, next) => {
        const name = /^\/docs\/([a-z0-9-]+\.md)$/.exec((req.url ?? "").split("?")[0]!)?.[1];
        const file = name ? pages().get(name) : undefined;
        if (!file) return next();
        res.setHeader("Content-Type", "text/markdown; charset=utf-8");
        res.end(plain(file));
      });
    },
    generateBundle() {
      for (const [name, file] of pages()) this.emitFile({ type: "asset", fileName: `docs/${name}`, source: plain(file) });
    },
  };
}
