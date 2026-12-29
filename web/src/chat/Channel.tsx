import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowDown, Hash, Lock, Menu } from "lucide-react";
import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import { call, said, type Channel, type Message, type Workspace } from "../api";
import { discard, merge, send, usePartial, usePending, type Page, type Pending } from "../live";
import { Button, Egg, Face, Problem, Waiting } from "../ui";
import { ActionCard } from "./ActionCard";
import { Composer } from "./Composer";
import { JobCard } from "./JobCard";
import { JobDialog } from "./JobDialog";
import { RequestCard, Saved, TaskLine } from "./RequestCard";
import { Text } from "./Text";
import { useTeam } from "./context";
import { BotInfo, Computers } from "./dialogs";

const clock = new Intl.DateTimeFormat(undefined, { hour: "numeric", minute: "2-digit" });
const day = new Intl.DateTimeFormat(undefined, { weekday: "long", month: "long", day: "numeric" });

export function ChannelView({ channel, onMenu }: { channel: Channel; onMenu: () => void }) {
  const { w, role, other } = useTeam();
  const qc = useQueryClient();
  const [dialog, setDialog] = useState<"job" | "computers" | "bot" | null>(null);
  const page = useQuery({ queryKey: ["messages", channel.id], queryFn: () => call<Page>("GET", `/channels/${channel.id}/messages`), staleTime: Infinity });
  const waiting = usePending().filter((p) => p.channel_id === channel.id);
  const list = page.data?.messages ?? [];
  const top = list.at(-1)?.seq ?? 0;

  // Read means seen: only while the tab is in front.
  const [front, setFront] = useState(!document.hidden);
  useEffect(() => {
    const f = () => setFront(!document.hidden);
    document.addEventListener("visibilitychange", f);
    return () => document.removeEventListener("visibilitychange", f);
  }, []);
  useEffect(() => {
    if (!front || top <= channel.read_seq) return;
    call("POST", `/channels/${channel.id}/read`, { seq: top }).then(
      () => qc.setQueryData<Workspace>(["workspace", w.id], (x) => x && { ...x, channels: x.channels.map((c) => (c.id === channel.id ? { ...c, read_seq: Math.max(c.read_seq, top) } : c)) }),
      () => {},
    );
  }, [front, top, channel.id, channel.read_seq, qc, w.id]);

  const box = useRef<HTMLDivElement>(null);
  const stick = useRef(true);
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
  }, [down]);

  const height = useRef<number | null>(null);
  const older = useMutation({
    mutationFn: () => call<Page>("GET", `/channels/${channel.id}/messages?before=${list[0]!.seq}`),
    onSuccess: (p) => {
      height.current = box.current!.scrollHeight - box.current!.scrollTop;
      qc.setQueryData<Page>(["messages", channel.id], (now) => now && { ...merge({ ...now, more: false }, p.messages), last_rev: now.last_rev, more: p.more });
    },
  });
  useLayoutEffect(() => {
    if (height.current !== null) { box.current!.scrollTop = box.current!.scrollHeight - height.current; height.current = null; }
  }, [list.length]);

  const dm = channel.kind === "dm" ? other(channel) : null;
  const coder = w.bots.some((b) => role(b)?.needs.includes("coding_agent"));
  const title = dm ? dm.name : channel.name;
  return (
    <main className="flex min-h-0 flex-1 flex-col">
      <header className="flex items-center gap-3 border-b px-3 py-2.5 sm:px-5">
        <button type="button" aria-label="Open the team menu" onClick={onMenu} className="rounded-lg p-1.5 hover:bg-nest md:hidden"><Menu size={20} /></button>
        {dm ? (dm.bot ? <Egg color={role(dm.bot)?.color ?? ""} size={34} /> : <Face name={dm.name} size={30} />) : <Hash size={20} className="text-soft" />}
        <div className="min-w-0 flex-1">
          <h2 className="truncate font-display text-lg font-bold leading-tight">{title}</h2>
          <p className="truncate text-sm text-soft">{dm ? <span className="inline-flex items-center gap-1"><Lock size={12} />{dm.bot ? "Private between you and this bot" : "Private between the two of you"}</span> : channel.topic}</p>
        </div>
        {dm?.bot && <Button onClick={() => setDialog("bot")}>{{ ready: "Skills and tools", needs_setup: "Set up tools", limited: "Fix tools" }[dm.bot.state]}</Button>}
      </header>
      {!w.model.real && <p className="border-b bg-leaf-wash px-3 py-2 text-sm sm:px-5">No AI model is connected to this server, so teammates give a fixed reply. Coding jobs still work.</p>}
      {w.warnings.map((x) => <p key={x} role="status" className="border-b bg-leaf-wash px-3 py-2 text-sm sm:px-5">{x} You can change it under Usage and limits.</p>)}

      <div className="relative min-h-0 flex-1">
        <div
          ref={box} tabIndex={0} role="log" aria-label={`Messages in ${title}`} className="h-full overflow-y-auto overscroll-contain"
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
          <div ref={inner} className="flex min-h-full flex-col justify-end py-4">
            {page.isPending && <Waiting what="Loading messages" />}
            {page.error && <div className="p-6 text-center"><Problem>{said(page.error)}</Problem><Button className="mt-3" onClick={() => page.refetch()}>Try again</Button></div>}
            {page.data?.more && <div className="pb-3 text-center"><Button look="quiet" disabled={older.isPending} onClick={() => older.mutate()}>Show older messages</Button></div>}
            {page.data && !list.length && !waiting.length && <Empty channel={channel} />}
            {list.map((m, i) => <Row key={m.id} m={m} before={list[i - 1]} />)}
            {waiting.map((p) => <Unsent key={p.client_id} p={p} again={() => send(qc, w.id, channel.id, p.body, p.client_id)} />)}
          </div>
        </div>
        {away && <button type="button" onClick={() => { stick.current = true; down(); }} className="absolute bottom-3 left-1/2 inline-flex -translate-x-1/2 items-center gap-1.5 rounded-full border bg-raised px-3 py-1.5 text-sm font-medium shadow-lg"><ArrowDown size={15} />Newest</button>}
      </div>
      <Composer
        placeholder={dm ? `Message ${dm.name}` : `Message #${channel.name}. Type @ to tag a teammate`}
        draftKey={`draft:${channel.id}`}
        onSend={(body) => { stick.current = true; send(qc, w.id, channel.id, body); }}
        onJob={coder && (!dm || (dm.bot && role(dm.bot)?.needs.includes("coding_agent"))) ? () => setDialog("job") : undefined}
      />
      {dialog === "job" && <JobDialog channel={channel.id} shared={!dm} onClose={() => setDialog(null)} onConnect={() => setDialog("computers")} />}
      {dialog === "computers" && <Computers onClose={() => setDialog(null)} />}
      {dialog === "bot" && dm?.bot && <BotInfo bot={dm.bot} onClose={() => setDialog(null)} />}
    </main>
  );
}

