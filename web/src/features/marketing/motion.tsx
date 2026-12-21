import { useCallback, useEffect, useRef, useState, type CSSProperties, type ElementType, type ReactNode } from "react";

/**
 * Motion helpers for the marketing pages. Everything here degrades to "already there": under prefers-reduced-motion, in a
 * browser without IntersectionObserver (and in jsdom) an element counts as in view at once and nothing is animated.
 */
export const prefersReducedMotion = () => typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;

export function useReducedMotion(): boolean {
  const [reduced, setReduced] = useState(prefersReducedMotion);
  useEffect(() => {
    if (typeof matchMedia !== "function") return;
    const m = matchMedia("(prefers-reduced-motion: reduce)");
    const on = () => setReduced(m.matches);
    m.addEventListener?.("change", on);
    return () => m.removeEventListener?.("change", on);
  }, []);
  return reduced;
}

/** True when scripted animation should play: a browser with IntersectionObserver and no reduced-motion preference. */
export function useCanAnimate(): boolean {
  const reduced = useReducedMotion();
  return !reduced && typeof IntersectionObserver !== "undefined";
}

/** `[ref, inView]`: true once the element enters the viewport. `once` keeps it true afterwards; otherwise it follows the viewport (to pause loops). */
export function useInView<T extends Element>(opts: { once?: boolean; margin?: string } = {}): [(el: T | null) => void, boolean] {
  const { once = true, margin = "0px 0px -10% 0px" } = opts;
  const noObserver = typeof IntersectionObserver === "undefined" || prefersReducedMotion();
  const [inView, setInView] = useState(noObserver);
  const obs = useRef<IntersectionObserver | null>(null);
  const ref = useCallback(
    (el: T | null) => {
      obs.current?.disconnect();
      obs.current = null;
      if (!el || noObserver) return;
      const io = new IntersectionObserver(
        (entries) => {
          for (const e of entries) {
            if (e.isIntersecting) {
              setInView(true);
              if (once) io.disconnect();
            } else if (!once) setInView(false);
          }
        },
        { rootMargin: margin },
      );
      io.observe(el);
      obs.current = io;
    },
    [noObserver, once, margin],
  );
  useEffect(() => () => obs.current?.disconnect(), []);
  return [ref, inView];
}

/** Fades and lifts its children into place the first time they scroll into view. `delay` (ms) staggers siblings: use `stagger(i)`. */
export const stagger = (i: number, step = 60) => i * step;

export function Reveal({ children, delay = 0, as, className, style }: { children: ReactNode; delay?: number; as?: ElementType; className?: string; style?: CSSProperties }) {
  const [ref, inView] = useInView<HTMLElement>();
  const Tag = (as ?? "div") as ElementType;
  return (
    <Tag ref={ref} data-reveal data-in={inView} className={className} style={{ ...style, "--reveal-delay": `${delay}ms` } as CSSProperties}>
      {children}
    </Tag>
  );
}

/** Tweens a number to `target` over `ms` (ease-out). Returns the target at once under reduced motion. */
export function useCountTo(target: number, ms = 400): number {
  const canAnimate = useCanAnimate();
  const [shown, setShown] = useState(target);
  const from = useRef(target);
  useEffect(() => {
    if (!canAnimate || ms <= 0 || typeof requestAnimationFrame !== "function") {
      from.current = target;
      setShown(target);
      return;
    }
    const start = performance.now();
    const a = from.current;
    let raf = 0;
    const tick = (now: number) => {
      const t = Math.min(1, (now - start) / ms);
      const v = a + (target - a) * (1 - Math.pow(1 - t, 3));
      from.current = v;
      setShown(v);
      if (t < 1) raf = requestAnimationFrame(tick);
    };
    raf = requestAnimationFrame(tick);
    return () => cancelAnimationFrame(raf);
  }, [target, ms, canAnimate]);
  return shown;
}

/**
 * Steps through `steps` ([name, ms] pairs) in a loop while `run` is true; returns the current step's name. When `run` is
 * false (off screen, reduced motion, jsdom) it returns `still`, the finished state.
 */
export function usePhaseLoop<P extends string>(steps: readonly (readonly [P, number])[], run: boolean, still: P): P {
  const [i, setI] = useState(0);
  useEffect(() => {
    if (!run) return;
    const t = setTimeout(() => setI((x) => (x + 1) % steps.length), steps[i]![1]);
    return () => clearTimeout(t);
  }, [i, run, steps]);
  return run ? steps[i]![0] : still;
}

/** Pointer-follow spotlight for cards: writes --x / --y (px) on the element. */
export function spotlight(e: { currentTarget: HTMLElement; clientX: number; clientY: number }) {
  const r = e.currentTarget.getBoundingClientRect();
  e.currentTarget.style.setProperty("--x", `${e.clientX - r.left}px`);
  e.currentTarget.style.setProperty("--y", `${e.clientY - r.top}px`);
}

/** Sets the tab title and meta description for a page (restores nothing: the next page sets its own). */
export function usePageMeta(title: string, description?: string) {
  useEffect(() => {
    document.title = title === "Transform" ? title : `${title} · Transform`;
    if (description !== undefined) {
      let m = document.head.querySelector<HTMLMetaElement>('meta[name="description"]');
      if (!m) {
        m = document.createElement("meta");
        m.name = "description";
        document.head.appendChild(m);
      }
      m.content = description;
    }
  }, [title, description]);
}
