import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ChevronRight, Download, Undo2, Upload } from "lucide-react";
import { useRef, useState } from "react";
import { call, said, type Bot, type Connection, type Rule, type Tool, type ToolDetail } from "../api";
import { Button, Field, Problem } from "../ui";
import { useTeam } from "./context";

export function ToolRow({ bot, tool: t }: { bot: Bot; tool: Tool }) {
  const { w, catalog, admin } = useTeam();
  const qc = useQueryClient();
  const c = catalog.categories.find((x) => x.id === t.category)!;
  const option = c.options.find((o) => o.id === t.option);
  const path = `/workspaces/${w.id}/bots/${bot.id}/tools/${t.category}`;
  const choose = useMutation({
    mutationFn: (v: { option_id: string; connection_id?: string }) => call("PUT", path, v),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ["tool", path] }); return qc.invalidateQueries({ queryKey: ["workspace", w.id] }); },
  });
  const [open, setOpen] = useState(false);
  const ready = t.status === "connected" || t.status === "broken";
  const status = { connected: "Connected", broken: "Not working", chosen: "Not connected yet", empty: t.required ? "Needed" : "Optional" }[t.status];
  const tone = t.status === "connected" ? "text-leaf" : t.status === "broken" ? "text-alarm" : "text-soft";
  if (t.category === "coding_agent")
    return (
      <li className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 p-3">
        <div className="min-w-0"><b>{c.name}</b> <span className={`text-sm ${tone}`}>{status}</span><p className="text-sm text-soft">{c.description}</p></div>
        <span className="text-sm">{option?.name ?? "Connect your computer in the sidebar"}</span>
      </li>
    );
  return (
    <li className="p-3">
      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
        <div className="min-w-0"><b>{c.name}</b> <span className={`text-sm ${tone}`}>{status}</span><p className="text-sm text-soft">{c.description}</p></div>
        <select
          aria-label={`${c.name} tool`} className="field w-auto max-w-full" disabled={!admin || choose.isPending} value={t.option}
          onChange={(e) => { setOpen(true); choose.mutate({ option_id: e.target.value }); }}
        >
          <option value="" disabled>Choose a tool</option>
          {c.options.map((o) => <option key={o.id} value={o.id} disabled={o.later}>{o.name}{o.later ? " (coming later)" : ""}</option>)}
        </select>
      </div>
      <Problem>{choose.error?.message}</Problem>
      {t.status === "broken" && <p className="mt-2 text-sm text-alarm">{t.source}: {t.problem}</p>}
      {admin && t.status === "chosen" && option && <Connect key={option.id} suggested={option.id === "custom-mcp" ? "" : option.name} pick={(id) => choose.mutateAsync({ option_id: option.id, connection_id: id })} />}
      {admin && ready && (
        <>
          <button type="button" aria-expanded={open} onClick={() => setOpen(!open)} className="mt-2 flex items-center gap-1 text-sm font-medium text-leaf">
            <ChevronRight size={16} className={`transition-transform ${open ? "rotate-90" : ""}`} />What {bot.name} may do
          </button>
          {open && <Detail path={path} name={bot.name} category={t.category} />}
        </>
      )}
    </li>
  );
}

function Connect({ suggested, pick }: { suggested: string; pick: (id: string) => Promise<unknown> }) {
  const { w } = useTeam();
  const qc = useQueryClient();
  const list = useQuery({ queryKey: ["connections", w.id], queryFn: () => call<{ connections: Connection[] }>("GET", `/workspaces/${w.id}/connections`) });
  const old = list.data?.connections ?? [];
  const add = useMutation({
    mutationFn: async (f: FormData) => {
      const c = await call<Connection>("POST", `/workspaces/${w.id}/connections`, Object.fromEntries(f));
      await pick(c.id);
    },
    onSettled: () => qc.invalidateQueries({ queryKey: ["connections", w.id] }),
  });
  return (
    <div className="mt-3 rounded-[10px] bg-nest p-3 sm:p-4">
      {old.length > 0 && (
        <div className="mb-4">
          <p className="font-medium">Use one that's already connected</p>
          <div className="mt-1.5 flex flex-wrap gap-2">{old.map((c) => <Button key={c.id} onClick={() => pick(c.id)}>{c.name}</Button>)}</div>
        </div>
      )}
      <form className="space-y-3" onSubmit={(e) => { e.preventDefault(); add.mutate(new FormData(e.currentTarget)); }}>
        <p className="text-sm text-soft">Paste the tool's MCP address. Its help pages have it, often under "MCP" or "AI integrations". Tools that only allow signing in through a browser window can't be connected yet.</p>
        <Field label="Name" name="name" required maxLength={60} defaultValue={suggested} placeholder="Our HR system" />
        <Field label="MCP address" name="url" type="url" required maxLength={500} placeholder="https://tools.example.com/mcp" />
        <Field label="Key" name="key" type="password" autoComplete="off" hint="If it needs one. It is encrypted on the server, and nobody can read it back." />
        <details className="text-sm">
          <summary className="cursor-pointer font-medium">The key goes in a special header</summary>
          <div className="mt-2"><Field label="Header name" name="header" maxLength={60} placeholder="Authorization: Bearer" hint="Leave empty for the usual one" /></div>
        </details>
        <Problem>{add.error?.message ?? (list.error && said(list.error))}</Problem>
        <Button type="submit" look="main" disabled={add.isPending}>{add.isPending ? "Checking it" : "Connect"}</Button>
      </form>
    </div>
  );
}

