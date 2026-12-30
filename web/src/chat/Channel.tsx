import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Hash, Lock, Menu, Users } from "lucide-react";
import { useCallback, useRef, useState } from "react";
import { call, said, type Channel } from "../api";
import { loadPage, merge, send, useBusy, usePending, type Page } from "../live";
import { Hatchling } from "../looks";
import { Button, Face, Problem, Waiting } from "../ui";
import { Composer, type Insert } from "./Composer";
import { JobDialog } from "./JobDialog";
import { Log } from "./Log";
import { ChannelPeople } from "./People";
import { Row, Unsent } from "./Row";
import { Thread } from "./Thread";
import { useTeam } from "./context";
import { BotInfo, Computers } from "./dialogs";
import { useSeen, useWide } from "./notices";

export function ChannelView({ channel, thread, target, onOpen, onMenu }: {
  channel: Channel; onMenu: () => void;
  /** The thread that is open beside it, and a message to jump to. */
  thread?: string; target?: string; onOpen: (thread?: string) => void;
}) {
  const { w, role, other, guest, admin, inside } = useTeam();
  const qc = useQueryClient();
  const [dialog, setDialog] = useState<"job" | "computers" | "bot" | "people" | null>(null);
  const page = useQuery({ queryKey: ["messages", channel.id], queryFn: () => loadPage(`/channels/${channel.id}/messages`, (m) => m.channel_id === channel.id && !m.thread_id), staleTime: Infinity });
  const waiting = usePending().filter((p) => p.channel_id === channel.id && !p.thread_id);
  const list = page.data?.messages ?? [];
  const top = list.at(-1)?.seq ?? 0;

  const stick = useRef(true);
  const insert = useRef<Insert>(() => {});
  const busy = useBusy();
  const covered = !useWide() && !!thread;
  useSeen(channel, null, top, covered);
  const older = useCallback(async (many: boolean) => {
    const now = qc.getQueryData<Page>(["messages", channel.id])!;
    const p = await call<Page>("GET", `/channels/${channel.id}/messages?before=${now.messages[0]!.seq}${many ? "&limit=200" : ""}`);
    qc.setQueryData<Page>(["messages", channel.id], (now) => now && { ...merge({ ...now, more: false }, p.messages), last_rev: now.last_rev, more: p.more });
  }, [qc, channel.id]);
  const onFound = useCallback(() => onOpen(thread), [onOpen, thread]);

  const dm = channel.kind === "dm" ? other(channel) : null;
  const people = inside(channel);
  const guests = dm ? [] : people.filter((m) => m.role === "guest");
  const coder = !guest && w.bots.some((b) => role(b)?.needs.includes("coding_agent"));
  const title = dm ? dm.name : channel.name;
  return (
    <div className="flex min-h-0 flex-1">
    <main inert={covered} className="flex min-h-0 min-w-0 flex-1 flex-col">
      <header className="flex items-center gap-3 border-b min-h-14 px-3 py-2 sm:px-5">
        <button type="button" aria-label="Open the team menu" onClick={onMenu} className="icon -ml-1 md:hidden"><Menu size={20} /></button>
        {dm ? (dm.bot ? <Hatchling role={role(dm.bot)} size={36} mood={busy.get(dm.bot.id)} /> : <Face name={dm.name} size={30} />) : channel.private ? <Lock size={18} className="shrink-0 text-soft" aria-label="Private channel" /> : <Hash size={20} className="shrink-0 text-soft" />}
        <div className="min-w-0 flex-1">
          <h2 className="truncate text-lg font-bold leading-tight">{title}</h2>
          <p className="truncate text-sm text-soft">{dm ? <span className="inline-flex items-center gap-1"><Lock size={12} />{dm.bot ? `${{ working: "Working. ", asking: "Needs a yes. ", idle: "" }[busy.get(dm.bot.id) ?? "idle"]}Private between you and ${dm.name}` : "Private between the two of you"}</span> : <>{guests.length > 0 && !guest && <b className="font-semibold text-ink">{guests.length === 1 ? `${guests[0]!.name} is a guest here` : `${guests.length} guests read this`}{channel.topic && ". "}</b>}{channel.topic}</>}</p>
        </div>
        {!dm && <button type="button" onClick={() => setDialog("people")} aria-label={`People in this channel, ${people.length}`} title="People in this channel" className="flex shrink-0 items-center gap-1.5 icon flex! px-2.5"><Users size={18} />{people.length}</button>}
        {dm?.bot && <Button onClick={() => setDialog("bot")}>{{ ready: "Skills and tools", needs_setup: "Set up tools", limited: "Fix tools" }[dm.bot.state]}</Button>}
      </header>
      {!w.model.real && <p className="border-b bg-yolk-wash px-3 py-2 text-sm sm:px-5">Teammates give a fixed reply, because this team has no AI provider yet. {admin ? <Link to="/w/$workspace/settings" params={{ workspace: w.id }} className="link">Set one up</Link> : "An admin can set one up."}</p>}
      {w.warnings.map((x) => <p key={x} role="status" className="border-b bg-yolk-wash px-3 py-2 text-sm sm:px-5">{x} You can change it under Usage and limits.</p>)}

      <Log label={`Messages in ${title}`} count={list.length} older={page.data?.more ? older : undefined} target={page.data && !thread ? target : undefined} found={list.some((m) => m.id === target)} onFound={onFound} stick={stick}>
        {page.isPending && <Waiting what="Loading messages" />}
        {page.error && <div className="p-6 text-center"><Problem>{said(page.error)}</Problem><Button className="mt-3" onClick={() => page.refetch()}>Try again</Button></div>}
        {page.data && !list.length && !waiting.length && <Empty channel={channel} insert={insert} />}
        {list.map((m, i) => <Row key={m.id} m={m} before={list[i - 1]} onThread={() => onOpen(m.id)} />)}
        {waiting.map((p) => <Unsent key={p.client_id} p={p} again={() => send(qc, w.id, { channel_id: channel.id, thread_id: null, body: p.body, files: p.files }, p.client_id)} />)}
      </Log>
      <Composer
        insert={insert}
        channel={channel.id}
        placeholder={dm ? `Message ${dm.name}` : `Message #${channel.name}. Type @ to tag a teammate`}
        draftKey={`draft:${channel.id}`}
        onSend={(body, files) => { stick.current = true; send(qc, w.id, { channel_id: channel.id, thread_id: null, body, files }); }}
        onJob={coder && (!dm || (dm.bot && role(dm.bot)?.needs.includes("coding_agent"))) ? () => setDialog("job") : undefined}
      />
      {dialog === "job" && <JobDialog channel={channel.id} shared={!dm} onClose={() => setDialog(null)} onConnect={() => setDialog("computers")} />}
      {dialog === "people" && <ChannelPeople channel={channel} onClose={() => setDialog(null)} />}
      {dialog === "computers" && <Computers onClose={() => setDialog(null)} />}
      {dialog === "bot" && dm?.bot && <BotInfo bot={dm.bot} onClose={() => setDialog(null)} />}
    </main>
    {thread && <Thread key={thread} channel={channel} id={thread} target={target} onFound={onFound} onClose={() => onOpen()} />}
    </div>
  );
}

