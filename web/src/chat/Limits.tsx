import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { call, said, type Limits as L, type Usage } from "../api";
import { Button, Dialog, Field, Problem } from "../ui";
import { useTeam } from "./context";

const count = new Intl.NumberFormat();

function Meter({ name, used, limit }: { name: string; used: number; limit: number }) {
  const part = limit ? Math.min(100, (used / limit) * 100) : 0;
  return (
    <li>
      <p className="flex flex-wrap justify-between gap-x-3"><span>{name}</span><span className="text-soft">{count.format(used)}{limit ? ` of ${count.format(limit)}` : ", no limit"}</span></p>
      {limit > 0 && <div className="mt-1 h-2 overflow-hidden rounded-full bg-nest" aria-hidden><div className={`h-full rounded-full ${part >= 100 ? "bg-alarm" : part >= 80 ? "bg-yolk" : "bg-leaf"}`} style={{ width: `${part}%` }} /></div>}
    </li>
  );
}

export function Limits({ onClose }: { onClose: () => void }) {
  const { w } = useTeam();
  const q = useQuery({ queryKey: ["limits", w.id], queryFn: () => call<Usage>("GET", `/workspaces/${w.id}/limits`), staleTime: 0 });
  return (
    <Dialog title="Usage and limits" onClose={onClose} wide>
      <p className="text-soft">Models count text in tokens. 1,000 tokens is about 750 words, read or written.</p>
      <Problem>{q.error && said(q.error)}</Problem>
      {q.data && (
        <>
          <h3 className="mt-5 font-semibold">Used this month</h3>
          <ul className="mt-2 space-y-3">
            <Meter name="Whole team" used={q.data.team} limit={q.data.limits.team_monthly} />
            {w.bots.map((b) => <Meter key={b.id} name={b.name} used={q.data.bots[b.id] ?? 0} limit={q.data.limits.bot_monthly} />)}
          </ul>
          <Form now={q.data.limits} />
        </>
      )}
    </Dialog>
  );
}

function Form({ now }: { now: L }) {
  const { w } = useTeam();
  const qc = useQueryClient();
  const [saved, setSaved] = useState(false);
  const save = useMutation({
    mutationFn: (f: FormData) => call("PUT", `/workspaces/${w.id}/limits`, Object.fromEntries([...f].map(([k, v]) => [k, Number(v)]))),
    onSuccess: () => { setSaved(true); return qc.invalidateQueries({ queryKey: ["limits", w.id] }); },
  });
  const field = { type: "number", required: true, inputMode: "numeric", step: 1 } as const;
  return (
    <form className="mt-6 border-t pt-5" onChange={() => setSaved(false)} onSubmit={(e) => { e.preventDefault(); save.mutate(new FormData(e.currentTarget)); }}>
      <h3 className="font-semibold">Limits</h3>
      <div className="mt-3 grid gap-4 sm:grid-cols-2">
        <Field {...field} label="Requests in one task" name="task_requests" min={0} max={50} defaultValue={now.task_requests} hint="How often teammates may ask each other after one message. 0 switches it off." />
        <Field {...field} label="Tokens for one task" name="task_tokens" min={10000} defaultValue={now.task_tokens} hint="Shared by every teammate who works on it" />
        <Field {...field} label="Team, tokens each month" name="team_monthly" min={0} defaultValue={now.team_monthly} hint="0 means no limit" />
        <Field {...field} label="Each teammate, tokens each month" name="bot_monthly" min={0} defaultValue={now.bot_monthly} hint="0 means no limit" />
      </div>
      <div className="mt-4 flex items-center gap-3">
        <Button type="submit" look="main" disabled={save.isPending}>Save limits</Button>
        {saved && <span role="status" className="text-leaf">Saved</span>}
      </div>
      <Problem>{save.error && said(save.error)}</Problem>
    </form>
  );
}
