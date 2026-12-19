import { ChevronDown } from "lucide-react";
import type { ReactNode } from "react";
import { Button } from "./button";
import { Menu, MenuContent, MenuTrigger } from "./menu";

/** A primary action with a chevron that opens a menu of related actions (e.g. Visit ▾). */
export function SplitButton({ children, onClick, menu, asChild, variant = "primary" }: { children: ReactNode; onClick?: () => void; menu: ReactNode; asChild?: boolean; variant?: "primary" | "secondary" }) {
  return (
    <div className="inline-flex">
      <Button variant={variant} onClick={onClick} asChild={asChild} className="rounded-r-none">
        {children}
      </Button>
      <Menu>
        <MenuTrigger asChild>
          <Button variant={variant} size="icon" aria-label="More options" className="w-8 rounded-l-none border-l border-bg/20">
            <ChevronDown strokeWidth={1.5} />
          </Button>
        </MenuTrigger>
        <MenuContent>{menu}</MenuContent>
      </Menu>
    </div>
  );
}
