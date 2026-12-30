import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Bell, Bookmark, Gauge, Hash, Laptop, Lock, ListChecks, LogOut, Plus, Search as Glass, Settings, UserPlus } from "lucide-react";
import { useNavigate } from "@tanstack/react-router";
import { useEffect, useState, type ReactNode } from "react";
import { call, type Channel } from "../api";
import { Egg, Face } from "../ui";
import { useTeam } from "./context";
import { ActivityLog } from "./ActivityLog";
import { Inbox } from "./Inbox";
import { Limits } from "./Limits";
import { Memory } from "./Memory";
import { TeamPeople } from "./People";
import { Search } from "./Search";
import { useNotices } from "./notices";
import { AddBot, Computers, NewChannel } from "./dialogs";

function Section({ title, add, children }: { title: string; add?: { label: string; go: () => void }; children: ReactNode }) {
  return (
    <section className="mt-5" aria-label={title}>
      <div className="flex items-center justify-between pl-2 pr-1">
        <h2 className="text-sm font-semibold text-soft">{title}</h2>
        {add && <button type="button" onClick={add.go} aria-label={add.label} title={add.label} className="rounded-md p-1 text-soft hover:bg-line hover:text-ink"><Plus size={16} /></button>}
      </div>
      <ul className="mt-1 space-y-px">{children}</ul>
    </section>
  );
}

function Plain({ icon, name, note }: { icon: ReactNode; name: string; note?: string }) {
  return <li className="flex items-center gap-2.5 px-2 py-1.5"><span className="grid w-6 shrink-0 place-items-center">{icon}</span><span className="truncate">{name}</span>{note && <span className="text-sm text-soft">{note}</span>}</li>;
}

function Row({ active, unread, onClick, icon, name, end }: { active: boolean; unread?: boolean; onClick: () => void; icon: ReactNode; name: string; end?: ReactNode }) {
  return (
    <li>
      <button
        type="button" onClick={onClick} aria-current={active ? "page" : undefined}
        className={`flex w-full items-center gap-2.5 rounded-lg px-2 py-1.5 text-left ${active ? "bg-leaf-wash font-semibold" : "hover:bg-line"} ${unread ? "font-bold" : ""}`}
      >
        <span className="grid w-6 shrink-0 place-items-center">{icon}</span>
        <span className="min-w-0 flex-1 truncate">{name}</span>
        {unread && <span className="size-2 rounded-full bg-leaf"><span className="sr-only">unread</span></span>}
        {end}
      </button>
    </li>
  );
}

