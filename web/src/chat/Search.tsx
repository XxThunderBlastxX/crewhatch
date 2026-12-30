import { useInfiniteQuery } from "@tanstack/react-query";
import { FileText } from "lucide-react";
import { useEffect, useState } from "react";
import { call, said, type FileInfo, type Found } from "../api";
import { Button, Dialog, Egg, Face, Problem } from "../ui";
import { size } from "./Files";
import { useTeam } from "./context";

const when = new Intl.DateTimeFormat(undefined, { year: "numeric", month: "short", day: "numeric" });
type Results = { messages: Found[]; files: (FileInfo & { thread_id: string | null; sent_at: string })[]; more: boolean };

export function Search({ current, onClose }: { current: string; onClose: () => void }) {
  const { w, bot, person, role, other, go } = useTeam();
  const [text, setText] = useState("");
  const [here, setHere] = useState(false);
  const [q, setQ] = useState("");
  useEffect(() => { const t = setTimeout(() => setQ(text.trim()), 250); return () => clearTimeout(t); }, [text]);
  const r = useInfiniteQuery({
    queryKey: ["search", w.id, q, here && current], enabled: q.length > 0, staleTime: 0, gcTime: 0, initialPageParam: 0,
    queryFn: ({ pageParam }) => call<Results>("GET", `/workspaces/${w.id}/search?${new URLSearchParams({ q, ...(here && { channel: current }), ...(pageParam && { before: String(pageParam) }) })}`),
    getNextPageParam: (p) => (p.more ? p.messages.at(-1)!.cursor : undefined),
  });
  const messages = r.data?.pages.flatMap((p) => p.messages) ?? [];
  const files = r.data?.pages[0]?.files ?? [];
  const place = (id: string) => { const c = w.channels.find((x) => x.id === id); return !c ? "" : c.kind === "channel" ? `#${c.name}` : `your chat with ${other(c).name}`; };
  const jump = (channel: string, thread: string | null, message: string) => { onClose(); go(channel, thread, message); };
  return (
    <Dialog title="Search" onClose={onClose} wide>
      <input type="search" className="field" aria-label="Search messages and files" placeholder="Words in messages, or a file's name" data-focus maxLength={200} value={text} onChange={(e) => setText(e.target.value)} />
      {current && <label className="mt-2 inline-flex items-center gap-2"><input type="checkbox" className="accent-(--leaf)" checked={here} onChange={(e) => setHere(e.target.checked)} />Only in {place(current)}</label>}
      <Problem>{r.error && said(r.error)}</Problem>
      <div aria-live="polite">{r.isSuccess && q && !messages.length && !files.length && <p className="mt-4">Nothing has all of those words. Try fewer, or part of a word.</p>}</div>
      {files.length > 0 && (
        <section className="mt-4" aria-label="Files">
          <h3 className="font-semibold">Files</h3>
          <ul className="mt-2 divide-y rounded-xl border">
            {files.map((f) => (
              <li key={f.id}>
                <button type="button" onClick={() => jump(f.channel_id, f.thread_id, f.message_id!)} className="flex w-full items-center gap-3 p-3 text-left hover:bg-nest">
                  <FileText size={20} className="shrink-0 text-leaf" />
                  <span className="min-w-0 flex-1"><span className="block truncate font-medium"><Marked text={f.name} q={q} /></span><span className="text-sm text-soft">{size(f.size)}, from {person(f.user_id)?.name ?? "someone who left"} in {place(f.channel_id)}, {when.format(new Date(f.sent_at))}</span></span>
                </button>
              </li>
            ))}
          </ul>
        </section>
      )}
      {messages.length > 0 && (
        <section className="mt-4" aria-label="Messages">
          <h3 className="font-semibold">Messages</h3>
          <ul className="mt-2 divide-y rounded-xl border">
            {messages.map((m) => {
              const b = bot(m.bot_id);
              const name = b?.name ?? person(m.user_id)?.name ?? "Someone who left";
              return (
                <li key={m.id}>
                  <button type="button" onClick={() => jump(m.channel_id, m.thread_id, m.id)} className="flex w-full items-start gap-3 p-3 text-left hover:bg-nest">
                    <span className="w-8 shrink-0">{b ? <Egg color={role(b)?.color ?? ""} size={34} className="mx-auto" /> : <Face name={name} size={30} />}</span>
                    <span className="min-w-0 flex-1">
                      <span className="flex flex-wrap items-baseline justify-between gap-x-3"><b>{name}</b><span className="text-sm text-soft">{place(m.channel_id)}{m.thread_id && ", in a thread"}, {when.format(new Date(m.at))}</span></span>
                      <span className="line-clamp-3 wrap-anywhere"><Marked text={m.text} q={q} /></span>
                    </span>
                  </button>
                </li>
              );
            })}
          </ul>
        </section>
      )}
      {r.hasNextPage && <Button className="mt-3" disabled={r.isFetchingNextPage} onClick={() => r.fetchNextPage()}>Show older</Button>}
    </Dialog>
  );
}

function Marked({ text, q }: { text: string; q: string }) {
  const words = q.split(/\s+/).filter(Boolean).map((x) => x.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"));
  if (!words.length) return text;
  return text.split(new RegExp(`(${words.join("|")})`, "giu")).map((part, i) => (i % 2 ? <mark key={i} className="rounded bg-leaf-wash font-semibold text-ink">{part}</mark> : part));
}
