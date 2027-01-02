import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ChevronRight, CircleAlert, FileText, GitBranch, Loader, Wrench } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { call, type Job, type JobEvent, type JobStatus } from "../api";
import { Button, Problem } from "../ui";
import { Text } from "./Text";
import { AgentPicker, canUse, choiceText, useChoice } from "./AgentPicker";
import { useTeam } from "./context";

const words: Record<JobStatus, string> = {
  proposed: "Waiting for your go-ahead", queued: "Waiting for the computer", running: "Working", done: "Finished", failed: "Didn't finish", stopped: "Stopped",
};

export function JobCard({ job }: { job: Job }) {
  const { w, me, person, admin } = useTeam();
  const qc = useQueryClient();
  const live = job.status === "running";
  const [open, setOpen] = useState(live);
  useEffect(() => { if (live) setOpen(true); }, [live]);
  const who = person(job.requested_by)?.name ?? "someone who left";
  const mine = job.requested_by === me.id;
  const events = useQuery({
    queryKey: ["job", job.id], enabled: open && job.status !== "proposed",
    // Live lines can arrive before this answer, so keep both.
    queryFn: async () => {
      const { events } = await call<{ events: JobEvent[] }>("GET", `/jobs/${job.id}/events`);
      const seen = new Map([...(qc.getQueryData<JobEvent[]>(["job", job.id]) ?? []), ...events].map((e) => [e.n, e]));
      return [...seen.values()].sort((a, b) => a.n - b.n);
    },
  });
  // A proposed job can still get another agent or model, from the computer it is for.
  const computer = job.status === "proposed" && mine ? w.runners.find((r) => r.id === job.runner_id && canUse(r)) : undefined;
  const { choice, pick, remember } = useChoice(computer, job.agent);
  const start = useMutation({ mutationFn: () => call("POST", `/jobs/${job.id}/start`, choice), onSuccess: remember });
  const stop = useMutation({ mutationFn: () => call("POST", `/jobs/${job.id}/stop`) });
  const log = useRef<HTMLOListElement>(null);
  useEffect(() => { if (live) log.current?.scrollTo({ top: log.current.scrollHeight }); }, [events.data, live]);
  // Nobody should say yes to words they can't see, so a proposed task is never cut.
  const [whole, setWhole] = useState(false);
  const long = job.status !== "proposed" && (job.task.length > 400 || job.task.split("\n").length > 6);
  const files = job.diffstat.split("\n").at(-1)?.trim();
  return (
    <article aria-label={`Coding job: ${job.task.split("\n")[0]}`} className="mt-1 max-w-2xl overflow-hidden rounded-2xl border bg-raised">
      <div className="p-4">
        <div className="flex flex-wrap items-center gap-x-2 text-sm">
          {live && <Loader size={15} className="animate-spin text-leaf" />}
          <b className={job.status === "failed" ? "text-alarm" : job.status === "done" || live ? "text-leaf" : ""}>{job.status === "proposed" && !mine ? `Waiting for ${who}` : job.status === "stopped" && !job.started_at ? "Not started" : words[job.status]}</b>
          <span className="text-soft">{choiceText(computer && choice ? choice : job)} in {job.repo}, asked by {mine ? "you" : who}</span>
        </div>
        <p className={`mt-2 whitespace-pre-wrap wrap-anywhere font-medium ${long && !whole ? "line-clamp-6" : ""}`}>{job.task}</p>
        {long && <button type="button" aria-expanded={whole} onClick={() => setWhole(!whole)} className="link mt-1 text-sm">{whole ? "Show less" : "Show the whole task"}</button>}
        {job.summary && <div className="mt-3"><Text>{job.summary}</Text></div>}
        {job.branch && (
          <p className="mt-3 flex flex-wrap items-center gap-x-2 text-sm">
            <GitBranch size={15} className="text-soft" /><code className="break-all">{job.branch}</code>
            {files && <span className="text-soft">{files}</span>}
          </p>
        )}
        {job.status === "done" && !job.branch && <p className="mt-2 text-sm text-soft">No files were changed.</p>}
        {computer && choice && <div className="mt-3"><AgentPicker runner={computer} choice={choice} onPick={pick} /></div>}
        <Problem>{start.error?.message ?? stop.error?.message}</Problem>
        {(job.status === "proposed" && mine) || ((live || job.status === "queued") && (mine || admin)) ? (
          <div className="mt-3 flex gap-2">
            {job.status === "proposed" && <Button look="main" disabled={start.isPending} onClick={() => start.mutate()}>Start on my computer</Button>}
            <Button disabled={stop.isPending} onClick={() => stop.mutate()}>{job.status === "proposed" ? "Not now" : "Stop"}</Button>
          </div>
        ) : null}
      </div>
      {job.status !== "proposed" && (
        <>
          <button type="button" aria-expanded={open} onClick={() => setOpen(!open)} className="flex w-full items-center gap-1.5 border-t px-4 py-2 text-left text-sm font-medium hover:bg-nest">
            <ChevronRight size={16} className={`transition-transform ${open ? "rotate-90" : ""}`} />Progress
          </button>
          {open && (
            <ol ref={log} aria-live={live ? "polite" : undefined} className="max-h-80 space-y-2 overflow-y-auto border-t bg-nest px-4 py-3 text-sm">
              {events.data?.map((e) => {
                const Icon = { tool: Wrench, error: CircleAlert, text: FileText }[e.kind];
                return (
                  <li key={e.n} className="flex gap-2.5">
                    <span className="mt-0.5 w-4 shrink-0">{Icon && e.kind !== "text" && <Icon size={15} className={e.kind === "error" ? "text-alarm" : "text-soft"} />}</span>
                    <span className={`min-w-0 whitespace-pre-wrap wrap-anywhere ${e.kind === "text" ? "" : e.kind === "error" ? "line-clamp-6 text-alarm" : "text-soft"}`}>{e.text}</span>
                  </li>
                );
              })}
              {events.data?.length === 0 && <li className="text-soft">{live ? "Starting" : job.status === "queued" ? "It starts as soon as the computer is online." : "Nothing was recorded."}</li>}
              {events.error && <li className="text-alarm">{events.error.message}</li>}
            </ol>
          )}
        </>
      )}
    </article>
  );
}
