import { X } from "lucide-react";
import { useEffect, useId, useRef, type ButtonHTMLAttributes, type InputHTMLAttributes, type ReactNode } from "react";
import { Mark } from "./looks";

export function Face({ name, size = 36 }: { name: string; size?: number }) {
  const letters = name.split(" ").filter(Boolean).slice(0, 2).map((w) => [...w][0]).join("").toUpperCase();
  let n = 0;
  for (const c of name) n = (n * 31 + c.codePointAt(0)!) % 360;
  return (
    <span
      aria-hidden
      className="grid shrink-0 place-items-center rounded-full font-semibold text-white"
      style={{ width: size, height: size, fontSize: size * 0.38, background: `oklch(0.47 0.08 ${n})` }}
    >
      {letters}
    </span>
  );
}

type ButtonProps = ButtonHTMLAttributes<HTMLButtonElement> & { look?: "main" | "plain" | "quiet" | "danger" };

export function Button({ look = "plain", className = "", ...p }: ButtonProps) {
  const looks = {
    main: "bg-ink text-void hover:bg-ink/85 font-semibold",
    plain: "border bg-raised hover:bg-nest font-medium",
    quiet: "text-soft hover:text-ink hover:bg-nest font-medium",
    danger: "border text-alarm hover:bg-nest font-medium",
  };
  return <button type="button" className={`inline-flex items-center justify-center gap-2 rounded-full px-4 py-2 transition-colors disabled:opacity-40 ${looks[look]} ${className}`} {...p} />;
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
export function Dialog({ title, onClose, children, wide, high }: { title: string; onClose: () => void; children: ReactNode; wide?: boolean; /** Stays near the top, for one that grows while you type. */ high?: boolean }) {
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
      className={`m-auto ${high ? "mt-[9dvh] max-h-[82dvh]" : "max-h-[88dvh]"} w-[calc(100vw-2rem)] overflow-y-auto rounded-3xl border bg-paper p-0 text-ink shadow-2xl ${wide ? "max-w-2xl" : "max-w-lg"}`}
    >
      <div className="p-5 sm:p-6">
        <div className="mb-4 flex items-start justify-between gap-4">
          <h2 className="text-xl font-bold">{title}</h2>
          <button type="button" aria-label="Close" onClick={() => ref.current!.close()} className="icon -mr-1.5 -mt-1"><X size={20} /></button>
        </div>
        {children}
      </div>
    </dialog>
  );
}

export function Wordmark() {
  return (
    <span className="inline-flex items-center gap-2.5 text-xl font-bold tracking-tight">
      <Mark size={32} /> Crewhatch
    </span>
  );
}

export function Waiting({ what }: { what: string }) {
  return <div role="status" className="grid h-full place-items-center p-8 text-soft">{what}</div>;
}

/** A small menu under a button. The browser closes it on Escape or a click elsewhere. */
export function Menu({ id, className = "", children }: { id: string; className?: string; children: ReactNode }) {
  return <div id={id} popover="auto" onClick={(e) => (e.target as Element).closest("button") && e.currentTarget.hidePopover()} className={`inset-auto w-64 rounded-2xl border bg-raised p-1.5 text-ink shadow-2xl ${className}`}>{children}</div>;
}
