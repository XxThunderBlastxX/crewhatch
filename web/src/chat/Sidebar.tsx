import { useQueryClient, useMutation } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Bell, Bookmark, ChevronDown, Gauge, Hash, Laptop, ListChecks, Lock, LogOut, Plus, Search as Glass, Settings, UserPlus, type LucideIcon } from "lucide-react";
import { useEffect, useState, type ReactNode } from "react";
import { call, type Channel } from "../api";
import { useBusy } from "../live";
import { Hatchling, Mark } from "../looks";
import { About } from "../pages/Sign";
import { Face, Menu } from "../ui";
import { useOpenChat, useTeam } from "./context";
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
      <div className="flex h-7 items-center justify-between pl-2.5 pr-1">
        <h2 className="text-[13px] font-medium text-soft">{title}</h2>
        {add && <button type="button" onClick={add.go} aria-label={add.label} title={add.label} className="grid size-7 place-items-center rounded-lg text-soft hover:bg-nest hover:text-ink"><Plus size={16} /></button>}
      </div>
      <ul className="mt-0.5 space-y-0.5">{children}</ul>
    </section>
  );
}

/** One chat. Without onClick it is only a name, for people you can't message. */
function Row({ active, unread, onClick, icon, name, under, note }: { active?: boolean; unread?: boolean; onClick?: () => void; icon: ReactNode; name: string; under?: ReactNode; note?: string }) {
  const inside = (
    <>
      <span className={`grid shrink-0 place-items-center ${under ? "w-9" : "w-6"}`}>{icon}</span>
      <span className="min-w-0 flex-1">
        <span className={`block truncate ${unread ? "font-semibold text-ink" : active ? "text-ink" : "text-ink/85"}`}>{name}{note && <span className="ml-1.5 text-sm text-soft">{note}</span>}</span>
        {under && <span className="block truncate text-[13px] leading-tight text-soft">{under}</span>}
      </span>
      {unread && <span className="size-2 shrink-0 rounded-full bg-yolk"><span className="sr-only">unread</span></span>}
    </>
  );
  const shape = "flex w-full items-center gap-2.5 rounded-xl px-2 py-1.5 text-left";
  return <li>{onClick ? <button type="button" onClick={onClick} aria-current={active ? "page" : undefined} className={`${shape} transition-colors ${active ? "bg-nest" : "hover:bg-raised"}`}>{inside}</button> : <span className={shape}>{inside}</span>}</li>;
}

type Page = "channel" | "bot" | "invite" | "computers" | "activity" | "memory" | "limits" | "search" | "inbox";
export type Place = { name: string; icon: LucideIcon; go: () => void };

