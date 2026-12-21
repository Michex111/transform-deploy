import { cva, type VariantProps } from "class-variance-authority";
import { Slot } from "radix-ui";
import type { ButtonHTMLAttributes } from "react";
import { cn } from "@/lib/cn";

// Primary is inverted (light on dark), secondary is a ringed surface, ghost is bare: as on the reference dashboard.
export const buttonVariants = cva(
  "inline-flex shrink-0 items-center justify-center gap-2 whitespace-nowrap rounded-md font-medium tracking-[var(--tracking-ui)] transition-colors disabled:pointer-events-none disabled:opacity-50 [&_svg]:size-4",
  {
    variants: {
      variant: {
        primary: "bg-fg text-bg hover:bg-fg/85",
        secondary: "bg-surface text-fg shadow-[0_0_0_1px_var(--ds-alpha-400)] hover:bg-hover",
        ghost: "text-fg hover:bg-hover",
        danger: "bg-red text-white hover:bg-red/90",
      },
      size: {
        sm: "h-7 px-2 text-[13px]",
        md: "h-8 px-3 text-sm",
        lg: "h-9 px-4 text-sm",
        icon: "size-8",
      },
    },
    defaultVariants: { variant: "secondary", size: "md" },
  },
);

type Props = ButtonHTMLAttributes<HTMLButtonElement> &
  VariantProps<typeof buttonVariants> & { asChild?: boolean };

export function Button({ className, variant, size, asChild, ...props }: Props) {
  const Comp = asChild ? Slot.Root : "button";
  return <Comp className={cn(buttonVariants({ variant, size }), className)} {...props} />;
}
