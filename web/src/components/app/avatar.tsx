const initials = (s: string) => s.split(/[\s._-]+/).filter(Boolean).slice(0, 2).map((p) => p[0]!.toUpperCase()).join("");

export function Avatar({ name, size = 20 }: { name: string; size?: number }) {
  return (
    <span aria-hidden style={{ width: size, height: size, fontSize: size * 0.45 }} className="inline-flex shrink-0 items-center justify-center rounded-full bg-gradient-to-br from-[var(--ds-blue-700)] to-[var(--ds-purple-700)] font-semibold text-white">
      {initials(name)}
    </span>
  );
}