function Empty({ channel }: { channel: Channel }) {
  const { other, role } = useTeam();
  const o = channel.kind === "dm" ? other(channel) : null;
  const r = o?.bot && role(o.bot);
  return (
    <div className="m-auto max-w-md p-6 text-center">
      {r && <Egg color={r.color} size={96} className="mx-auto" />}
      <p className="mt-4 font-display text-xl font-bold">{r ? `Say hi to ${r.name}` : o ? `This is the start of your chat with ${o.name}` : `This is the start of #${channel.name}`}</p>
      {r && <><p className="mt-1 text-soft">Good things to ask about:</p><ul className="mt-1">{r.handles.map((h) => <li key={h}>{h}</li>)}</ul></>}
      {!o && <p className="mt-1 text-soft">Everyone on the team can read it. Tag an AI teammate to bring them in.</p>}
    </div>
  );
}

function Row({ m, before }: { m: Message; before?: Message }) {
  const { bot, person, role } = useTeam();
  const at = new Date(m.created_at);
  const newDay = !before || new Date(before.created_at).toDateString() !== at.toDateString();
  // Two bots may both have no owner left, so compare both ids.
  const follows = !newDay && before && before.user_id === m.user_id && before.bot_id === m.bot_id && !m.job && !m.action && !m.request && +at - +new Date(before.created_at) < 5 * 60_000;
  const b = bot(m.bot_id);
  const name = b?.name ?? person(m.user_id)?.name ?? "Someone who left";
  return (
    <>
      {newDay && <div className="my-3 flex items-center gap-3 px-3 text-sm text-soft sm:px-5"><span className="h-px flex-1 bg-line" />{day.format(at)}<span className="h-px flex-1 bg-line" /></div>}
      <div className={`flex gap-3 px-3 sm:px-5 ${follows ? "py-0.5" : "pb-0.5 pt-3"}`}>
        <div className="w-9 shrink-0">{!follows && (b ? <Egg color={role(b)?.color ?? ""} size={42} className="mx-auto" /> : <Face name={name} />)}</div>
        <div className="min-w-0 flex-1">
          {!follows && (
            <p className="flex items-baseline gap-2">
              <b>{name}</b>{b && <span className="rounded bg-nest px-1.5 text-xs font-semibold text-soft">AI</span>}
              <time dateTime={m.created_at} title={at.toLocaleString()} className="text-sm text-soft">{clock.format(at)}</time>
            </p>
          )}
          {m.job ? <JobCard job={m.job} /> : m.action ? <ActionCard action={m.action} /> : m.request ? <RequestCard m={m} request={m.request} /> : <Body m={m} />}
          {m.task && <TaskLine task={m.task} />}
          {m.notes && <Saved notes={m.notes} />}
        </div>
      </div>
    </>
  );
}

function Body({ m }: { m: Message }) {
  const partial = usePartial(m.id);
  if (m.status === "working")
    return partial ? <Text>{partial}</Text> : <p className="typing py-1.5" role="status"><span className="sr-only">Writing an answer</span><i /><i /><i /></p>;
  return <div className={m.status === "error" ? "text-alarm" : ""}><Text>{m.body}</Text></div>;
}

function Unsent({ p, again }: { p: Pending; again: () => void }) {
  const { me } = useTeam();
  return (
    <div className="flex gap-3 px-3 pb-0.5 pt-3 sm:px-5">
      <Face name={me.name} />
      <div className="min-w-0 flex-1">
        <b>{me.name}</b>
        <div className="opacity-60"><Text>{p.body}</Text></div>
        {p.failed && <div className="mt-1 flex flex-wrap items-center gap-2 text-sm"><Problem>Not sent. {p.failed}</Problem><Button onClick={again}>Send again</Button><Button look="quiet" onClick={() => discard(p.client_id)}>Delete</Button></div>}
      </div>
    </div>
  );
}
