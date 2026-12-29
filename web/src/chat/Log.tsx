import { useMutation } from "@tanstack/react-query";
import { ArrowDown } from "lucide-react";
import { useCallback, useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { Button, Problem } from "../ui";

/** A scrolling list of messages, for a channel or a thread. */
export function Log({ label, count, older, target, found, onFound, stick, top, children }: {
  label: string; count: number; children: ReactNode;
  /** Loads earlier messages. Missing when there are none. */
  older?: (many: boolean) => Promise<void>;
  /** A message to jump to, and whether it is loaded yet. */
  target?: string; found: boolean; onFound: () => void;
  stick: React.RefObject<boolean>;
  /** Starts at the top while there is room, instead of sitting at the bottom. */
  top?: boolean;
}) {
  const box = useRef<HTMLDivElement>(null);
  const lastTop = useRef(0);
  const [away, setAway] = useState(false);
  const down = useCallback(() => { box.current?.scrollTo({ top: box.current.scrollHeight }); }, []);
  // Follows new text while you're at the bottom, and never pulls you down
  // while you're reading something older.
  const inner = useCallback((el: HTMLDivElement | null) => {
    if (!el) return;
    const o = new ResizeObserver(() => { if (stick.current) down(); });
    o.observe(el);
    if (box.current) o.observe(box.current);
    return () => o.disconnect();
  }, [down, stick]);

  // What you were looking at stays in place when older messages arrive above.
  const height = useRef<number | null>(null);
  const load = useMutation({
    mutationFn: async (many: boolean) => {
      height.current = box.current!.scrollHeight - box.current!.scrollTop;
      await older!(many);
    },
    onError: () => { height.current = null; },
  });
  useLayoutEffect(() => {
    if (height.current !== null) { box.current!.scrollTop = box.current!.scrollHeight - height.current; height.current = null; }
  }, [count]);

  const tries = useRef({ target: "", n: 0 });
  const [lost, setLost] = useState(false);
  useEffect(() => {
    if (!target) return;
    if (tries.current.target !== target) { tries.current = { target, n: 0 }; setLost(false); }
    if (found) {
      const b = box.current!;
      const el = b.querySelector<HTMLElement>(`[data-id="${CSS.escape(target)}"]`);
      el?.scrollIntoView({ block: "center" });
      stick.current = b.scrollHeight - b.scrollTop - b.clientHeight < 60;
      setAway(!stick.current);
      el?.animate([{ background: "var(--leaf-wash)" }, { background: "var(--leaf-wash)", offset: 0.6 }, { background: "transparent" }], 2500);
      onFound();
    } else if (older && !load.isPending && !load.isError && tries.current.n < 25) {
      tries.current.n++;
      load.mutate(true);
    } else if (!load.isPending && count) {
      setLost(true);
      onFound();
    }
  }, [target, found, count, older, load, onFound, stick]);

  return (
    <div className="relative min-h-0 flex-1">
      <div
        ref={box} tabIndex={0} role="log" aria-label={label} className="h-full overflow-y-auto overscroll-contain"
        onScroll={(e) => {
          const el = e.currentTarget;
          // A tall message can arrive between a scroll and its event, so only
          // moving up counts as leaving the bottom.
          if (el.scrollHeight - el.scrollTop - el.clientHeight < 60) stick.current = true;
          else if (el.scrollTop < lastTop.current) stick.current = false;
          lastTop.current = el.scrollTop;
          setAway(!stick.current);
        }}
      >
        <div ref={inner} className={`flex min-h-full flex-col py-4 ${top ? "" : "justify-end"}`}>
          {older && <div className="pb-3 text-center"><Button look="quiet" disabled={load.isPending} onClick={() => load.mutate(false)}>Show older messages</Button></div>}
          <Problem>{load.error?.message}</Problem>
          {children}
        </div>
      </div>
      {lost && <p role="status" className="absolute inset-x-3 top-3 rounded-xl border bg-raised px-3 py-2 text-center text-sm shadow-lg">That message is too far back to jump to, or it's gone.</p>}
      {away && <button type="button" onClick={() => { stick.current = true; down(); }} className="absolute bottom-3 left-1/2 inline-flex -translate-x-1/2 items-center gap-1.5 rounded-full border bg-raised px-3 py-1.5 text-sm font-medium shadow-lg"><ArrowDown size={15} />Newest</button>}
    </div>
  );
}
