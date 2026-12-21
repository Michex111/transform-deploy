import { useRouter, useRouterState } from "@tanstack/react-router";
import type { AnchorHTMLAttributes, MouseEvent } from "react";

/** Is `href` the current page (`exact`) or a parent of it? Query strings are ignored. */
export function isActive(pathname: string, href: string, exact?: boolean) {
  const h = href.split("?")[0]!.replace(/\/$/, "") || "/";
  const p = pathname.replace(/\/$/, "") || "/";
  return exact ? p === h : p === h || p.startsWith(h + "/");
}

/**
 * A real link (`<a href>`, so middle-click and copy-link work) that navigates through the router. Navigation is by
 * string, which lets the nav registry build hrefs without the typed-route plumbing.
 */
export function NavLink({ href, exact, onClick, children, ...rest }: Omit<AnchorHTMLAttributes<HTMLAnchorElement>, "href"> & { href: string; exact?: boolean }) {
  const router = useRouter();
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  const active = isActive(pathname, href, exact);
  return (
    <a
      {...rest}
      href={href}
      aria-current={active ? "page" : undefined}
      data-active={active || undefined}
      onClick={(e: MouseEvent<HTMLAnchorElement>) => {
        onClick?.(e);
        if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
        e.preventDefault();
        router.history.push(href);
      }}
    >
      {children}
    </a>
  );
}
