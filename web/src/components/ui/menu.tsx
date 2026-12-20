import { DropdownMenu } from "radix-ui";
import type { ComponentProps } from "react";
import { cn } from "@/lib/cn";

export const Menu = DropdownMenu.Root;
export const MenuTrigger = DropdownMenu.Trigger;
export const MenuGroup = DropdownMenu.Group;

/** 12px-radius popover with 6px padding; items inside are 36px, 6px radius. */
export function MenuContent({ className, align = "end", sideOffset = 6, ...p }: ComponentProps<typeof DropdownMenu.Content>) {
  return (
    <DropdownMenu.Portal>
      <DropdownMenu.Content
        align={align}
        sideOffset={sideOffset}
        className={cn("td-pop z-50 min-w-52 rounded-lg bg-surface p-1.5 shadow-popover outline-none", className)}
        {...p}
      />
    </DropdownMenu.Portal>
  );
}

export function MenuItem({ className, ...p }: ComponentProps<typeof DropdownMenu.Item>) {
  return (
    <DropdownMenu.Item
      className={cn(
        "flex h-9 cursor-pointer select-none items-center justify-between gap-3 rounded-md px-2 outline-none data-[disabled]:cursor-default data-[disabled]:text-faint data-[highlighted]:bg-active [&_svg]:size-4 [&_svg]:text-muted",
        className,
      )}
      {...p}
    />
  );
}

export function MenuSeparator({ className, ...p }: ComponentProps<typeof DropdownMenu.Separator>) {
  return <DropdownMenu.Separator className={cn("-mx-1.5 my-1.5 h-px bg-line", className)} {...p} />;
}

export function MenuLabel({ className, ...p }: ComponentProps<typeof DropdownMenu.Label>) {
  return <DropdownMenu.Label className={cn("px-2 py-1.5 text-xs text-muted", className)} {...p} />;
}
