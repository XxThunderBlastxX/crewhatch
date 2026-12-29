import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { call, said, type Channel, type Member } from "../api";
import { Button, Dialog, Face, Problem } from "../ui";
import { CopyBox } from "./dialogs";
import { useTeam } from "./context";

const roles = { owner: "Owner", admin: "Admin", member: "Member", guest: "Guest" };

/** Asks once more before someone loses access. */
function Remove({ what, ask, busy, go }: { what: string; ask: string; busy: boolean; go: () => void }) {
  const [sure, setSure] = useState(false);
  return sure ? (
    <span className="flex gap-3 text-sm">
      <button type="button" disabled={busy} onClick={go} className="font-medium text-alarm underline">{ask}</button>
      <button type="button" onClick={() => setSure(false)} className="text-soft underline">Cancel</button>
    </span>
  ) : <button type="button" aria-label={what} onClick={() => setSure(true)} className="text-sm font-medium text-soft underline hover:text-ink">Remove</button>;
}

function Person({ m, children }: { m: Member; children?: React.ReactNode }) {
  const { me } = useTeam();
  return (
    <li className="flex flex-wrap items-center gap-x-3 gap-y-1 p-3">
      <Face name={m.name} size={28} />
      <span className="min-w-0 flex-1 truncate">{m.name} {m.id === me.id && <span className="text-soft">you</span>}</span>
      <span className="text-sm text-soft">{roles[m.role]}</span>
      {children}
    </li>
  );
}

export function Checks({ list, picked, onChange }: { list: Member[]; picked: string[]; onChange: (ids: string[]) => void }) {
  return (
    <ul className="max-h-60 divide-y overflow-y-auto rounded-xl border">
      {list.map((m) => (
        <li key={m.id}>
          <label className="flex items-center gap-3 px-3 py-2 hover:bg-nest">
            <input type="checkbox" className="accent-(--leaf)" checked={picked.includes(m.id)} onChange={(e) => onChange(e.target.checked ? [...picked, m.id] : picked.filter((x) => x !== m.id))} />
            <Face name={m.name} size={24} /><span className="min-w-0 flex-1 truncate">{m.name}</span>{m.role === "guest" && <span className="text-sm text-soft">Guest</span>}
          </label>
        </li>
      ))}
    </ul>
  );
}

/** Who is in a channel. */
export function ChannelPeople({ channel, onClose }: { channel: Channel; onClose: () => void }) {
  const { w, me, admin, guest, inside } = useTeam();
  const qc = useQueryClient();
  const [picked, setPicked] = useState<string[]>([]);
  const done = () => qc.invalidateQueries({ queryKey: ["workspace", w.id] });
  const add = useMutation({ mutationFn: () => call("POST", `/channels/${channel.id}/people`, { user_ids: picked }), onSuccess: () => { setPicked([]); return done(); } });
  const remove = useMutation({
    mutationFn: (id: string) => call("DELETE", `/channels/${channel.id}/people/${id}`),
    onSuccess: (_, id) => { if (id === me.id) onClose(); return done(); },
  });
  const here = inside(channel);
  const listed = channel.private ? here : here.filter((m) => m.role === "guest");
  const others = w.members.filter((m) => !here.includes(m) && (m.role !== "guest" || admin));
  const boss = admin || (channel.created_by === me.id && !guest);
  return (
    <Dialog title={`People in #${channel.name}`} onClose={onClose}>
      <p className="text-soft">{channel.private ? "Only these people can find and read this channel. AI teammates come in when someone here tags them." : guest ? "Everyone on the team can read this channel, and so can these guests." : "Everyone on the team can read this channel. Guests can only if they are listed here."}</p>
      {listed.length > 0 && (
        <ul className="mt-3 divide-y rounded-xl border">
          {listed.map((m) => <Person key={m.id} m={m}>{boss && m.id !== me.id && <Remove what={`Remove ${m.name} from this channel`} ask="Remove from channel" busy={remove.isPending} go={() => remove.mutate(m.id)} />}</Person>)}
        </ul>
      )}
      <Problem>{remove.error && said(remove.error)}</Problem>
      {!guest && others.length > 0 && (
        <section className="mt-5 space-y-2" aria-label="Add people">
          <h3 className="font-semibold">{channel.private ? "Add people" : "Add guests"}</h3>
          <p className="text-soft">They can read everything here, also what was written before.</p>
          <Checks list={others} picked={picked} onChange={setPicked} />
          <Problem>{add.error && said(add.error)}</Problem>
          <Button look="main" disabled={!picked.length || add.isPending} onClick={() => add.mutate()}>Add</Button>
        </section>
      )}
      {listed.some((m) => m.id === me.id) && (
        <div className="mt-5 border-t pt-4"><Leave busy={remove.isPending} go={() => remove.mutate(me.id)} /></div>
      )}
    </Dialog>
  );
}

