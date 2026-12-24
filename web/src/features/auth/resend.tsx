import { useState } from "react";
import { authApi } from "@/api/auth";
import { ApiError } from "@/api/client";
import { Button } from "@/components/ui/button";
import { failureText, Notice, useCooldown } from "./shell";

/** "Send it again", at most once a minute. */
export function ResendButton({ email, send = authApi.resendVerification, justSent = false }: { email: string; send?: (email: string) => Promise<unknown>; justSent?: boolean }) {
  const [left, start] = useCooldown(60);
  const [started, setStarted] = useState(false);
  const [sent, setSent] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | string>();
  // An email has just gone out: wait before offering another.
  if (justSent && !started) {
    setStarted(true);
    start();
  }
  const resend = async () => {
    setBusy(true);
    setFailure(undefined);
    try {
      await send(email);
      setSent(true);
      start();
    } catch (e) {
      setFailure(e instanceof ApiError ? e : "Could not reach Transform. Try again.");
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="mt-6 space-y-3">
      <Button size="lg" className="h-10 w-full" onClick={() => void resend()} disabled={busy || left > 0}>
        {left > 0 ? `Resend in ${left}s` : "Resend email"}
      </Button>
      {sent && <p role="status" className="text-center text-muted">Sent. Check your inbox and spam folder.</p>}
      {failure && <Notice>{failureText(failure)}</Notice>}
    </div>
  );
}
