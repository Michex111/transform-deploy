import { toast } from "@/components/ui/toaster";

/** Put text on the clipboard. Says so only when it failed; resolves to whether it worked, so callers can confirm truthfully. */
export async function copyText(text: string): Promise<boolean> {
  try {
    if (!navigator.clipboard) throw new Error("no clipboard");
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    toast.error("Couldn't copy. Select the text and copy it by hand.");
    return false;
  }
}

/** `copyText` followed by a success toast. */
export const copyToast = (text: string, message = "Copied") =>
  copyText(text).then((ok) => {
    if (ok) toast.success(message);
    return ok;
  });
