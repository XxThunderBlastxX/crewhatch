import { X } from "lucide-react";
import { useEffect, useId, useRef, type ButtonHTMLAttributes, type InputHTMLAttributes, type ReactNode } from "react";

const hues: Record<string, string> = {
  amber: "#f5b729", blue: "#7fb4f0", green: "#7ccf9f", pink: "#f3a3c4", coral: "#f7977a", violet: "#b9a3f2", teal: "#6fcbc6",
};

/** Every bot is an egg. It hatches when it joins the team. */
export function Egg({ color, size = 36, hatched = true, className = "" }: { color: string; size?: number; hatched?: boolean; className?: string }) {
  const fill = hues[color] ?? hues.amber;
  const id = useId();
  return (
    <svg viewBox="0 -8 48 64" height={size} width={size * 0.75} className={`shrink-0 overflow-visible ${hatched ? "hatched" : ""} ${className}`} aria-hidden>
      <clipPath id={id}><path d="M0 60V31l5 0 7-6 6 6 6-6 6 6 6-6 7 6h5v29Z" /></clipPath>
      <path clipPath={`url(#${id})`} d="M24 3C13 3 5 19 5 32c0 12 8 21 19 21s19-9 19-21C43 19 35 3 24 3Z" fill={fill} />
      <g className="face" fill="#1c2420"><circle cx="18" cy="39" r="2.7" /><circle cx="30" cy="39" r="2.7" /><path d="M22 43.5h4l-2 2.6Z" /></g>
      <path className="cap" d="M5.1 31C5.600 18.300 13.300 3 24 3s18.400 15.300 18.900 28l-6.900-6-6 6-6-6-6 6-6-6Z" fill={fill} stroke="#1c2420" strokeOpacity={hatched ? 0.25 : 0} strokeWidth="1" />
    </svg>
  );
}

export function Face({ name, size = 36 }: { name: string; size?: number }) {
  const letters = name.split(" ").filter(Boolean).slice(0, 2).map((w) => [...w][0]).join("").toUpperCase();
  let n = 0;
  for (const c of name) n = (n * 31 + c.codePointAt(0)!) % 360;
  return (
    <span
      aria-hidden
      className="grid shrink-0 place-items-center rounded-full font-semibold text-white"
      style={{ width: size, height: size, fontSize: size * 0.38, background: `oklch(0.52 0.09 ${n})` }}
    >
      {letters}
    </span>
  );
}

type ButtonProps = ButtonHTMLAttributes<HTMLButtonElement> & { look?: "main" | "plain" | "quiet" | "danger" };

export function Button({ look = "plain", className = "", ...p }: ButtonProps) {
  const looks = {
    main: "bg-yolk text-yolk-ink hover:brightness-95 font-semibold",
    plain: "border bg-raised hover:bg-nest font-medium",
    quiet: "text-soft hover:text-ink hover:bg-nest font-medium",
    danger: "border text-alarm hover:bg-nest font-medium",
  };
  return <button type="button" className={`inline-flex items-center justify-center gap-2 rounded-[10px] px-3.5 py-2 disabled:opacity-50 ${looks[look]} ${className}`} {...p} />;
}

export function Field({ label, hint, ...p }: InputHTMLAttributes<HTMLInputElement> & { label: string; hint?: string }) {
  const id = useId();
  return (
    <div>
      <label htmlFor={id} className="mb-1 block font-medium">{label}</label>
      <input id={id} className="field" aria-describedby={hint ? id + "h" : undefined} {...p} />
      {hint && <p id={id + "h"} className="mt-1 text-sm text-soft">{hint}</p>}
    </div>
  );
}

export function Problem({ children }: { children: ReactNode }) {
  return children ? <p role="alert" className="text-alarm">{children}</p> : null;
}

/** Uses the browser's own dialog, which keeps focus inside and closes on Escape. */
export function Dialog({ title, onClose, children, wide }: { title: string; onClose: () => void; children: ReactNode; wide?: boolean }) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const d = ref.current!;
    if (d.open) return;
    d.showModal();
    // autoFocus runs before the dialog is open, so the first field asks this way.
    d.querySelector<HTMLElement>("[data-focus]")?.focus();
  }, []);
  return (
    <dialog
      ref={ref}
      aria-label={title}
      onClose={onClose}
      onClick={(e) => e.target === e.currentTarget && ref.current!.close()}
      className={`m-auto max-h-[88dvh] w-[calc(100vw-2rem)] overflow-y-auto rounded-2xl bg-paper p-0 text-ink shadow-2xl ${wide ? "max-w-2xl" : "max-w-lg"}`}
    >
      <div className="p-5 sm:p-6">
        <div className="mb-4 flex items-start justify-between gap-4">
          <h2 className="font-display text-xl font-bold">{title}</h2>
          <button type="button" aria-label="Close" onClick={() => ref.current!.close()} className="-m-1 rounded-lg p-1 text-soft hover:bg-nest hover:text-ink"><X size={20} /></button>
        </div>
        {children}
      </div>
    </dialog>
  );
}

export function Wordmark() {
  return (
    <span className="inline-flex items-center gap-2 font-display text-xl font-bold tracking-tight">
      <Egg color="amber" size={30} /> Crewhatch
    </span>
  );
}

export function Waiting({ what }: { what: string }) {
  return <div role="status" className="grid h-full place-items-center p-8 text-soft">{what}</div>;
}
