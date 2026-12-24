import { Eye, EyeOff } from "lucide-react";
import { useId, useState, type InputHTMLAttributes, type ReactNode } from "react";
import { FieldContext } from "./field-context";
import { Input } from "./input";

export function Field({ label, hint, error, children }: { label: string; hint?: ReactNode; error?: string; children: ReactNode }) {
  const id = useId();
  const describedBy = [error && `${id}-error`, hint && `${id}-hint`].filter(Boolean).join(" ") || undefined;
  return (
    <div className="space-y-1.5">
      <label htmlFor={id} className="block font-medium">{label}</label>
      <FieldContext.Provider value={{ id, describedBy, invalid: !!error }}>{children}</FieldContext.Provider>
      {error && <div id={`${id}-error`} className="text-red">{error}</div>}
      {hint && <div id={`${id}-hint`} className="text-muted">{hint}</div>}
    </div>
  );
}

/** A mono text field with an eye toggle that reveals or masks the value. */
export function SecretInput(props: InputHTMLAttributes<HTMLInputElement>) {
  const [shown, setShown] = useState(false);
  return (
    <Input
      {...props}
      type={shown ? "text" : "password"}
      className="font-mono"
      right={
        <button type="button" aria-label={shown ? "Hide value" : "Show value"} onClick={() => setShown(!shown)} className="text-muted hover:text-fg [&_svg]:size-4">
          {shown ? <EyeOff strokeWidth={1.5} /> : <Eye strokeWidth={1.5} />}
        </button>
      }
    />
  );
}