function Leave({ busy, go }: { busy: boolean; go: () => void }) {
  const [sure, setSure] = useState(false);
  if (!sure) return <Button onClick={() => setSure(true)}>Leave channel</Button>;
  return <div className="flex flex-wrap items-center gap-2"><p className="w-full">You won't be able to read it until someone adds you again.</p><Button disabled={busy} onClick={go}>Leave channel</Button><Button look="quiet" onClick={() => setSure(false)}>Stay</Button></div>;
}

/** Invite links, and everyone on the team. For admins. */
export function TeamPeople({ onClose }: { onClose: () => void }) {
  const { w, me } = useTeam();
  const qc = useQueryClient();
  const [role, setRole] = useState("member");
  const [where, setWhere] = useState<string[]>([]);
  const make = useMutation({ mutationFn: () => call<{ url: string; max_uses: number }>("POST", `/workspaces/${w.id}/invites`, { role, channel_ids: role === "guest" ? where : [] }) });
  const remove = useMutation({ mutationFn: (id: string) => call("DELETE", `/workspaces/${w.id}/members/${id}`), onSuccess: () => qc.invalidateQueries({ queryKey: ["workspace", w.id] }) });
  const channels = w.channels.filter((c) => c.kind === "channel");
  return (
    <Dialog title={`People in ${w.name}`} onClose={onClose}>
      <fieldset className="space-y-2" disabled={!!make.data}>
        <legend className="mb-1 font-medium">Invite someone as</legend>
        {[
          ["member", "Member", "Chats and gives work to AI teammates"],
          ["admin", "Admin", "Can also add people and AI teammates, and choose tools"],
          ["guest", "Guest", "Someone from outside. Sees only the channels you pick, and can't use the team's tools or memory"],
        ].map(([id, name, what]) => (
          <label key={id} className="flex gap-3 rounded-[10px] border p-3">
            <input type="radio" name="role" checked={role === id} onChange={() => setRole(id!)} className="mt-1 accent-(--leaf)" />
            <span><b className="block">{name}</b><span className="text-soft">{what}</span></span>
          </label>
        ))}
        {role === "guest" && (
          <div className="pt-2">
            <p className="font-medium">Channels they can read, with everything written there so far</p>
            <ul className="mt-1 max-h-48 divide-y overflow-y-auto rounded-xl border">
              {channels.map((c) => (
                <li key={c.id}><label className="flex items-center gap-3 px-3 py-2 hover:bg-nest">
                  <input type="checkbox" className="accent-(--leaf)" checked={where.includes(c.id)} onChange={(e) => setWhere(e.target.checked ? [...where, c.id] : where.filter((x) => x !== c.id))} />
                  <span className="min-w-0 flex-1 truncate">#{c.name}</span>{c.private && <span className="text-sm text-soft">Private</span>}
                </label></li>
              ))}
            </ul>
          </div>
        )}
      </fieldset>
      <div className="mt-4 space-y-3">
        <Problem>{make.error && said(make.error)}</Problem>
        {make.data ? (
          <>
            <CopyBox text={make.data.url} label="Copy the invite link" />
            <p className="text-soft">{make.data.max_uses === 1 ? "The first person who opens this link can join, so send it only to them. It works for 7 days." : `Anyone with this link can join. It works for 7 days and up to ${make.data.max_uses} people.`}</p>
            <Button onClick={() => make.reset()}>Make another</Button>
          </>
        ) : <Button look="main" disabled={make.isPending || (role === "guest" && !where.length)} onClick={() => make.mutate()}>Make an invite link</Button>}
      </div>
      <section className="mt-6" aria-label="Already here">
        <h3 className="font-semibold">Already here</h3>
        <ul className="mt-2 divide-y rounded-xl border">
          {w.members.map((m) => (
            <Person key={m.id} m={m}>
              {m.id !== me.id && m.role !== "owner" && (m.role !== "admin" || w.role === "owner") && <Remove what={`Remove ${m.name} from the team`} ask="Remove from team" busy={remove.isPending} go={() => remove.mutate(m.id)} />}
            </Person>
          ))}
        </ul>
        <Problem>{remove.error && said(remove.error)}</Problem>
      </section>
    </Dialog>
  );
}