export function Sidebar({ current, settings, open, onClose, onOpen }: { current: string; settings: boolean; open: boolean; onClose: () => void; onOpen: (channel: string) => void }) {
  const { w, me, role, admin, other, guest } = useTeam();
  const qc = useQueryClient();
  const navigate = useNavigate();
  const [dialog, setDialog] = useState<Page | null>(null);
  const notices = useNotices(w.id).data?.unread ?? 0;
  useEffect(() => {
    const f = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && !e.shiftKey && !e.altKey && e.key.toLowerCase() === "k" && !document.querySelector("dialog[open]")) { e.preventDefault(); setDialog("search"); }
    };
    addEventListener("keydown", f);
    return () => removeEventListener("keydown", f);
  }, []);
  const busy = useBusy();
  const dm = useOpenChat((c) => { onOpen(c); onClose(); });
  const out = useMutation({ mutationFn: () => call("POST", "/auth/logout"), onSuccess: () => { qc.clear(); location.assign("/sign-in"); } });
  const dms = w.channels.filter((c) => c.kind === "dm");
  const withBot = (id: string) => dms.find((c) => c.bot_ids.includes(id));
  const withPerson = (id: string) => dms.find((c) => !c.bot_ids.length && other(c).person?.id === id);
  const unread = (c?: Channel) => !!c && c.id !== current && c.top_seq > c.read_seq;
  const online = w.runners.some((r) => r.online);
  const coder = w.bots.some((b) => role(b)?.needs.includes("coding_agent"));
  // The same list is in the menu under the team's name and in search.
  const places: Place[] = [
    ...(guest ? [] : [{ name: "Team memory", icon: Bookmark, go: () => setDialog("memory") }, { name: "Your computers", icon: Laptop, go: () => setDialog("computers") }]),
    ...(admin ? [
      { name: "People and invites", icon: UserPlus, go: () => setDialog("invite") },
      { name: "Tool activity", icon: ListChecks, go: () => setDialog("activity") },
      { name: "Usage and limits", icon: Gauge, go: () => setDialog("limits") },
      { name: "Settings", icon: Settings, go: () => { navigate({ to: "/w/$workspace/settings", params: { workspace: w.id } }); onClose(); } },
    ] : []),
  ];
  const needsModel = admin && !w.model.real;
  const item = "flex w-full items-center gap-3 rounded-xl px-3 py-2 text-left hover:bg-nest";
  return (
    <>
      {open && <div className="fixed inset-0 z-20 bg-black/60 md:hidden" onClick={onClose} />}
      <nav aria-label="Team" className={`fixed inset-y-0 left-0 z-30 flex w-72 shrink-0 flex-col bg-void transition-transform max-md:border-r md:static md:translate-x-0 ${open ? "" : "invisible -translate-x-full md:visible"}`}>
        <div className="flex items-center gap-1 px-3 pt-3">
          <button type="button" popoverTarget="team-menu" className="flex min-w-0 flex-1 items-center gap-2.5 rounded-xl px-1.5 py-1.5 text-left hover:bg-raised">
            <Mark size={30} />
            <h1 className="min-w-0 truncate text-[17px] font-semibold">{w.name}</h1>
            <ChevronDown size={16} className="shrink-0 text-soft" aria-label="Team menu" />
            {needsModel && <span className="size-2 shrink-0 rounded-full bg-yolk"><span className="sr-only">needs an AI provider</span></span>}
          </button>
          <button type="button" onClick={() => setDialog("inbox")} aria-label={notices ? `Notifications, ${notices} unread` : "Notifications"} title="Notifications" className="icon relative">
            <Bell size={18} />
            {notices > 0 && <span aria-hidden className="absolute -right-0.5 -top-0.5 min-w-[18px] rounded-full bg-yolk px-1 text-center text-[11px] font-bold leading-[18px] text-yolk-ink">{notices > 99 ? "99+" : notices}</span>}
          </button>
        </div>
        <Menu id="team-menu" className="left-3 top-14">
          {places.map((p) => (
            <button key={p.name} type="button" onClick={p.go} aria-current={settings && p.name === "Settings" ? "page" : undefined} className={item}>
              <p.icon size={17} className="text-soft" />{p.name}
              {p.name === "Settings" && needsModel && <span className="ml-auto text-sm text-yolk">Needs an AI provider</span>}
            </button>
          ))}
          {places.length > 0 && <hr className="mx-2 my-1.5" />}
          <p className="truncate px-3 pb-1 pt-1.5 text-[13px] text-soft">{me.email}</p>
          <button type="button" onClick={() => out.mutate()} className={item}><LogOut size={17} className="text-soft" />Sign out</button>
          <About className="mt-1 border-t px-3 pb-1 pt-2.5" />
        </Menu>
        <div className="px-3 pt-3">
          <button type="button" onClick={() => setDialog("search")} className="flex w-full items-center gap-2.5 rounded-xl bg-raised px-3 py-2 text-left text-soft hover:bg-nest hover:text-ink"><Glass size={16} /><span className="flex-1">Search or jump to</span><kbd className="font-sans text-[13px] pointer-coarse:hidden">{/Mac/.test(navigator.userAgent) ? "⌘K" : "Ctrl K"}</kbd></button>
        </div>
        <div className="min-h-0 flex-1 overflow-y-auto px-3 pb-4">
          <Section title="Channels" add={guest ? undefined : { label: "New channel", go: () => setDialog("channel") }}>
            {w.channels.filter((c) => c.kind === "channel").map((c) => (
              <Row key={c.id} active={c.id === current} unread={unread(c)} onClick={() => { onOpen(c.id); onClose(); }} icon={c.private ? <Lock size={15} className="text-soft" aria-label="Private channel" /> : <Hash size={17} className="text-soft" />} name={c.name} />
            ))}
          </Section>
          <Section title="AI teammates" add={admin ? { label: "Add an AI teammate", go: () => setDialog("bot") } : undefined}>
            {w.bots.map((b) => {
              const c = withBot(b.id);
              const now = busy.get(b.id);
              return <Row key={b.id} active={!!c && c.id === current} unread={unread(c)} onClick={guest ? undefined : () => dm.mutate({ bot_id: b.id })} icon={<Hatchling role={role(b)} size={36} mood={now} />} name={b.name} under={now === "working" ? <span className="text-leaf">Working</span> : now === "asking" ? <span className="text-yolk">Needs a yes</span> : role(b)?.title} />;
            })}
          </Section>
          <Section title="People" add={admin ? { label: "People and invites", go: () => setDialog("invite") } : undefined}>
            {w.members.map((m) => {
              const c = withPerson(m.id);
              // Guests have no private chats, on either side.
              const alone = m.id === me.id || guest || m.role === "guest";
              return (
                <Row
                  key={m.id} active={!!c && c.id === current} unread={!alone && unread(c)} onClick={alone ? undefined : () => dm.mutate({ user_id: m.id })} name={m.name} note={m.id === me.id ? "you" : m.role === "guest" ? "guest" : ""}
                  icon={<span className="relative"><Face name={m.name} size={26} />{m.online && <span className="absolute -bottom-0.5 -right-0.5 size-2.5 rounded-full border-2 border-void bg-leaf"><span className="sr-only">online</span></span>}</span>}
                />
              );
            })}
          </Section>
        </div>
        {!guest && coder && (
          <div className="p-3">
            <button type="button" onClick={() => setDialog("computers")} className="flex w-full items-center gap-2.5 rounded-xl border px-3 py-2 text-left text-sm hover:bg-raised">
              <Laptop size={17} className={online ? "text-leaf" : "text-soft"} />
              {w.runners.length ? (online ? "Your computer is connected" : "Your computer is offline") : "Connect a computer"}
            </button>
          </div>
        )}
      </nav>
      {dialog === "channel" && <NewChannel onClose={() => setDialog(null)} onMade={onOpen} />}
      {dialog === "bot" && <AddBot onClose={() => setDialog(null)} />}
      {dialog === "invite" && <TeamPeople onClose={() => setDialog(null)} />}
      {dialog === "activity" && <ActivityLog onClose={() => setDialog(null)} />}
      {dialog === "search" && <Search current={current} places={places} onClose={() => setDialog(null)} />}
      {dialog === "inbox" && <Inbox onClose={() => setDialog(null)} />}
      {dialog === "memory" && <Memory onClose={() => setDialog(null)} />}
      {dialog === "limits" && <Limits onClose={() => setDialog(null)} />}
      {dialog === "computers" && <Computers onClose={() => setDialog(null)} />}
    </>
  );
}
