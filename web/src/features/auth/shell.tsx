import { Eye, EyeOff } from "lucide-react";
import { useEffect, useRef, useState, type FormEvent, type ReactNode } from "react";
import { ApiError } from "@/api/client";
import { MOCK } from "@/api/mock-flag";
import { Logo } from "@/components/app/logo";
import { ThemeToggle } from "@/components/app/theme-toggle";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/cn";

/** The frame of every signed-out account page: a narrow centred column under the mark. */
export function AuthShell({ title, tab = title, lead, children, footer }: { title: string; tab?: string; lead?: ReactNode; children?: ReactNode; footer?: ReactNode }) {
  useEffect(() => {
    document.title = `${tab} · Transform`;
  }, [tab]);
  return (
    <div className="relative flex min-h-screen flex-col items-center justify-center px-6 py-16">
      <div className="absolute right-4 top-4"><ThemeToggle /></div>
      <main className="w-full max-w-[360px]">
        <Logo size={32} className="mx-auto mb-8" />
        <h1 className="text-center text-2xl font-semibold leading-8 tracking-[var(--tracking-title)]">{title}</h1>
        {lead && <p className="mt-2 text-center text-muted">{lead}</p>}
        {children}
        {footer && <p className="mt-6 text-center text-muted">{footer}</p>}
        {MOCK && <p className="mt-8 text-center text-xs text-amber">Mock mode: no backend is called.</p>}
      </main>
    </div>
  );
}

export const linkClass = "text-blue-text hover:underline";

/** A message about the form as a whole, announced when it appears. */
export function Notice({ tone = "error", children }: { tone?: "error" | "ok"; children: ReactNode }) {
  return (
    <div role={tone === "error" ? "alert" : "status"} className={cn("mt-6 rounded-md p-3", tone === "error" ? "bg-red/10 text-red" : "bg-hover text-fg")}>
      {children}
    </div>
  );
}

export function PasswordInput(props: React.ComponentProps<typeof Input>) {
  const [shown, setShown] = useState(false);
  return (
    <Input
      {...props}
      type={shown ? "text" : "password"}
      wrapperClassName="h-10"
      right={
        <button type="button" aria-label={shown ? "Hide password" : "Show password"} aria-pressed={shown} onClick={() => setShown(!shown)} className="text-muted hover:text-fg [&_svg]:size-4">
          {shown ? <EyeOff strokeWidth={1.5} /> : <Eye strokeWidth={1.5} />}
        </button>
      }
    />
  );
}

export function SubmitButton({ busy, busyLabel, children, disabled }: { busy: boolean; busyLabel: string; children: ReactNode; disabled?: boolean }) {
  return (
    <Button type="submit" variant="primary" size="lg" className="h-10 w-full" disabled={busy || disabled}>
      {busy ? busyLabel : children}
    </Button>
  );
}

export type Errors = Partial<Record<string, string>>;

export const isEmail = (s: string) => /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(s);

/**
 * A form that is checked here, then sent. Errors sit under their field and the first one is focused; a second
 * submit while one is running does nothing. Fields are found by their `name`.
 */
export function useAuthForm(check: (v: Record<string, string>) => Errors, send: (v: Record<string, string>) => Promise<void>) {
  const [errors, setErrors] = useState<Errors>({});
  const [failure, setFailure] = useState<ApiError | string>();
  const [busy, setBusy] = useState(false);
  const running = useRef(false);
  const form = useRef<HTMLFormElement>(null);

  useEffect(() => {
    const first = Object.keys(errors).find((k) => errors[k]);
    if (first) form.current?.querySelector<HTMLInputElement>(`[name="${first}"]`)?.focus();
  }, [errors]);

  const onSubmit = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (running.current) return;
    // Passwords are taken as typed; everything else loses the space a paste leaves around it.
    const values: Record<string, string> = {};
    for (const [k, v] of new FormData(e.currentTarget)) values[k] = k === "password" ? String(v) : String(v).trim();
    const found = check(values);
    setErrors(found);
    setFailure(undefined);
    if (Object.values(found).some(Boolean)) return;
    running.current = true;
    setBusy(true);
    try {
      await send(values);
    } catch (err) {
      const fields = err instanceof ApiError ? err.errors?.filter((f) => form.current?.querySelector(`[name="${f.field}"]`)) : undefined;
      if (fields?.length) setErrors(Object.fromEntries(fields.map((f) => [f.field, f.message])));
      else setFailure(err instanceof ApiError ? err : "Could not reach Transform. Check your connection and try again.");
    } finally {
      running.current = false;
      setBusy(false);
    }
  };

  return { props: { ref: form, onSubmit, noValidate: true, className: "mt-8 space-y-4" }, errors, failure, busy };
}

const sentence = (s: string) => s.charAt(0).toUpperCase() + s.slice(1) + (/[.!?]$/.test(s) ? "" : ".");

/** What to tell the person about a request that failed. */
export const failureText = (e: ApiError | string) => (typeof e === "string" ? e : sentence(e.detail ?? e.title));

/** Seconds left before the button may be used again. */
export function useCooldown(seconds: number) {
  const [left, setLeft] = useState(0);
  useEffect(() => {
    if (left <= 0) return;
    const t = setTimeout(() => setLeft(left - 1), 1000);
    return () => clearTimeout(t);
  }, [left]);
  return [left, () => setLeft(seconds)] as const;
}
