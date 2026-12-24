import { Check } from "lucide-react";
import { DropdownMenu } from "radix-ui";
import type { ComponentProps, ReactNode } from "react";
import { cn } from "@/lib/cn";

export const Menu = DropdownMenu.Root;
export const MenuTrigger = DropdownMenu.Trigger;
export const MenuGroup = DropdownMenu.Group;

/** 12px-radius popover with 6px padding; items inside are at least 36px, 6px radius. */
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
        "flex min-h-9 cursor-pointer select-none items-center justify-between gap-3 rounded-md px-2 py-1.5 outline-none data-[disabled]:cursor-default data-[disabled]:text-faint data-[highlighted]:bg-active [&_svg]:size-4 [&_svg]:text-muted",
        className,
      )}
      {...p}
    />
  );
}

/** A choice with an explanation: an icon, a title over one muted line, and a check on the chosen one. */
export function MenuOption({ icon, title, description, checked, ...p }: Omit<ComponentProps<typeof DropdownMenu.Item>, "children" | "title"> & { icon: ReactNode; title: string; description: string; checked?: boolean }) {
  return (
    <MenuItem {...p} aria-current={checked || undefined} className={cn("items-start gap-3 py-2.5", p.className)}>
      <span className="mt-px flex size-8 shrink-0 items-center justify-center rounded-md bg-[var(--ds-gray-100)] shadow-[0_0_0_1px_var(--ds-alpha-200)]">{icon}</span>
      <span className="min-w-0 flex-1">
        <span className="block font-medium leading-5">{title}</span>
        <span className="block text-[13px] leading-[18px] text-muted">{description}</span>
      </span>
      <Check aria-hidden className={cn("mt-2 shrink-0 !text-fg", !checked && "invisible")} strokeWidth={1.5} />
    </MenuItem>
  );
}

export function MenuSeparator({ className, ...p }: ComponentProps<typeof DropdownMenu.Separator>) {
  return <DropdownMenu.Separator className={cn("-mx-1.5 my-1.5 h-px bg-line", className)} {...p} />;
}

export function MenuLabel({ className, ...p }: ComponentProps<typeof DropdownMenu.Label>) {
  return <DropdownMenu.Label className={cn("px-2 py-1.5 text-xs text-muted", className)} {...p} />;
}
