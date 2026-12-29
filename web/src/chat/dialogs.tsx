import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Check, Copy } from "lucide-react";
import { useState } from "react";
import { call, type Bot, type Channel } from "../api";
import { RoleCard } from "../pages/NewTeam";
import { Button, Dialog, Egg, Field, Problem } from "../ui";
import { useTeam } from "./context";

export function CopyBox({ text, label }: { text: string; label: string }) {
  const [done, setDone] = useState(false);
  return (
    <div className="flex items-stretch overflow-hidden rounded-[10px] border bg-nest">
      <code className="min-w-0 flex-1 overflow-x-auto whitespace-pre px-3 py-2 text-[13px]">{text}</code>
      <button
        type="button" aria-label={label} className="border-l px-3 hover:bg-line"
        onClick={() => navigator.clipboard?.writeText(text).then(() => { setDone(true); setTimeout(() => setDone(false), 1500); })}
      >
        {done ? <Check size={17} className="text-leaf" /> : <Copy size={17} />}
      </button>
    </div>
  );
}

export function NewChannel({ onClose, onMade }: { onClose: () => void; onMade: (id: string) => void }) {
  const { w } = useTeam();
  const qc = useQueryClient();
  const make = useMutation({
    mutationFn: (f: FormData) => call<Channel>("POST", `/workspaces/${w.id}/channels`, { name: f.get("name"), topic: f.get("topic") }),
    onSuccess: async (c) => { await qc.invalidateQueries({ queryKey: ["workspace", w.id] }); onMade(c.id); onClose(); },
  });
  return (
    <Dialog title="New channel" onClose={onClose}>
      <form className="space-y-4" onSubmit={(e) => { e.preventDefault(); make.mutate(new FormData(e.currentTarget)); }}>
        <Field label="Name" name="name" required maxLength={40} placeholder="growth" autoFocus hint="Everyone on the team can read and join in" />
        <Field label="What it's for" name="topic" maxLength={200} />
        <Problem>{make.error?.message}</Problem>
        <Button type="submit" look="main" disabled={make.isPending}>Create channel</Button>
      </form>
    </Dialog>
  );
}

export function AddBot({ onClose }: { onClose: () => void }) {
  const { w, catalog } = useTeam();
  const qc = useQueryClient();
  const [pick, setPick] = useState("");
  const add = useMutation({
    mutationFn: () => call("POST", `/workspaces/${w.id}/bots`, { role_id: pick }),
    onSuccess: async () => { await qc.invalidateQueries({ queryKey: ["workspace", w.id] }); onClose(); },
  });
  const left = catalog.roles.filter((r) => !w.bots.some((b) => b.role_id === r.id));
  return (
    <Dialog title="Add an AI teammate" onClose={onClose} wide>
      {left.length === 0 ? <p>Every role is already on your team.</p> : (
        <div className="space-y-4">
          <div className="grid gap-3">{left.map((r) => <RoleCard key={r.id} role={r} categories={catalog.categories} picked={pick === r.id} onPick={() => setPick(r.id)} />)}</div>
          <Problem>{add.error?.message}</Problem>
          <Button look="main" disabled={!pick || add.isPending} onClick={() => add.mutate()}>Hatch teammate</Button>
        </div>
      )}
    </Dialog>
  );
}

export function Invite({ onClose }: { onClose: () => void }) {
  const { w } = useTeam();
  const [role, setRole] = useState("member");
  const make = useMutation({ mutationFn: () => call<{ url: string; max_uses: number }>("POST", `/workspaces/${w.id}/invites`, { role }) });
  return (
    <Dialog title={`Invite people to ${w.name}`} onClose={onClose}>
      <fieldset className="space-y-2" disabled={!!make.data}>
        <legend className="mb-1 font-medium">They join as</legend>
        {[["member", "Member", "Chats and gives work to AI teammates"], ["admin", "Admin", "Can also add people and AI teammates, and choose tools"]].map(([id, name, what]) => (
          <label key={id} className="flex gap-3 rounded-[10px] border p-3">
            <input type="radio" name="role" checked={role === id} onChange={() => setRole(id!)} className="mt-1 accent-(--leaf)" />
            <span><b className="block">{name}</b><span className="text-soft">{what}</span></span>
          </label>
        ))}
      </fieldset>
      <div className="mt-4 space-y-3">
        <Problem>{make.error?.message}</Problem>
        {make.data ? (
          <>
            <CopyBox text={make.data.url} label="Copy the invite link" />
            <p className="text-soft">Anyone with this link can join. It works for 7 days and up to {make.data.max_uses} people.</p>
          </>
        ) : <Button look="main" disabled={make.isPending} onClick={() => make.mutate()}>Make an invite link</Button>}
      </div>
    </Dialog>
  );
}

