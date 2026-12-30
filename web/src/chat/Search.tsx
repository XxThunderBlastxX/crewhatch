import { useInfiniteQuery } from "@tanstack/react-query";
import { FileText, Hash, Lock } from "lucide-react";
import { useEffect, useState, type ReactNode } from "react";
import { call, said, type FileInfo, type Found } from "../api";
import { Hatchling } from "../looks";
import { Button, Dialog, Face, Problem } from "../ui";
import { size } from "./Files";
import type { Place } from "./Sidebar";
import { useOpenChat, useTeam } from "./context";

const when = new Intl.DateTimeFormat(undefined, { year: "numeric", month: "short", day: "numeric" });
type Results = { messages: Found[]; files: (FileInfo & { thread_id: string | null; sent_at: string })[]; more: boolean };

export function Search({ current, places, onClose }: { current: string; places: Place[]; onClose: () => void }) {
  const { w, me, bot, person, role, other, go, guest } = useTeam();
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
  const chat = useOpenChat((c) => { onClose(); go(c); });
  const want = text.trim().toLowerCase();
  type Jump = { key: string; name: string; what?: string; icon: ReactNode; go: () => void };
  const all: Jump[] = [
    ...w.channels.filter((c) => c.kind === "channel").map((c) => ({ key: c.id, name: c.name, what: c.topic, icon: c.private ? <Lock size={16} /> : <Hash size={17} />, go: () => { onClose(); go(c.id); } })),
    ...(guest ? [] : w.bots.map((b) => ({ key: b.id, name: b.name, what: role(b)?.title, icon: <Hatchling role={role(b)} size={26} />, go: () => chat.mutate({ bot_id: b.id }) }))),
    ...(guest ? [] : w.members.filter((m) => m.id !== me.id && m.role !== "guest").map((m) => ({ key: m.id, name: m.name, icon: <Face name={m.name} size={24} />, go: () => chat.mutate({ user_id: m.id }) }))),
    ...places.map((p) => ({ key: p.name, name: p.name, icon: <p.icon size={17} />, go: () => { onClose(); p.go(); } })),
  ];
  // A name that starts with it comes first, then one that holds it, then a description.
  const rank = (j: Jump) => { const at = j.name.toLowerCase().indexOf(want); return at === 0 ? 0 : at > 0 ? 1 : want && j.what?.toLowerCase().includes(want) ? 2 : 3; };
  const jumps = all.filter((j) => rank(j) < 3).sort((a, b) => rank(a) - rank(b)).slice(0, want ? 5 : 8);
  // The arrow keys walk through everything that was found.
  const walk = (e: React.KeyboardEvent) => {
    if (e.key !== "ArrowDown" && e.key !== "ArrowUp") return;
    const stops = [...e.currentTarget.querySelectorAll<HTMLElement>("input[type=search], li button")];
    const to = stops[stops.indexOf(document.activeElement as HTMLElement) + (e.key === "ArrowDown" ? 1 : -1)];
    if (to) { e.preventDefault(); to.focus(); }
  };
  return (
    <Dialog title="Search or jump to" onClose={onClose} wide high>
      <div onKeyDown={walk}>
      <input type="search" className="field" aria-label="Search messages and files" placeholder="A chat, words in messages, or a file's name" data-focus maxLength={200} value={text} onChange={(e) => setText(e.target.value)} onKeyDown={(e) => { if (e.key === "Enter" && !e.nativeEvent.isComposing) { e.preventDefault(); jumps[0]?.go(); } }} />
      {jumps.length > 0 && (
        <section className="mt-3" aria-label="Jump to">
          <ul>
            {jumps.map((j, i) => (
              <li key={j.key}>
                <button type="button" disabled={chat.isPending} onClick={j.go} className="flex w-full items-center gap-3 rounded-xl px-3 py-2 text-left hover:bg-nest">
                  <span className="grid w-7 shrink-0 place-items-center text-soft">{j.icon}</span><span className="shrink-0 font-medium">{j.name}</span><span className="min-w-0 flex-1 truncate text-sm text-soft">{j.what}</span>
                  {i === 0 && want && <kbd className="font-sans text-[13px] text-soft pointer-coarse:hidden">Enter</kbd>}
                </button>
              </li>
            ))}
          </ul>
          <Problem>{chat.error && said(chat.error)}</Problem>
        </section>
      )}
      {current && want && <label className="mt-3 inline-flex items-center gap-2"><input type="checkbox" checked={here} onChange={(e) => setHere(e.target.checked)} />Only in {place(current)}</label>}
      <Problem>{r.error && said(r.error)}</Problem>
      <div aria-live="polite">{r.isSuccess && q && !messages.length && !files.length && <p className="mt-4 text-soft">No message or file has all of those words. Try fewer, or part of a word.</p>}</div>
      {files.length > 0 && (
        <section className="mt-4" aria-label="Files">
          <h3 className="font-semibold">Files</h3>
          <ul className="mt-2 divide-y rounded-xl border">
            {files.map((f) => (
              <li key={f.id}>
                <button type="button" onClick={() => jump(f.channel_id, f.thread_id, f.message_id!)} className="flex w-full items-center gap-3 p-3 text-left hover:bg-nest">
                  <FileText size={20} className="shrink-0 text-soft" />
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
                    <span className="w-8 shrink-0">{b ? <Hatchling role={role(b)} size={34} className="mx-auto" /> : <Face name={name} size={30} />}</span>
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
      </div>
    </Dialog>
  );
}

function Marked({ text, q }: { text: string; q: string }) {
  const words = q.split(/\s+/).filter(Boolean).map((x) => x.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"));
  if (!words.length) return text;
  return text.split(new RegExp(`(${words.join("|")})`, "giu")).map((part, i) => (i % 2 ? <mark key={i} className="rounded bg-yolk-wash font-semibold text-yolk">{part}</mark> : part));
}
