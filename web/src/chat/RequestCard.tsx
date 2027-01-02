import { useMutation } from "@tanstack/react-query";
import { Bookmark, Loader, Plug, Square, TriangleAlert } from "lucide-react";
import { useState } from "react";
import { call, said, type BotRequest, type Message, type Note, type Task } from "../api";
import { usePartial } from "../live";
import { Hatchling } from "../looks";
import { Button, Problem } from "../ui";
import { Text } from "./Text";
import { useTeam } from "./context";

const words: Record<BotRequest["status"], string> = {
  working: "Working on it", question: "Asked a question back", done: "Answered", declined: "Declined", failed: "Didn't work", stopped: "Stopped",
};

/** One AI teammate asking another. Everyone in the chat can follow it. */
export function RequestCard({ m, request: q }: { m: Message; request: BotRequest }) {
  const { bot, role } = useTeam();
  const partial = usePartial(m.id);
  const [all, setAll] = useState(false);
  const from = bot(q.from_bot)?.name ?? "A teammate";
  const to = bot(q.to_bot);
  const name = to?.name ?? "a teammate";
  const live = q.status === "working";
  const answer = live ? partial ?? "" : q.answer;
  const long = !live && (answer.length > 600 || answer.split("\n").length > 10);
  return (
    <article aria-label={`${from} asked ${name}`} className="mt-1 max-w-2xl rounded-2xl border bg-raised p-4">
      <div className="flex flex-wrap items-center gap-x-2 text-sm">
        {live && <Loader size={15} className="animate-spin text-leaf" />}
        <b className={q.status === "failed" ? "text-alarm" : live || q.status === "done" ? "text-leaf" : ""}>
          {q.status === "stopped" && q.question && !q.reply ? "Question left open" : words[q.status]}
        </b>
        <span className="text-soft">{from} asked {name}{q.reused && ", who answered this a few minutes ago"}</span>
      </div>
      <p className="mt-2 font-semibold wrap-anywhere">{q.goal}</p>
      {(q.context || q.wants) && (
        <details className="mt-1 text-sm">
          <summary className="cursor-pointer text-soft hover:text-ink">What {from} wrote</summary>
          <dl className="mt-1.5 space-y-1.5 wrap-anywhere">
            {q.context && <div><dt className="text-soft">Context</dt><dd className="whitespace-pre-wrap">{q.context}</dd></div>}
            {q.wants && <div><dt className="text-soft">Give back</dt><dd className="whitespace-pre-wrap">{q.wants}</dd></div>}
          </dl>
        </details>
      )}
      {q.question && (
        <div className="mt-3 space-y-1 border-t pt-3 wrap-anywhere">
          <p><b>{name}:</b> {q.question}</p>
          {q.reply && <p><b>{from}:</b> {q.reply}</p>}
        </div>
      )}
      {answer && (
        <div className="mt-3 flex gap-2.5 border-t pt-3">
          {to && <Hatchling role={role(to)} size={28} mood={live ? "working" : q.status === "failed" ? "failed" : q.status === "question" ? "asking" : "idle"} />}
          <div className={`min-w-0 flex-1 ${q.status === "failed" ? "text-alarm" : ""}`}>
            <div className={long && !all ? "max-h-48 overflow-hidden mask-b-from-60%" : ""}><Text>{answer}</Text></div>
            {long && <Button look="quiet" className="-ml-3 mt-1 text-sm" aria-expanded={all} onClick={() => setAll(!all)}>{all ? "Show less" : "Show all"}</Button>}
            <Sources m={m} />
          </div>
        </div>
      )}
    </article>
  );
}

/** Under the message that set teammates to work: ends every step at once. */
export function TaskLine({ task: t }: { task: Task }) {
  const { me, admin, person } = useTeam();
  const stop = useMutation({ mutationFn: () => call("POST", `/tasks/${t.id}/stop`) });
  if (t.status === "stopped")
    return <p className="mt-1 text-sm text-soft">Stopped by {t.stopped_by === me.id ? "you" : person(t.stopped_by)?.name ?? "someone who left"}</p>;
  if (t.status !== "running" || (t.requested_by !== me.id && !admin)) return null;
  return (
    <div className="mt-1.5 flex flex-wrap items-center gap-2">
      <Button className="px-2.5! py-1! text-sm" disabled={stop.isPending} onClick={() => stop.mutate()}><Square size={12} fill="currentColor" />Stop</Button>
      <Problem>{stop.error && said(stop.error)}</Problem>
    </div>
  );
}

/** Which tools an answer really came from. The server knows, so the model can't make this up. */
export function Sources({ m }: { m: Message }) {
  if (m.status === "working") return null;
  const worked = m.used?.filter((u) => u.done > 0) ?? [];
  const broken = m.used?.filter((u) => u.done === 0) ?? [];
  const names = (list: typeof worked) => list.map((u) => u.source).join(", ");
  const line = "mt-1.5 flex items-start gap-2 text-sm text-soft";
  return (
    <>
      {worked.length > 0 && <p className={line}><Plug size={15} className="mt-0.5 shrink-0" />Used {names(worked)}</p>}
      {broken.length > 0 && <p className={line}><TriangleAlert size={15} className="mt-0.5 shrink-0 text-alarm" />Tried {names(broken)}, but it didn't work</p>}
      {m.untooled && <p className={line}><TriangleAlert size={15} className="mt-0.5 shrink-0 text-alarm" />No connected tool backs up this answer, so check its links</p>}
    </>
  );
}

/** What a teammate saved to memory while it wrote a message. */
export function Saved({ notes }: { notes: Note[] }) {
  return <ul className="mt-1.5 max-w-2xl space-y-1">{notes.map((n) => <SavedNote key={n.id} n={n} />)}</ul>;
}

function SavedNote({ n }: { n: Note }) {
  const { w, me, admin } = useTeam();
  const forget = useMutation({ mutationFn: () => call("DELETE", `/workspaces/${w.id}/notes/${n.id}`) });
  const where = { team: "team memory", channel: "this channel's memory", bot: "its own memory", private: "your private memory" }[n.level];
  return (
    <li className="flex items-start gap-2 text-sm text-soft">
      <Bookmark size={15} className="mt-0.5 shrink-0" />
      <span className="min-w-0 wrap-anywhere">
        Saved to {where}: <span className="text-ink">{n.text}</span>
        {(n.user_id === me.id || (admin && n.level !== "private")) && <button type="button" disabled={forget.isPending} onClick={() => forget.mutate()} className="ml-2 font-medium underline hover:text-ink">Forget</button>}
        <Problem>{forget.error && said(forget.error)}</Problem>
      </span>
    </li>
  );
}
