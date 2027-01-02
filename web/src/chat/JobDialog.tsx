import { useMutation } from "@tanstack/react-query";
import { useId, useState } from "react";
import { call } from "../api";
import { Button, Dialog, Problem } from "../ui";
import { AgentPicker, canUse, useChoice } from "./AgentPicker";
import { useTeam } from "./context";

function Select({ label, value, onChange, options }: { label: string; value: string; onChange: (v: string) => void; options: { id: string; name: string }[] }) {
  const id = useId();
  return (
    <div className="min-w-0 flex-1 basis-40">
      <label htmlFor={id} className="mb-1 block font-medium">{label}</label>
      <select id={id} className="field" value={value} onChange={(e) => onChange(e.target.value)}>{options.map((o) => <option key={o.id} value={o.id}>{o.name}</option>)}</select>
    </div>
  );
}

export function JobDialog({ channel, shared, onClose, onConnect }: { channel: string; shared: boolean; onClose: () => void; onConnect: () => void }) {
  const { w } = useTeam();
  const id = useId();
  const usable = w.runners.filter((r) => canUse(r) && r.repos.length);
  const [runnerId, setRunner] = useState((usable.find((r) => r.online) ?? usable[0])?.id ?? "");
  const runner = usable.find((r) => r.id === runnerId);
  const [repoName, setRepo] = useState("");
  const [task, setTask] = useState("");
  const repo = runner?.repos.find((r) => r.name === repoName) ?? runner?.repos[0];
  const { choice, pick, remember } = useChoice(runner);
  const broken = w.runners.flatMap((r) => r.agents.filter((a) => a.problem).map((a) => ({ ...a, on: r.name })));
  const start = useMutation({
    mutationFn: () => call("POST", `/channels/${channel}/jobs`, { runner_id: runnerId, repo: repo!.name, ...choice, task }),
    onSuccess: () => { remember(); onClose(); },
  });
  if (!runner || !repo || !choice)
    return (
      <Dialog title="Start a coding job" onClose={onClose}>
        <p>{w.runners.length ? "Your computer has no coding agent or no allowed repository yet. Install Claude Code, Codex or OpenCode, or allow a repository, then restart the runner." : "First connect a computer that has Claude Code, Codex or OpenCode on it. The job runs there, with your own agent."}</p>
        {broken.map((a) => <p key={a.on + a.id} className="mt-2"><b>{a.name}</b> on {a.on}: {a.problem}</p>)}
        <Button look="main" className="mt-4" onClick={onConnect}>{w.runners.length ? "See your computers" : "Connect a computer"}</Button>
      </Dialog>
    );
  return (
    <Dialog title="Start a coding job" onClose={onClose}>
      <form className="space-y-4" onSubmit={(e) => { e.preventDefault(); start.mutate(); }}>
        <div>
          <label htmlFor={id} className="mb-1 block font-medium">What should be done?</label>
          <textarea id={id} className="field min-h-32" value={task} onChange={(e) => setTask(e.target.value)} required maxLength={10000} data-focus placeholder="Say the goal, any limits, and how to check that it works" />
        </div>
        <div className="flex flex-wrap gap-3">
          {usable.length > 1 && <Select label="Computer" value={runnerId} onChange={setRunner} options={usable} />}
          <Select label="Repository" value={repo.name} onChange={setRepo} options={runner.repos.map((r) => ({ id: r.name, name: r.name }))} />
        </div>
        <AgentPicker runner={runner} choice={choice} onPick={pick} />
        <p className="text-soft">
          It works on a new branch from {repo.branch || "the current commit"} on {runner.name}. Nothing is pushed or merged. {shared ? "Everyone in this channel sees the task and its progress." : "Only people in this chat see it."}
          {!runner.online && ` ${runner.name} is offline, so the job waits until it's back.`}
        </p>
        <Problem>{start.error?.message}</Problem>
        <Button type="submit" look="main" disabled={!task.trim() || start.isPending}>Start job</Button>
      </form>
    </Dialog>
  );
}
