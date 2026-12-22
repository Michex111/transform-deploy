import { CommandMenu } from "@/components/ui/command";
import { useFind } from "./use-find";

export default function Find({ open, onOpenChange, toggleSidebar }: { open: boolean; onOpenChange: (o: boolean) => void; toggleSidebar: () => void }) {
  return <CommandMenu open={open} onOpenChange={onOpenChange} entries={useFind(open, toggleSidebar)} />;
}
