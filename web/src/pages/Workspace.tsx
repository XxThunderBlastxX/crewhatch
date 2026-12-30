import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Navigate, useNavigate, useParams, useSearch } from "@tanstack/react-router";
import { useCallback, useEffect, useMemo, useState } from "react";
import { Refused, call, type Workspace } from "../api";
import { ChannelView } from "../chat/Channel";
import { Sidebar } from "../chat/Sidebar";
import { Context } from "../chat/context";
import { looking, popUp, useNotices, wordsFor } from "../chat/notices";
import { useLive } from "../live";
import { useMe } from "../main";
import { Button, Waiting } from "../ui";
import { useCatalog } from "./NewTeam";
import { Settings } from "./Settings";

export function WorkspacePage({ settings = false }: { settings?: boolean }) {
  const { workspace, channel } = useParams({ strict: false }) as { workspace: string; channel?: string };
  const me = useMe();
  if (me.data === null) return <Navigate to="/sign-in" replace />;
  if (me.isPending) return <Waiting what="Opening your team" />;
  return <Open key={workspace} id={workspace} channel={channel} settings={settings} />;
}

function Open({ id, channel, settings }: { id: string; channel?: string; settings: boolean }) {
  const me = useMe().data!;
  const navigate = useNavigate();
  const catalog = useCatalog();
  const { thread, m } = useSearch({ strict: false }) as { thread?: string; m?: string };
  const qc = useQueryClient();
  const [menu, setMenu] = useState(false);
  const w = useQuery({ queryKey: ["workspace", id], queryFn: () => call<Workspace>("GET", `/workspaces/${id}`) });
  const go = useCallback((c: string, thread?: string | null, m?: string) => {
    navigate({ to: "/w/$workspace/c/$channel", params: { workspace: id, channel: c }, search: { thread: thread ?? undefined, m } });
  }, [navigate, id]);
  // The jump is over once it happened, so it leaves the address.
  const show = useCallback((thread?: string) => {
    navigate({ to: "/w/$workspace/c/$channel", params: { workspace: id, channel: channel! }, search: { thread }, replace: !!m });
  }, [navigate, id, channel, m]);
  const up = useLive(id, (n) => {
    if (looking(n.channel_id, n.thread_id)) return;
    const who = w.data?.bots.find((b) => b.id === n.from_bot)?.name ?? w.data?.members.find((x) => x.id === n.from_user)?.name ?? "Someone";
    popUp(wordsFor(n, who), n.body, n.message_id, () => go(n.channel_id, n.thread_id, n.message_id));
  });
  const notices = useNotices(id).data?.unread ?? 0;
  useEffect(() => { if (w.data) localStorage.setItem("workspace", id); }, [w.data, id]);
  useEffect(() => setMenu(false), [channel, settings]);
  // What was loaded from a channel goes away with access to it.
  useEffect(() => {
    if (!w.data) return;
    const mine = new Set(w.data.channels.map((c) => c.id));
    for (const kind of ["messages", "thread"]) qc.removeQueries({ queryKey: [kind], predicate: (q) => !mine.has(q.queryKey[1] as string) });
  }, [w.data, qc]);
  const current = w.data?.channels.find((c) => c.id === channel);
  useEffect(() => {
    if (!w.data || !catalog.data) return;
    const unread = w.data.channels.filter((c) => c.kind === "dm" && c.top_seq > c.read_seq).length + notices;
    const name = settings ? "Settings" : current?.kind === "channel" ? `#${current.name}` : current ? w.data.bots.find((b) => current.bot_ids.includes(b.id))?.name ?? w.data.members.find((x) => x.id !== me.id && current.user_ids.includes(x.id))?.name ?? w.data.name : w.data.name;
    document.title = `${unread ? `(${unread}) ` : ""}${name} | Crewhatch`;
  }, [w.data, catalog.data, current, settings, notices, me.id]);
  const value = useMemo(() => (w.data && catalog.data ? { me, w: w.data, catalog: catalog.data, go } : null), [me, w.data, catalog.data, go]);

  if (w.error && !w.data)
    return (
      <div className="grid h-full place-items-center p-6 text-center">
        <div className="space-y-4">
          <p>{w.error instanceof Refused && w.error.status === 404 ? "This team doesn't exist, or you're not in it any more." : w.error.message}</p>
          <Button onClick={() => { localStorage.removeItem("workspace"); location.assign("/"); }}>Go to my teams</Button>
        </div>
      </div>
    );
  if (!value) return <Waiting what="Opening your team" />;
  if (!current && !settings) {
    const first = value.w.channels.find((c) => c.kind === "channel");
    if (!first && !w.isFetching)
      return (
        <div className="grid h-full place-items-center p-6 text-center">
          <div className="space-y-4"><p>You aren't in any channel of {value.w.name} right now. Ask the person who invited you to add you to one.</p><div className="flex justify-center gap-2"><Button onClick={() => w.refetch()}>Look again</Button><Button look="quiet" onClick={() => call("POST", "/auth/logout").then(() => location.assign("/sign-in"))}>Sign out</Button></div></div>
        </div>
      );
    return first && !w.isFetching ? <Navigate to="/w/$workspace/c/$channel" params={{ workspace: id, channel: first.id }} replace /> : <Waiting what="Opening your team" />;
  }
  return (
    <Context.Provider value={value}>
      <div className="flex h-full overflow-hidden">
        <Sidebar current={current?.id ?? ""} settings={settings} open={menu} onClose={() => setMenu(false)} onOpen={go} />
        <div className="flex min-w-0 flex-1 flex-col overflow-hidden bg-paper md:my-2 md:mr-2 md:rounded-2xl md:border">
          {!up && <p role="status" className="bg-yolk px-4 py-1.5 text-center text-sm font-medium text-yolk-ink">Connection lost. Trying again. Your messages are kept.</p>}
          {current ? <ChannelView key={current.id} channel={current} thread={thread} target={m} onOpen={show} onMenu={() => setMenu(true)} /> : <Settings onMenu={() => setMenu(true)} />}
        </div>
      </div>
    </Context.Provider>
  );
}
