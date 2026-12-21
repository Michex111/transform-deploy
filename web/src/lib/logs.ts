import type { RuntimeLogLine } from "@/api/types";
import { levelOf, type LogLevel } from "@/components/app/log-viewer";

/** The level a runtime log line is shown and filtered at: stderr is an error; otherwise the text decides. */
export function rowLevel(l: Pick<RuntimeLogLine, "stream" | "data">): LogLevel {
  if (l.stream === "stderr") return "error";
  return levelOf(l.data ?? "");
}
