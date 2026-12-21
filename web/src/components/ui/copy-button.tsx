import { Check, Copy } from "lucide-react";
import { useState } from "react";
import { Button } from "./button";
import { Tooltip } from "./tooltip";

export function CopyButton({ value, label = "Copy" }: { value: string; label?: string }) {
  const [done, setDone] = useState(false);
  return (
    <Tooltip content={done ? "Copied" : label}>
      <Button
        variant="ghost"
        size="icon"
        aria-label={label}
        onClick={() => {
          void navigator.clipboard?.writeText(value);
          setDone(true);
          setTimeout(() => setDone(false), 1500);
        }}
      >
        {done ? <Check strokeWidth={1.5} /> : <Copy strokeWidth={1.5} />}
      </Button>
    </Tooltip>
  );
}
