import { useQuery } from "@tanstack/react-query";
import { Navigate, useNavigate, useParams } from "@tanstack/react-router";
import { useEffect, useMemo, useState } from "react";
import { Refused, call, type Workspace } from "../api";
import { ChannelView } from "../chat/Channel";
import { Sidebar } from "../chat/Sidebar";
import { Context } from "../chat/context";
import { useLive } from "../live";
import { useMe } from "../main";
import { Button, Waiting } from "../ui";
import { useCatalog } from "./NewTeam";

export function WorkspacePage() {
  const { workspace, channel } = useParams({ strict: false }) as { workspace: string; channel?: string };
  const me = useMe();
  if (me.data === null) return <Navigate to="/sign-in" replace />;
  if (me.isPending) return <Waiting what="Opening your team" />;
  return <Open key={workspace} id={workspace} channel={channel} />;
}

function Open({ id, channel }: { id: string; channel?: string }) {
  const me = useMe().data!;
  const navigate = useNavigate();
  const catalog = useCatalog();
  const up = useLive(id);
  const [menu, setMenu] = useState(false);
  const w = useQuery({ queryKey: ["workspace", id], queryFn: () => call<Workspace>("GET", `/workspaces/${id}`) });
  useEffect(() => { if (w.data) localStorage.setItem("workspace", id); }, [w.data, id]);
  useEffect(() => setMenu(false), [channel]);
  const current = w.data?.channels.find((c) => c.id === channel);
  useEffect(() => {
    if (!w.data || !catalog.data) return;
    const unread = w.data.channels.filter((c) => c.kind === "dm" && c.top_seq > c.read_seq).length;
    const name = current?.kind === "channel" ? `#${current.name}` : w.data.name;
    document.title = `${unread ? `(${unread}) ` : ""}${name} | Crewhatch`;
  }, [w.data, catalog.data, current]);
  const value = useMemo(() => (w.data && catalog.data ? { me, w: w.data, catalog: catalog.data } : null), [me, w.data, catalog.data]);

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
  if (!current) {
    const first = value.w.channels.find((c) => c.kind === "channel");
    return first && !w.isFetching ? <Navigate to="/w/$workspace/c/$channel" params={{ workspace: id, channel: first.id }} replace /> : <Waiting what="Opening your team" />;
  }
  return (
    <Context.Provider value={value}>
      <div className="flex h-full overflow-hidden">
        <Sidebar current={current.id} open={menu} onClose={() => setMenu(false)} onOpen={(c) => navigate({ to: "/w/$workspace/c/$channel", params: { workspace: id, channel: c } })} />
        <div className="flex min-w-0 flex-1 flex-col">
          {!up && <p role="status" className="bg-yolk px-4 py-1.5 text-center text-sm font-medium text-yolk-ink">Connection lost. Trying again. Your messages are kept.</p>}
          <ChannelView key={current.id} channel={current} onMenu={() => setMenu(true)} />
        </div>
      </div>
    </Context.Provider>
  );
}