const rules: [Rule, string][] = [["allow", "Goes ahead"], ["ask", "Asks first"], ["off", "Off"]];

function Detail({ path, name, category }: { path: string; name: string; category: string }) {
  const { w } = useTeam();
  const qc = useQueryClient();
  const key = ["tool", path];
  const q = useQuery({ queryKey: key, queryFn: () => call<ToolDetail>("GET", path) });
  const save = useMutation({
    mutationFn: (d: ToolDetail) => call("PUT", `${path}/rules`, { shared: d.shared, rules: Object.fromEntries(d.actions.map((a) => [a.name, a.rule])) }),
    onMutate: (d) => { qc.setQueryData(key, d); },
    onSettled: () => qc.invalidateQueries({ queryKey: key }),
  });
  const conn = q.data?.connection;
  const check = useMutation({ mutationFn: () => call("POST", `/workspaces/${w.id}/connections/${conn!.id}/check`), onSettled: () => qc.invalidateQueries({ queryKey: key }) });
  const [sure, setSure] = useState(false);
  const remove = useMutation({
    mutationFn: () => call("DELETE", `/workspaces/${w.id}/connections/${conn!.id}`),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ["workspace", w.id] }); qc.invalidateQueries({ queryKey: ["connections", w.id] }); },
  });
  const d = q.data;
  if (!d) return <div className="mt-2 text-sm text-soft">{q.error ? <Problem>{said(q.error)}</Problem> : "Loading"}</div>;
  return (
    <div className="mt-3 space-y-4">
      {d.workbook && <Workbook category={category} book={d.workbook} done={() => qc.invalidateQueries({ queryKey: key })} />}
      <ul className="max-h-96 divide-y overflow-y-auto rounded-[10px] border">
        {d.actions.map((a) => (
          <li key={a.name} className="flex items-start justify-between gap-3 p-2.5">
            <div className="min-w-0"><p className="font-medium first-letter:uppercase">{a.title}</p><p className="line-clamp-2 text-sm text-soft">{a.changes ? "Can change things. " : "Only reads. "}{conn && a.description}</p></div>
            <select
              aria-label={`${a.title} rule`} className="field w-auto shrink-0 py-1.5" value={a.rule} disabled={save.isPending}
              onChange={(e) => save.mutate({ ...d, actions: d.actions.map((x) => (x.name === a.name ? { ...x, rule: e.target.value as Rule } : x)) })}
            >
              {rules.map(([id, label]) => <option key={id} value={id}>{label}</option>)}
            </select>
          </li>
        ))}
      </ul>
      {d.private && (
        <label className="flex gap-3">
          <input type="checkbox" className="mt-1 accent-(--leaf)" checked={d.shared} disabled={save.isPending} onChange={(e) => save.mutate({ ...d, shared: e.target.checked })} />
          <span><b className="block font-medium">Let the whole team use this, in any channel</b><span className="text-sm text-soft">When off, {name} only uses it for owners and admins, in a private chat.</span></span>
        </label>
      )}
      {conn && (
        <div className="flex flex-wrap items-center gap-2 text-sm">
          <span className="min-w-0 flex-1 truncate text-soft" title={conn.url}>{conn.url}</span>
          <Button disabled={check.isPending} onClick={() => check.mutate()}>{check.isPending ? "Checking" : "Check again"}</Button>
          {sure
            ? <><Button look="danger" disabled={remove.isPending} onClick={() => remove.mutate()}>Remove for every teammate</Button><Button look="quiet" onClick={() => setSure(false)}>Keep</Button></>
            : <Button look="danger" onClick={() => setSure(true)}>Remove</Button>}
        </div>
      )}
      <Problem>{save.error?.message ?? check.error?.message ?? remove.error?.message}</Problem>
    </div>
  );
}

function Workbook({ category, book, done }: { category: string; book: NonNullable<ToolDetail["workbook"]>; done: () => void }) {
  const { w } = useTeam();
  const file = useRef<HTMLInputElement>(null);
  const path = `/workspaces/${w.id}/workbooks/${category}`;
  const change = useMutation({ mutationFn: (f: File | null) => (f ? call("PUT", path, f) : call("POST", `${path}/undo`)), onSuccess: done });
  const plain = "inline-flex items-center gap-2 rounded-[10px] border bg-raised px-3.5 py-2 font-medium hover:bg-nest";
  return (
    <div>
      <div className="flex flex-wrap gap-2">
        <a className={plain} href={`/api${path}`} download><Download size={16} />Download</a>
        <Button disabled={change.isPending} onClick={() => file.current!.click()}><Upload size={16} />Use my own file</Button>
        {book.can_undo && <Button disabled={change.isPending} onClick={() => change.mutate(null)}><Undo2 size={16} />Undo last change</Button>}
        <input ref={file} type="file" hidden aria-label="Excel file" accept=".xlsx" onChange={(e) => { const f = e.target.files?.[0]; e.target.value = ""; if (f) change.mutate(f); }} />
      </div>
      <p className="mt-1.5 text-sm text-soft">Changed {new Date(book.updated_at).toLocaleString()}. Your own file replaces this one. The first row of each sheet must hold the column names.</p>
      <Problem>{change.error?.message}</Problem>
    </div>
  );
}
