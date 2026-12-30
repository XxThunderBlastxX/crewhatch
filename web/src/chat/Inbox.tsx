import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { call, said, type Notice } from "../api";
import { Hatchling } from "../looks";
import { Button, Dialog, Face, Problem } from "../ui";
import { useTeam } from "./context";
import { popups, useNotices, wordsFor } from "./notices";

const when = new Intl.DateTimeFormat(undefined, { month: "short", day: "numeric", hour: "numeric", minute: "2-digit" });

export function Inbox({ onClose }: { onClose: () => void }) {
  const { w } = useTeam();
  const qc = useQueryClient();
  const q = useNotices(w.id);
  const all = useMutation({ mutationFn: () => call("POST", `/workspaces/${w.id}/notices/read`), onSuccess: () => qc.invalidateQueries({ queryKey: ["notices", w.id] }) });
  return (
    <Dialog title="Notifications" onClose={onClose} wide>
      <PopUps />
      <Problem>{q.error && said(q.error)}</Problem>
      {q.data?.notices.length === 0 && <p className="mt-4">Nothing yet. You'll see it here when someone tags you, replies in your thread, or an AI teammate answers you or needs your yes.</p>}
      {!!q.data?.unread && <Button className="mt-4" disabled={all.isPending} onClick={() => all.mutate()}>Mark all as read</Button>}
      {!!q.data?.notices.length && <ol className="mt-3 divide-y rounded-xl border">{q.data.notices.map((n) => <Item key={n.id} n={n} onClose={onClose} />)}</ol>}
    </Dialog>
  );
}

function Item({ n, onClose }: { n: Notice; onClose: () => void }) {
  const { w, bot, person, role, go } = useTeam();
  const b = bot(n.from_bot);
  const who = b?.name ?? person(n.from_user)?.name ?? "Someone who left";
  const c = w.channels.find((x) => x.id === n.channel_id);
  return (
    <li>
      <button type="button" onClick={() => { onClose(); go(n.channel_id, n.thread_id, n.message_id); }} className="flex w-full items-start gap-3 p-3 text-left hover:bg-nest">
        <span className="w-8 shrink-0">{b ? <Hatchling role={role(b)} size={34} className="mx-auto" /> : <Face name={who} size={30} />}</span>
        <span className="min-w-0 flex-1">
          <span className="flex flex-wrap items-baseline justify-between gap-x-3">
            <span className={n.read ? "" : "font-bold"}>{wordsFor(n, who)}{c?.kind === "channel" && ` in #${c.name}`}</span>
            <time dateTime={n.created_at} className="text-sm text-soft">{when.format(new Date(n.created_at))}</time>
          </span>
          {n.body && <span className="line-clamp-2 text-sm text-soft wrap-anywhere">{n.body}</span>}
        </span>
        {!n.read && <span className="mt-2 size-2 shrink-0 rounded-full bg-yolk"><span className="sr-only">unread</span></span>}
      </button>
    </li>
  );
}

function PopUps() {
  const [, again] = useState(0);
  const turn = (on: boolean) => popups.turn(on).then(() => again((n) => n + 1));
  if (!popups.possible) return <p className="text-soft">Pop-ups need an https address, so this browser can't show them here.</p>;
  if (popups.blocked()) return <p className="text-soft">This browser blocks pop-ups from Crewhatch. You can allow notifications in its settings for this site.</p>;
  return (
    <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl bg-nest p-3">
      <p className="min-w-0 flex-1 basis-60">{popups.on() ? "Pop-ups are on in this browser, while Crewhatch is open in a tab." : "Get a pop-up when someone needs you, while Crewhatch is open in a tab."}</p>
      <Button onClick={() => turn(!popups.on())}>{popups.on() ? "Turn off" : "Turn on pop-ups"}</Button>
    </div>
  );
}