export function Computers({ onClose }: { onClose: () => void }) {
  const { w } = useTeam();
  const qc = useQueryClient();
  const pair = useMutation({ mutationFn: () => call<{ code: string; server: string }>("POST", `/workspaces/${w.id}/runners/pair`, {}) });
  const remove = useMutation({
    mutationFn: (id: string) => call("DELETE", `/workspaces/${w.id}/runners/${id}`),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["workspace", w.id] }),
  });
  const file = download(w.downloads);
  const run = file?.endsWith(".exe") ? ".\\crewhatch-runner.exe" : "./crewhatch-runner";
  return (
    <Dialog title="Your computers" onClose={onClose} wide>
      <p className="text-soft">A coding job runs with the coding agent you already use, on your own computer and in repositories you allow. Teammates can't start jobs on it.</p>
      {w.runners.length > 0 && (
        <ul className="mt-4 divide-y rounded-xl border">
          {w.runners.map((r) => (
            <li key={r.id} className="flex items-start justify-between gap-3 p-3">
              <div className="min-w-0">
                <b>{r.name}</b> <span className={r.online ? "text-leaf" : "text-soft"}>{r.online ? "connected" : "offline"}</span>
                <p className="text-sm text-soft">Agents: {r.agents.map((a) => a.name).join(", ") || "none found"}</p>
                <p className="text-sm text-soft">Repositories: {r.repos.map((x) => x.name).join(", ") || "none allowed yet"}</p>
              </div>
              <Button look="danger" onClick={() => remove.mutate(r.id)} disabled={remove.isPending}>Remove</Button>
            </li>
          ))}
        </ul>
      )}
      <div className="mt-5 space-y-3">
        <Problem>{pair.error?.message ?? remove.error?.message}</Problem>
        {!pair.data ? <Button look="main" disabled={pair.isPending} onClick={() => pair.mutate()}>{w.runners.length ? "Connect another computer" : "Connect this computer"}</Button> : (
          <ol className="list-decimal space-y-3 pl-5">
            <li>
              Get the runner. Open a terminal in the folder where you want to keep it.
              {file
                ? <div className="mt-1.5"><CopyBox label="Copy the download command" text={file.endsWith(".exe") ? `curl.exe -fo crewhatch-runner.exe ${pair.data.server}/downloads/${file}` : `curl -fo crewhatch-runner ${pair.data.server}/downloads/${file} && chmod +x crewhatch-runner`} /></div>
                : <p className="text-soft">This server has no ready-made runner for your system. The README says how to build one.</p>}
            </li>
            <li>Pair it. The code works once, for 10 minutes.<div className="mt-1.5"><CopyBox label="Copy the pairing command" text={`${run} pair --server ${pair.data.server} --code ${pair.data.code}`} /></div></li>
            <li>Allow a repository, then start the runner and leave it open.<div className="mt-1.5"><CopyBox label="Copy the start commands" text={`${run} repo add path/to/your/repo\n${run} run`} /></div></li>
          </ol>
        )}
      </div>
    </Dialog>
  );
}

/** Picks the runner for the computer this page is open on. */
function download(files: string[]): string | undefined {
  const ua = navigator.userAgent;
  const os = /Windows/.test(ua) ? "windows" : /Mac/.test(ua) ? "darwin" : "linux";
  // Browsers don't tell Macs apart, and nearly all sold since 2020 are arm64.
  const arch = os === "darwin" || /arm64|aarch64/i.test(ua) ? "arm64" : "amd64";
  return files.find((f) => f.includes(os) && f.includes(arch)) ?? files.find((f) => f.includes(os));
}

export function BotInfo({ bot, onClose }: { bot: Bot; onClose: () => void }) {
  const { w, role, catalog, admin } = useTeam();
  const qc = useQueryClient();
  const r = role(bot);
  const choose = useMutation({
    mutationFn: (v: { category: string; option: string }) => call("PUT", `/workspaces/${w.id}/bots/${bot.id}/tools/${v.category}`, { option_id: v.option }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["workspace", w.id] }),
  });
  if (!r) return null;
  return (
    <Dialog title={bot.name} onClose={onClose} wide>
      <div className="flex gap-4">
        <Egg color={r.color} size={72} />
        <div><p>{r.description}.</p><p className="mt-1 text-soft">Tag <span className="mention">@{bot.handle}</span> in a channel, or message {bot.name} directly.</p></div>
      </div>
      <h3 className="mt-6 font-semibold">Skills</h3>
      <ul className="mt-2 grid gap-2 sm:grid-cols-2">
        {r.skills.map((s) => <li key={s.name} className="rounded-[10px] border p-3"><b className="first-letter:uppercase inline-block">{s.name.replaceAll("-", " ")}</b><p className="text-sm text-soft">{s.description}</p></li>)}
      </ul>
      <h3 className="mt-6 font-semibold">Tools</h3>
      <p className="text-sm text-soft">Required tools are what this teammate needs for its full job. Choices are saved now, and signing in to them comes in the next phase of Crewhatch.</p>
      <Problem>{choose.error?.message}</Problem>
      <ul className="mt-2 divide-y rounded-xl border">
        {bot.tools.map((t) => {
          const c = catalog.categories.find((x) => x.id === t.category)!;
          const status = { connected: "Connected", chosen: "Chosen, not connected yet", empty: t.required ? "Needed" : "Optional" }[t.status];
          return (
            <li key={t.category} className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 p-3">
              <div className="min-w-0"><b>{c.name}</b> <span className={`text-sm ${t.status === "connected" ? "text-leaf" : "text-soft"}`}>{status}</span><p className="text-sm text-soft">{c.description}</p></div>
              {t.category === "coding_agent"
                ? <span className="text-sm">{t.option ? c.options.find((o) => o.id === t.option)?.name : "Connect your computer in the sidebar"}</span>
                : (
                  <select aria-label={`${c.name} tool`} className="field w-auto max-w-full" disabled={!admin || choose.isPending} value={t.option} onChange={(e) => choose.mutate({ category: t.category, option: e.target.value })}>
                    <option value="" disabled>Choose a tool</option>
                    {c.options.map((o) => <option key={o.id} value={o.id}>{o.name}</option>)}
                  </select>
                )}
            </li>
          );
        })}
      </ul>
      <h3 className="mt-6 font-semibold">Rules it follows</h3>
      <ul className="mt-2 list-disc space-y-1 pl-5">{r.rules.map((x) => <li key={x}>{x}</li>)}</ul>
    </Dialog>
  );
}