/** A new chat: who it is with, and ways to begin. */
function Empty({ channel, insert }: { channel: Channel; insert: React.RefObject<Insert> }) {
  const { w, other, role } = useTeam();
  const o = channel.kind === "dm" ? other(channel) : null;
  const r = o?.bot && role(o.bot);
  const start = "inline-flex items-center gap-2 rounded-full border bg-raised px-3.5 py-2 text-left hover:bg-nest";
  return (
    <div className="m-auto max-w-xl p-6 text-center">
      {r && <Hatchling role={r} size={120} egg className="mx-auto mt-6" />}
      <h3 className="mt-5 text-2xl font-bold">{r ? `Say hi to ${r.name}` : o ? `This is the start of your chat with ${o.name}` : `This is the start of #${channel.name}`}</h3>
      {r && (
        <>
          <p className="mt-1 text-soft">{r.description}. Start with one of these, or just write.</p>
          <ul className="mt-5 flex flex-wrap justify-center gap-2">{r.handles.map((h) => <li key={h}><button type="button" className={start} onClick={() => insert.current(`I need help with ${h[0]!.toLowerCase()}${h.slice(1)}: `)}>{h}</button></li>)}</ul>
        </>
      )}
      {!o && (
        <>
          <p className="mt-1 text-soft">{channel.private ? "Only the people in it can read it." : "Everyone on the team can read it."} Tag an AI teammate to bring them in.</p>
          <ul className="mt-5 flex flex-wrap justify-center gap-2">{w.bots.map((b) => <li key={b.id}><button type="button" className={start} onClick={() => insert.current({ id: b.id, label: b.handle })}><Hatchling role={role(b)} size={24} />{b.name}</button></li>)}</ul>
        </>
      )}
    </div>
  );
}
