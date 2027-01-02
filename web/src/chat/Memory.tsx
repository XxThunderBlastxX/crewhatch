import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { call, said, type Note } from "../api";
import { Button, Dialog, Problem } from "../ui";
import { useTeam } from "./context";

const date = new Intl.DateTimeFormat(undefined, { year: "numeric", month: "short", day: "numeric" });
const most = 500;

/** Everything AI teammates were told to remember, for people to check and correct. */
export function Memory({ onClose }: { onClose: () => void }) {
  const { w } = useTeam();
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ["notes", w.id], queryFn: () => call<{ notes: Note[] }>("GET", `/workspaces/${w.id}/notes`), staleTime: 0 });
  const [text, setText] = useState("");
  const [place, setPlace] = useState("team");
  const add = useMutation({
    mutationFn: () => {
      const [level, id] = place.split(":");
      return call("POST", `/workspaces/${w.id}/notes`, { text, level, channel_id: level === "channel" ? id : null, bot_id: level === "bot" ? id : null });
    },
    onSuccess: () => { setText(""); return qc.invalidateQueries({ queryKey: ["notes", w.id] }); },
  });
  const list = q.data?.notes ?? [];
  const shared = list.filter((n) => n.level !== "private");
  const own = list.filter((n) => n.level === "private");
  return (
    <Dialog title="Team memory" onClose={onClose} wide>
      <p className="text-soft">AI teammates read these notes before they answer. To save a note, start with “remember” after the teammate’s tag, or at the start of a direct message. Teammates they ask for help cannot save notes. Keep HR, finance and legal facts out.</p>
      <form className="mt-4 space-y-2" onSubmit={(e) => { e.preventDefault(); add.mutate(); }}>
        <label htmlFor="note" className="block font-medium">Add a note</label>
        <textarea id="note" className="field" rows={2} maxLength={most} required value={text} onChange={(e) => setText(e.target.value)} placeholder="We write in British English" />
        <div className="flex flex-wrap items-center gap-2">
          <select aria-label="Who the note is for" className="field w-auto! max-w-full" value={place} onChange={(e) => setPlace(e.target.value)}>
            <option value="team">For the whole team</option>
            <option value="private">Only for me, in private chats</option>
            <optgroup label="One channel">{w.channels.filter((c) => c.kind === "channel").map((c) => <option key={c.id} value={`channel:${c.id}`}>#{c.name}</option>)}</optgroup>
            <optgroup label="One teammate">{w.bots.map((b) => <option key={b.id} value={`bot:${b.id}`}>{b.name}</option>)}</optgroup>
          </select>
          <Button type="submit" look="main" disabled={!text.trim() || add.isPending}>Add note</Button>
        </div>
        <Problem>{add.error && said(add.error)}</Problem>
      </form>
      <Problem>{q.error && said(q.error)}</Problem>
      {q.isSuccess && !shared.length && <p className="mt-5">Nothing is saved for the team yet.</p>}
      {shared.length > 0 && <Notes title="Shared with the team" list={shared} />}
      {own.length > 0 && <Notes title="Only you can see these" list={own} />}
    </Dialog>
  );
}

function Notes({ title, list }: { title: string; list: Note[] }) {
  return (
    <section className="mt-5" aria-label={title}>
      <h3 className="font-semibold">{title}</h3>
      <ul className="mt-2 divide-y rounded-xl border">{list.map((n) => <Item key={n.id} n={n} />)}</ul>
    </section>
  );
}

function Item({ n }: { n: Note }) {
  const { w, me, admin, bot, person } = useTeam();
  const qc = useQueryClient();
  const [edit, setEdit] = useState<string | null>(null);
  const change = useMutation({
    mutationFn: (v: { text: string; share?: boolean } | null) => call(v ? "PUT" : "DELETE", `/workspaces/${w.id}/notes/${n.id}`, v ?? undefined),
    onSuccess: () => { setEdit(null); return qc.invalidateQueries({ queryKey: ["notes", w.id] }); },
  });
  const mine = n.user_id === me.id;
  const who = mine ? "you" : person(n.user_id)?.name ?? "someone who left";
  const place = n.level === "channel" ? `#${w.channels.find((c) => c.id === n.channel_id)?.name ?? "a channel"}, ` : n.level === "bot" ? `Only for ${bot(n.bot_id)?.name ?? "one teammate"}, ` : "";
  const source = n.written_by ? `saved by ${bot(n.written_by)?.name ?? "a teammate"} for ${who}` : `written by ${who}`;
  const line = `${place}${source}, ${date.format(new Date(n.updated_at))}`;
  return (
    <li className="p-3">
      {edit === null ? <p className="whitespace-pre-wrap wrap-anywhere">{n.text}</p> : (
        <form className="space-y-2" onSubmit={(e) => { e.preventDefault(); change.mutate({ text: edit }); }}>
          <textarea aria-label="Note" autoFocus className="field" rows={3} maxLength={most} required value={edit} onChange={(e) => setEdit(e.target.value)} />
          <div className="flex gap-2"><Button type="submit" look="main" disabled={!edit.trim() || change.isPending}>Save</Button><Button look="quiet" onClick={() => setEdit(null)}>Cancel</Button></div>
        </form>
      )}
      <div className="mt-1 flex flex-wrap items-center gap-x-3 text-sm text-soft">
        <span className="first-letter:uppercase">{line}</span>
        {(mine || admin) && edit === null && (
          <span className="flex gap-3">
            <button type="button" className="font-medium underline hover:text-ink" onClick={() => setEdit(n.text)}>Edit</button>
            {n.level === "private" && <button type="button" className="font-medium underline hover:text-ink" disabled={change.isPending} onClick={() => change.mutate({ text: n.text, share: true })}>Share with the team</button>}
            <button type="button" className="font-medium underline hover:text-ink" disabled={change.isPending} onClick={() => change.mutate(null)}>Delete</button>
          </span>
        )}
      </div>
      <Problem>{change.error && said(change.error)}</Problem>
    </li>
  );
}
