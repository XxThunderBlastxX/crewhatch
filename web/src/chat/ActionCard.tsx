import { useMutation } from "@tanstack/react-query";
import { Loader } from "lucide-react";
import { call, type Action, type ActionStatus } from "../api";
import { Button, Problem } from "../ui";
import { useTeam } from "./context";

export const actionWords: Record<ActionStatus, string> = {
  waiting: "Waiting for a yes", approved: "Approved", running: "Working", done: "Done", failed: "Didn't work", declined: "Declined",
};

const show = (v: unknown) => (typeof v === "string" ? v : JSON.stringify(v, null, 1));

/** Something a teammate did, or wants to do, with a tool. */
export function ActionCard({ action: a }: { action: Action }) {
  const { me, person, admin } = useTeam();
  const mine = a.requested_by === me.id;
  const who = person(a.requested_by)?.name ?? "someone who left";
  const decider = a.decided_by && (a.decided_by === me.id ? "you" : person(a.decided_by)?.name ?? "someone who left");
  const decide = useMutation({ mutationFn: (v: "approve" | "decline") => call("POST", `/actions/${a.id}/${v}`) });
  const live = a.status === "running" || a.status === "approved";
  // The built-in Excel file describes the whole change itself: a heading, then a
  // line for each cell. Other tools are shown exactly as they'd be called.
  const [title, ...lines] = a.title.split("\n");
  const fields = lines.length
    ? lines.map((l) => { const i = l.indexOf(": "); return [l.slice(0, i), l.slice(i + 2)] as const; })
    : Object.entries(a.input).map(([k, v]) => [k, show(v)] as const);
  const waiting = a.status === "waiting";
  const old = waiting && Date.now() - +new Date(a.created_at) > 24 * 3600_000;
  return (
    <article aria-label={`Action: ${title}`} className={`mt-1 max-w-2xl rounded-2xl border bg-raised p-4 ${waiting && !old ? "border-yolk" : ""}`}>
      <div className="flex flex-wrap items-center gap-x-2 text-sm">
        {live && <Loader size={15} className="animate-spin text-leaf" />}
        <b className={a.status === "failed" ? "text-alarm" : a.status === "done" || live ? "text-leaf" : ""}>{old ? "Too old to approve" : actionWords[a.status]}</b>
        <span className="text-soft">{a.source}, asked by {mine ? "you" : who}{decider && `, ${a.status === "declined" ? "declined" : "approved"} by ${decider}`}</span>
      </div>
      <p className="mt-2 font-semibold first-letter:uppercase">{title}</p>
      {fields.length > 0 && (
        <dl className="mt-1.5 grid max-h-72 grid-cols-[minmax(5rem,auto)_1fr] gap-x-4 gap-y-1 overflow-y-auto">
          {fields.map(([k, v]) => <div key={k} className="contents"><dt className="text-soft">{k}</dt><dd className="min-w-0 whitespace-pre-wrap wrap-anywhere">{v}</dd></div>)}
        </dl>
      )}
      {a.result && !(a.status === "done" && lines.length) && <p className={`mt-3 line-clamp-6 whitespace-pre-wrap border-t pt-3 text-sm wrap-anywhere ${a.status === "failed" ? "text-alarm" : "text-soft"}`}>{a.result}</p>}
      <Problem>{decide.error?.message}</Problem>
      {waiting && !old && (mine || admin) && (
        <div className="mt-3 flex gap-2">
          <Button look="main" disabled={decide.isPending} onClick={() => decide.mutate("approve")}>Approve</Button>
          <Button disabled={decide.isPending} onClick={() => decide.mutate("decline")}>Decline</Button>
        </div>
      )}
    </article>
  );
}
