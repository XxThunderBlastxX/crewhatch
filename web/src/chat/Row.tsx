import { Check, Copy, MessageSquareReply } from "lucide-react";
import { useState } from "react";
import type { Message } from "../api";
import { discard, usePartial, type Pending } from "../live";
import { Hatchling } from "../looks";
import { Button, Face, Problem } from "../ui";
import { ActionCard } from "./ActionCard";
import { Files } from "./Files";
import { JobCard } from "./JobCard";
import { RequestCard, Saved, Sources, TaskLine } from "./RequestCard";
import { Text } from "./Text";
import { useTeam } from "./context";

const clock = new Intl.DateTimeFormat(undefined, { hour: "numeric", minute: "2-digit" });
const day = new Intl.DateTimeFormat(undefined, { weekday: "long", month: "long", day: "numeric" });

/** One message. onThread is missing inside a thread, because threads are one deep. */
export function Row({ m, before, onThread }: { m: Message; before?: Message; onThread?: () => void }) {
  const { bot, person, role } = useTeam();
  const at = new Date(m.created_at);
  const newDay = !before || new Date(before.created_at).toDateString() !== at.toDateString();
  // Two bots may both have no owner left, so compare both ids.
  const follows = !newDay && before && before.user_id === m.user_id && before.bot_id === m.bot_id && !m.job && !m.action && !m.request && !before.thread && +at - +new Date(before.created_at) < 5 * 60_000;
  const b = bot(m.bot_id);
  const name = b?.name ?? person(m.user_id)?.name ?? "Someone who left";
  return (
    <>
      {newDay && <div className="mt-4 text-center text-sm text-soft">{at.toDateString() === new Date().toDateString() ? "Today" : day.format(at)}</div>}
      <div data-id={m.id} className={`group relative mx-auto flex w-full max-w-4xl gap-3 px-3 sm:rounded-xl sm:px-5 ${follows ? "py-0.5" : "mt-3 py-1"}`}>
        <div className="w-9 shrink-0">{!follows && (b ? <Hatchling role={role(b)} size={36} mood={m.action?.status === "waiting" || m.job?.status === "proposed" ? "asking" : m.status === "working" ? "working" : m.status === "error" ? "failed" : "idle"} /> : <Face name={name} />)}</div>
        <div className="min-w-0 flex-1">
          {!follows && (
            <p className="flex items-baseline gap-2">
              <b>{name}</b>{b && <span className="rounded-md bg-nest px-1.5 py-px text-xs font-medium text-soft">AI</span>}
              <time dateTime={m.created_at} title={at.toLocaleString()} className="text-sm text-soft">{clock.format(at)}</time>
            </p>
          )}
          {m.job ? <JobCard job={m.job} /> : m.action ? <ActionCard action={m.action} /> : m.request ? <RequestCard m={m} request={m.request} /> : <Body m={m} />}
          {m.files && <Files files={m.files} />}
          {!m.request && <Sources m={m} />}
          {m.task && <TaskLine task={m.task} />}
          {m.notes && <Saved notes={m.notes} />}
          {onThread && m.thread && (
            <button type="button" onClick={onThread} className="-ml-1.5 mt-1 flex flex-wrap items-center gap-2 rounded-lg px-1.5 py-1 text-sm hover:bg-nest">
              <span className="flex items-center gap-0.5">
                {m.thread.user_ids.slice(0, 3).map((id) => <Face key={id} name={person(id)?.name ?? "?"} size={20} />)}
                {m.thread.bot_ids.slice(0, 3).map((id) => { const x = bot(id); return x && <Hatchling key={id} role={role(x)} size={22} />; })}
              </span>
              <span className="font-semibold">{m.thread.replies === 1 ? "1 reply" : `${m.thread.replies} replies`}</span>
              <span className="text-soft">last {new Date(m.thread.last_at).toDateString() === new Date().toDateString() ? clock.format(new Date(m.thread.last_at)) : day.format(new Date(m.thread.last_at))}</span>
            </button>
          )}
        </div>
        <div className="absolute -top-4 right-3 z-[1] flex rounded-xl pointer-coarse:top-0 border bg-raised opacity-0 focus-within:opacity-100 group-hover:opacity-100 pointer-coarse:border-transparent pointer-coarse:bg-transparent pointer-coarse:opacity-100 sm:right-5">
          {m.body && m.status !== "working" && navigator.clipboard && <CopyText text={m.body} />}
          {onThread && <button type="button" onClick={onThread} aria-label={`Reply to ${name} in a thread`} title="Reply in a thread" className="icon"><MessageSquareReply size={17} /></button>}
        </div>
      </div>
    </>
  );
}

function CopyText({ text }: { text: string }) {
  const [done, setDone] = useState(false);
  return (
    <button type="button" aria-label={done ? "Copied" : "Copy the text"} title="Copy the text" className="icon pointer-coarse:hidden" onClick={() => navigator.clipboard.writeText(text).then(() => { setDone(true); setTimeout(() => setDone(false), 1500); })}>
      {done ? <Check size={16} className="text-leaf" /> : <Copy size={16} />}
    </button>
  );
}

function Body({ m }: { m: Message }) {
  const partial = usePartial(m.id);
  if (m.status === "working")
    return partial ? <Text>{partial}</Text> : <p className="typing py-1.5" role="status"><span className="sr-only">Writing an answer</span><i /><i /><i /></p>;
  return m.body ? <div className={m.status === "error" ? "text-alarm" : ""}><Text>{m.body}</Text></div> : null;
}

export function Unsent({ p, again }: { p: Pending; again: () => void }) {
  const { me } = useTeam();
  return (
    <div className="mx-auto mt-3 flex w-full max-w-4xl gap-3 px-3 py-1 sm:px-5">
      <Face name={me.name} />
      <div className="min-w-0 flex-1">
        <b>{me.name}</b>
        <div className="opacity-60">{p.body && <Text>{p.body}</Text>}{p.files.length > 0 && <Files files={p.files} />}</div>
        {p.failed && <div className="mt-1 flex flex-wrap items-center gap-2 text-sm"><Problem>Not sent. {p.failed}</Problem><Button onClick={again}>Send again</Button><Button look="quiet" onClick={() => discard(p.client_id)}>Delete</Button></div>}
      </div>
    </div>
  );
}
