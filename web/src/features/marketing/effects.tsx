import { motion, useMotionValue, useSpring, useTransform } from "motion/react";
import { Fragment, useEffect, type CSSProperties } from "react";
import { cn } from "@/lib/cn";
import { useCanAnimate, useInView } from "./motion";

/** A faint 64px grid that fades out from the centre. Decorative. */
export function GridBackdrop({ className }: { className?: string }) {
  return <div aria-hidden className={cn("mk-grid pointer-events-none absolute inset-0", className)} />;
}

/** Counts up to `value` on a spring the first time it scrolls into view. Shows `value` at once when it cannot animate. */
export function NumberTicker({ value, className }: { value: number; className?: string }) {
  const canAnimate = useCanAnimate();
  const [ref, inView] = useInView<HTMLSpanElement>();
  const mv = useMotionValue(canAnimate ? 0 : value);
  const spring = useSpring(mv, { damping: 30, stiffness: 90, restDelta: 0.5 });
  const text = useTransform(canAnimate ? spring : mv, (v) => String(Math.round(v)));
  useEffect(() => {
    if (inView || !canAnimate) mv.set(value);
  }, [inView, canAnimate, value, mv]);
  return (
    <span ref={ref} className={cn("tabular-nums", className)} aria-label={String(value)}>
      <motion.span aria-hidden>{text}</motion.span>
    </span>
  );
}

/**
 * Splits text into words that rise out of a blur one after another. `lines` are rendered on separate lines; the accessible
 * text is the plain sentence. Renders plain text when it cannot animate.
 */
export function BlurText({ lines, delay = 0, className }: { lines: string[]; delay?: number; className?: string }) {
  const canAnimate = useCanAnimate();
  let k = 0;
  return (
    <span className={className}>
      {lines.map((line, li) => (
        <Fragment key={li}>
          {li > 0 && " "}
          <span className="block">
            {line.split(" ").map((w, wi) => {
              const i = k++;
              return (
                <Fragment key={wi}>
                  {wi > 0 && " "}
                  {canAnimate ? (
                    <motion.span
                      className="inline-block"
                      initial={{ opacity: 0, filter: "blur(10px)", y: 14 }}
                      animate={{ opacity: 1, filter: "blur(0px)", y: 0 }}
                      transition={{ duration: 0.8, ease: [0.22, 1, 0.36, 1], delay: delay / 1000 + i * 0.07 }}
                    >
                      {w}
                    </motion.span>
                  ) : w}
                </Fragment>
              );
            })}
          </span>
        </Fragment>
      ))}
    </span>
  );
}

/** `style` helper for the CSS entrance (`.mk-enter`) delay. */
export const enter = (ms: number) => ({ ["--enter" as string]: `${ms}ms` }) as CSSProperties;