export function Sidebar({ current, settings, open, onClose, onOpen }: { current: string; settings: boolean; open: boolean; onClose: () => void; onOpen: (channel: string) => void }) {
  const { w, me, role, admin, other, guest } = useTeam();
  const qc = useQueryClient();
  const navigate = useNavigate();
  const [dialog, setDialog] = useState<"channel" | "bot" | "invite" | "computers" | "activity" | "memory" | "limits" | "search" | "inbox" | null>(null);
  const notices = useNotices(w.id).data?.unread ?? 0;
  useEffect(() => {
    const f = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && !e.shiftKey && !e.altKey && e.key.toLowerCase() === "k" && !document.querySelector("dialog[open]")) { e.preventDefault(); setDialog("search"); }
    };
    addEventListener("keydown", f);
    return () => removeEventListener("keydown", f);
  }, []);
  const dm = useMutation({
    mutationFn: (to: { bot_id?: string; user_id?: string }) => call<Channel>("POST", `/workspaces/${w.id}/dms`, to),
    onSuccess: async (c) => {
      await qc.invalidateQueries({ queryKey: ["workspace", w.id] });
      onOpen(c.id);
      onClose();
    },
  });
  const out = useMutation({ mutationFn: () => call("POST", "/auth/logout"), onSuccess: () => { qc.clear(); location.assign("/sign-in"); } });
  const dms = w.channels.filter((c) => c.kind === "dm");
  const withBot = (id: string) => dms.find((c) => c.bot_ids.includes(id));
  const withPerson = (id: string) => dms.find((c) => !c.bot_ids.length && other(c).person?.id === id);
  const unread = (c?: Channel) => !!c && c.id !== current && c.top_seq > c.read_seq;
  const online = w.runners.some((r) => r.online);
  return (
    <>
      {open && <div className="fixed inset-0 z-20 bg-black/40 md:hidden" onClick={onClose} />}
      <nav aria-label="Team" className={`fixed inset-y-0 left-0 z-30 flex w-72 shrink-0 flex-col border-r bg-nest transition-transform md:static md:w-64 md:translate-x-0 ${open ? "" : "invisible -translate-x-full md:visible"}`}>
        <div className="flex items-center gap-2.5 px-4 pb-1 pt-4">
          <Egg color="amber" size={34} />
          <h1 className="min-w-0 truncate font-display text-lg font-bold">{w.name}</h1>
        </div>
        <div className="min-h-0 flex-1 overflow-y-auto px-2 pb-4">
          <ul className="mt-3 space-y-px">
            <Row active={false} onClick={() => setDialog("search")} icon={<Glass size={17} />} name="Search" />
            <Row active={false} onClick={() => setDialog("inbox")} icon={<Bell size={17} />} name="Notifications" end={notices > 0 && <span className="rounded-full bg-leaf px-2 text-sm font-semibold text-paper">{notices > 99 ? "99+" : notices}<span className="sr-only"> unread</span></span>} />
          </ul>
          <Section title="Channels" add={guest ? undefined : { label: "New channel", go: () => setDialog("channel") }}>
            {w.channels.filter((c) => c.kind === "channel").map((c) => (
              <Row key={c.id} active={c.id === current} unread={unread(c)} onClick={() => { onOpen(c.id); onClose(); }} icon={c.private ? <Lock size={15} aria-label="Private channel" /> : <Hash size={17} />} name={c.name} />
            ))}
          </Section>
          <Section title="AI teammates" add={admin ? { label: "Add an AI teammate", go: () => setDialog("bot") } : undefined}>
            {w.bots.map((b) => {
              const c = withBot(b.id);
              if (guest) return <Plain key={b.id} icon={<Egg color={role(b)?.color ?? ""} size={26} />} name={b.name} />;
              return <Row key={b.id} active={c?.id === current} unread={unread(c)} onClick={() => dm.mutate({ bot_id: b.id })} icon={<Egg color={role(b)?.color ?? ""} size={26} />} name={b.name} />;
            })}
          </Section>
          <Section title="People" add={admin ? { label: "People and invites", go: () => setDialog("invite") } : undefined}>
            {w.members.map((m) => {
              const c = withPerson(m.id);
              const icon = <span className="relative"><Face name={m.name} size={24} />{m.online && <span className="absolute -bottom-0.5 -right-0.5 size-2.5 rounded-full border-2 border-nest bg-leaf"><span className="sr-only">online</span></span>}</span>;
              // Guests have no private chats, on either side.
              return m.id === me.id || guest || m.role === "guest"
                ? <Plain key={m.id} icon={icon} name={m.name} note={m.id === me.id ? "you" : m.role === "guest" ? "guest" : ""} />
                : <Row key={m.id} active={c?.id === current} unread={unread(c)} onClick={() => dm.mutate({ user_id: m.id })} icon={icon} name={m.name} />;
            })}
          </Section>
        </div>
        <div className="border-t p-2">
          {!guest && <><button type="button" onClick={() => setDialog("computers")} className="flex w-full items-center gap-2.5 rounded-lg px-2 py-2 text-left hover:bg-line">
            <Laptop size={18} className={online ? "text-leaf" : "text-soft"} />
            {w.runners.length ? (online ? "Your computer is connected" : "Your computer is offline") : "Connect a computer"}
          </button>
          <button type="button" onClick={() => setDialog("memory")} className="flex w-full items-center gap-2.5 rounded-lg px-2 py-2 text-left hover:bg-line"><Bookmark size={18} className="text-soft" />Team memory</button></>}
          {admin && <button type="button" onClick={() => setDialog("invite")} className="flex w-full items-center gap-2.5 rounded-lg px-2 py-2 text-left hover:bg-line"><UserPlus size={18} className="text-soft" />People and invites</button>}
          {admin && <button type="button" onClick={() => setDialog("activity")} className="flex w-full items-center gap-2.5 rounded-lg px-2 py-2 text-left hover:bg-line"><ListChecks size={18} className="text-soft" />Tool activity</button>}
          {admin && <button type="button" onClick={() => setDialog("limits")} className="flex w-full items-center gap-2.5 rounded-lg px-2 py-2 text-left hover:bg-line"><Gauge size={18} className="text-soft" />Usage and limits</button>}
          {admin && <button type="button" aria-current={settings ? "page" : undefined} onClick={() => { navigate({ to: "/w/$workspace/settings", params: { workspace: w.id } }); onClose(); }} className={`flex w-full items-center gap-2.5 rounded-lg px-2 py-2 text-left ${settings ? "bg-leaf-wash font-semibold" : "hover:bg-line"}`}><Settings size={18} className="text-soft" />Settings{!w.model.real && <span className="ml-auto size-2 rounded-full bg-yolk"><span className="sr-only">needs an AI provider</span></span>}</button>}
          <button type="button" onClick={() => out.mutate()} className="flex w-full items-center gap-2.5 rounded-lg px-2 py-2 text-left hover:bg-line"><LogOut size={18} className="text-soft" />Sign out</button>
        </div>
      </nav>
      {dialog === "channel" && <NewChannel onClose={() => setDialog(null)} onMade={onOpen} />}
      {dialog === "bot" && <AddBot onClose={() => setDialog(null)} />}
      {dialog === "invite" && <TeamPeople onClose={() => setDialog(null)} />}
      {dialog === "activity" && <ActivityLog onClose={() => setDialog(null)} />}
      {dialog === "search" && <Search current={current} onClose={() => setDialog(null)} />}
      {dialog === "inbox" && <Inbox onClose={() => setDialog(null)} />}
      {dialog === "memory" && <Memory onClose={() => setDialog(null)} />}
      {dialog === "limits" && <Limits onClose={() => setDialog(null)} />}
      {dialog === "computers" && <Computers onClose={() => setDialog(null)} />}
    </>
  );
}
