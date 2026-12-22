import { errorText } from "@/components/app/load-error";
import { toast } from "@/components/ui/toaster";

/** The failure handler for an action with nowhere of its own to say what went wrong: `mutate(x, { onError: toastError })`. */
export const toastError = (e: unknown) => void toast.error(errorText(e));
