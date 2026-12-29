import { useQuery, useQueryClient } from "@tanstack/react-query";
import { X } from "lucide-react";
import { useCallback, useRef } from "react";
import { said, type Channel } from "../api";
import { loadPage, send, usePending } from "../live";
import { Button, Problem, Waiting } from "../ui";
import { Composer } from "./Composer";
import { Log } from "./Log";
import { Row, Unsent } from "./Row";
import { useTeam } from "./context";
import { useSeen } from "./notices";

/** The side panel with one message and the replies to it. */
export function Thread({ channel, id, target, onFound, onClose }: { channel: Channel; id: string; target?: string; onFound: () => void; onClose: () => void }) {
  const { w, other } = useTeam();
  const qc = useQueryClient();
  const page = useQuery({ queryKey: ["thread", channel.id, id], queryFn: () => loadPage(`/channels/${channel.id}/threads/${id}`, (m) => m.id === id || m.thread_id === id), staleTime: Infinity });
  const waiting = usePending().filter((p) => p.thread_id === id);
  const list = page.data?.messages ?? [];
  const stick = useRef(true);
  useSeen(channel, id, list.at(-1)?.seq ?? 0);
  const post = useCallback((body: string, files: Parameters<typeof send>[2]["files"], client_id?: string) => send(qc, w.id, { channel_id: channel.id, thread_id: id, body, files }, client_id), [qc, w.id, channel.id, id]);
  const dm = channel.kind === "dm" ? other(channel) : null;
  return (
    <aside
      aria-label="Thread" onKeyDown={(e) => { if (e.key === "Escape" && !e.defaultPrevented && !(e.target as Element).closest("dialog")) onClose(); }}
      className="fixed inset-0 z-10 flex flex-col bg-paper lg:static lg:w-[26rem] lg:shrink-0 lg:border-l"
    >
      <header className="flex items-center gap-3 border-b px-3 py-2.5 sm:px-5">
        <div className="min-w-0 flex-1"><h2 className="font-display text-lg font-bold leading-tight">Thread</h2><p className="truncate text-sm text-soft">{dm ? `With ${dm.name}` : `In #${channel.name}`}</p></div>
        <button type="button" aria-label="Close the thread" onClick={onClose} className="rounded-lg p-1.5 text-soft hover:bg-nest hover:text-ink"><X size={20} /></button>
      </header>
      <Log top label="Messages in this thread" count={list.length} target={page.data && target} found={list.some((m) => m.id === target)} onFound={onFound} stick={stick}>
        {page.isPending && <Waiting what="Loading the thread" />}
        {page.error && <div className="p-6 text-center"><Problem>{said(page.error)}</Problem><Button className="mt-3" onClick={() => page.refetch()}>Try again</Button></div>}
        {page.data && (
          <>
            {list.slice(0, 1).map((m) => <Row key={m.id} m={m} />)}
            <div className="my-3 flex items-center gap-3 px-3 text-sm text-soft sm:px-5">{page.data.more ? "Newest replies" : list.length > 1 ? "Replies" : "No replies yet"}<span className="h-px flex-1 bg-line" /></div>
            {list.slice(1).map((m, i) => <Row key={m.id} m={m} before={i ? list[i] : { ...m, user_id: null, bot_id: null }} />)}
            {waiting.map((p) => <Unsent key={p.client_id} p={p} again={() => post(p.body, p.files, p.client_id)} />)}
          </>
        )}
      </Log>
      {page.data && <Composer channel={channel.id} placeholder={dm ? "Reply" : "Reply. Type @ to tag a teammate"} draftKey={`draft:${channel.id}:${id}`} onSend={(body, files) => { stick.current = true; post(body, files); }} />}
    </aside>
  );
}
