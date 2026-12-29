import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useSyncExternalStore } from "react";
import { call, type Channel, type Notice, type Workspace } from "../api";
import { useTeam } from "./context";

export type Notices = { notices: Notice[]; unread: number };

export const useNotices = (workspace: string) =>
  useQuery({ queryKey: ["notices", workspace], queryFn: () => call<Notices>("GET", `/workspaces/${workspace}/notices`) });

const listen = (f: () => void) => {
  document.addEventListener("visibilitychange", f);
  window.addEventListener("focus", f);
  return () => { document.removeEventListener("visibilitychange", f); window.removeEventListener("focus", f); };
};
const useFront = () => useSyncExternalStore(listen, () => !document.hidden);

const wide = window.matchMedia("(min-width: 64rem)");
const onWidth = (f: () => void) => { wide.addEventListener("change", f); return () => wide.removeEventListener("change", f); };
/** Whether a thread fits beside the channel. Otherwise it covers the channel. */
export const useWide = () => useSyncExternalStore(onWidth, () => wide.matches);

/** What is on screen now, so nothing pops up about something you're looking at. */
const open = new Set<string>();
const key = (channel: string, thread: string | null) => `${channel}/${thread ?? ""}`;
export const looking = (channel: string, thread: string | null) => !document.hidden && open.has(key(channel, thread));

/** Marks a channel or thread as read while it is open and the tab is in front. */
export function useSeen(channel: Channel, thread: string | null, top: number, covered = false) {
  const { w } = useTeam();
  const qc = useQueryClient();
  const front = useFront();
  const { data } = useNotices(w.id);
  const here = (n: Notice) => !n.read && n.channel_id === channel.id && n.thread_id === thread;
  const pending = data?.notices.filter(here).length ?? 0;
  const unread = !thread && top > channel.read_seq;
  useEffect(() => {
    if (covered) return;
    const k = key(channel.id, thread);
    open.add(k);
    return () => { open.delete(k); };
  }, [channel.id, thread, covered]);
  useEffect(() => {
    if (!front || covered || !top || (!unread && !pending)) return;
    call("POST", `/channels/${channel.id}/read`, { seq: top, thread_id: thread }).then(() => {
      if (!thread) qc.setQueryData<Workspace>(["workspace", w.id], (x) => x && { ...x, channels: x.channels.map((c) => (c.id === channel.id ? { ...c, read_seq: Math.max(c.read_seq, top) } : c)) });
      if (pending) qc.invalidateQueries({ queryKey: ["notices", w.id] });
    }, () => {});
  }, [front, covered, top, unread, pending, channel.id, thread, qc, w.id]);
}

export function wordsFor(n: Pick<Notice, "kind">, who: string) {
  return {
    mention: `${who} tagged you`, reply: `${who} replied in a thread`, message: `${who} wrote to you`, answer: `${who} answered you`,
    approval: `${who} needs your yes`, job: `Your coding job with ${who} ended`,
  }[n.kind];
}

// Pop-ups are a choice for each browser. They need permission, and browsers
// only give it on https addresses and on this computer.
const setting = "popups";
export const popups = {
  possible: "Notification" in window && window.isSecureContext,
  blocked: () => "Notification" in window && Notification.permission === "denied",
  on: () => popups.possible && Notification.permission === "granted" && localStorage.getItem(setting) === "on",
  async turn(on: boolean) {
    if (on && (await Notification.requestPermission()) !== "granted") return;
    localStorage.setItem(setting, on ? "on" : "off");
  },
};

export function popUp(title: string, body: string, tag: string, go: () => void) {
  if (!popups.on()) return;
  try {
    const n = new Notification(title, { body, tag, icon: "/icon.svg" });
    n.onclick = () => { window.focus(); go(); n.close(); };
  } catch {
    // Chrome on Android only shows these for installed apps.
  }
}
