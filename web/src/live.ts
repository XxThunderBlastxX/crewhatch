import { notifyManager, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import { Refused, call, type FileInfo, type JobEvent, type Message, type Notice, type Workspace } from "./api";

export type Page = { messages: Message[]; more: boolean; last_rev: number };

/** A tiny store for things that change many times a second or live only in this tab. */
function store<T>(initial: T) {
  let value = initial;
  const listeners = new Set<() => void>();
  return {
    get: () => value,
    set(next: T) { value = next; listeners.forEach((l) => l()); },
    listen(l: () => void) { listeners.add(l); return () => { listeners.delete(l); }; },
  };
}

const partials = store<Record<string, string>>({});
export const usePartial = (id: string) => useSyncExternalStore(partials.listen, () => partials.get()[id]);

/** What a message says about the teammate behind it. */
function doing(m: Message): [string | null, "working" | "asking"] | undefined {
  const fresh = Date.now() - +new Date(m.created_at) < 24 * 3600_000; // nobody can approve it after a day
  if (m.action) return m.action.status === "waiting" ? (fresh ? [m.bot_id, "asking"] : undefined) : ["approved", "running"].includes(m.action.status) ? [m.bot_id, "working"] : undefined;
  if (m.job) return m.job.status === "proposed" ? (fresh ? [m.bot_id, "asking"] : undefined) : m.job.status === "running" ? [m.bot_id, "working"] : undefined;
  if (m.request) return m.request.status === "working" ? [m.request.to_bot, "working"] : undefined;
  return m.status === "working" ? [m.bot_id, "working"] : undefined;
}

/** The AI teammates that are at work or wait for a yes, in the chats opened so far. */
export function useBusy() {
  const qc = useQueryClient();
  const text = useSyncExternalStore(
    useCallback((l) => qc.getQueryCache().subscribe(notifyManager.batchCalls(l)), [qc]),
    () => {
      const busy = new Map<string, "working" | "asking">();
      for (const kind of ["messages", "thread"])
        for (const [, page] of qc.getQueriesData<Page>({ queryKey: [kind] }))
          for (const m of page?.messages.slice(-50) ?? []) {
            const [id, what] = doing(m) ?? [null, "working" as const];
            if (id && busy.get(id) !== "asking") busy.set(id, what);
          }
      return JSON.stringify([...busy].sort());
    },
  );
  return useMemo(() => new Map<string, "working" | "asking">(JSON.parse(text)), [text]);
}

type Outgoing = { channel_id: string; thread_id: string | null; body: string; files: FileInfo[] };
export type Pending = Outgoing & { client_id: string; failed?: string };
const pending = store<Pending[]>([]);
export const usePending = () => useSyncExternalStore(pending.listen, pending.get);

/** Adds changed messages to a list, keeping the newest version of each. */
export function merge(page: Page, incoming: Message[]): Page {
  const byId = new Map(page.messages.map((m) => [m.id, m]));
  let rev = page.last_rev;
  const oldest = page.messages[0]?.seq ?? 0;
  for (const m of incoming) {
    rev = Math.max(rev, m.rev);
    if (page.more && m.seq < oldest) continue; // part of history that isn't loaded yet
    const old = byId.get(m.id);
    if (!old || m.rev >= old.rev) byId.set(m.id, m);
  }
  return { ...page, last_rev: rev, messages: [...byId.values()].sort((a, b) => a.seq - b.seq) };
}

// What just arrived. A message can land after the server read a page and before
// the page gets here, and nothing would send it again.
const recent: Message[] = [];
export async function loadPage(path: string, belongs: (m: Message) => boolean) {
  return merge(await call<Page>("GET", path), recent.filter(belongs));
}

function receive(qc: QueryClient, workspace: string, list: Message[]) {
  recent.push(...list);
  recent.splice(0, recent.length - 500);
  for (const channel of new Set(list.map((m) => m.channel_id))) {
    const here = list.filter((m) => m.channel_id === channel);
    const mine = here.filter((m) => !m.thread_id);
    const rev = Math.max(...here.map((m) => m.rev));
    qc.setQueryData<Page>(["messages", channel], (p) => p && { ...merge(p, mine), last_rev: Math.max(p.last_rev, rev) });
    // A thread holds its replies and the message it started from.
    for (const [key] of qc.getQueriesData<Page>({ queryKey: ["thread", channel] })) {
      const part = here.filter((m) => m.thread_id === key[2] || m.id === key[2]);
      if (part.length) qc.setQueryData<Page>(key, (p) => p && merge(p, part));
    }
    if (!mine.length) continue;
    const top = Math.max(...mine.map((m) => m.seq));
    qc.setQueryData<Workspace>(["workspace", workspace], (w) => w && {
      ...w, channels: w.channels.map((c) => (c.id === channel && top > c.top_seq ? { ...c, top_seq: top } : c)),
    });
  }
  const arrived = new Set(list.map((m) => m.client_id));
  if (pending.get().some((p) => arrived.has(p.client_id))) pending.set(pending.get().filter((p) => !arrived.has(p.client_id)));
  if (list.some((m) => m.status !== "working" && m.id in partials.get())) {
    const next = { ...partials.get() };
    for (const m of list) if (m.status !== "working") delete next[m.id];
    partials.set(next);
  }
}

/** Asks every open channel for what changed while the connection was down. */
async function catchUp(qc: QueryClient, workspace: string) {
  await Promise.all(
    qc.getQueriesData<Page>({ queryKey: ["messages"] }).map(async ([key, page]) => {
      if (!page) return;
      let since = page.last_rev;
      for (;;) {
        let next: Page;
        try {
          next = await call<Page>("GET", `/channels/${key[1]}/messages?since=${since}`);
        } catch (e) {
          if (!(e instanceof Refused) || e.status !== 404) throw e;
          qc.removeQueries({ queryKey: key }); // no longer ours to see
          break;
        }
        receive(qc, workspace, next.messages);
        since = next.messages.at(-1)?.rev ?? since;
        if (!next.more) break;
      }
    }),
  );
  qc.invalidateQueries({ queryKey: ["workspace", workspace] });
  qc.invalidateQueries({ queryKey: ["job"] });
  qc.invalidateQueries({ queryKey: ["notices"] });
}

/** Keeps the workspace live. Returns false while the connection is down. */
export function useLive(workspace: string, onNotice: (n: Notice) => void) {
  const qc = useQueryClient();
  const notice = useRef(onNotice);
  notice.current = onNotice;
  const [up, setUp] = useState(true);
  useEffect(() => {
    let ws: WebSocket;
    let timer: number;
    let closed = false;
    let tries = 0;
    let early: Message[] | null = []; // events that arrive before catching up is done
    const open = () => {
      ws = new WebSocket(`${location.origin.replace(/^http/, "ws")}/api/workspaces/${workspace}/ws`);
      ws.onopen = async () => {
        early = [];
        try {
          await catchUp(qc, workspace);
          receive(qc, workspace, early);
          early = null;
          tries = 0;
          if (!closed) setUp(true);
        } catch {
          ws.close();
        }
      };
      ws.onmessage = (e) => {
        const { type, data } = JSON.parse(e.data);
        if (type === "message") early ? early.push(data) : receive(qc, workspace, [data]);
        else if (type === "partial") partials.set({ ...partials.get(), [data.id]: data.body });
        else if (type === "notify") {
          qc.invalidateQueries({ queryKey: ["notices"] });
          notice.current(data);
        } else if (type === "job.event") addEvents(qc, [data]);
        else if (type === "presence")
          qc.setQueryData<Workspace>(["workspace", workspace], (w) => w && {
            ...w, members: w.members.map((m) => (m.id === data.user_id ? { ...m, online: data.online } : m)),
          });
        else if (type === "workspace" || type === "runners") {
          qc.invalidateQueries({ queryKey: ["workspace", workspace] });
          qc.invalidateQueries({ queryKey: ["tool"] });
          qc.invalidateQueries({ queryKey: ["notes"] });
        }
      };
      ws.onclose = () => {
        if (closed) return;
        setUp(false);
        qc.invalidateQueries({ queryKey: ["me"] }); // finds out if we were signed out or removed
        timer = window.setTimeout(open, Math.min(15000, 500 * 2 ** tries++) * (0.7 + Math.random() * 0.6));
      };
    };
    open();
    const now = () => { if (ws.readyState === WebSocket.CLOSED) { clearTimeout(timer); open(); } };
    window.addEventListener("online", now);
    return () => { closed = true; clearTimeout(timer); window.removeEventListener("online", now); ws.close(); };
  }, [qc, workspace]);
  return up;
}

export function addEvents(qc: QueryClient, list: JobEvent[]) {
  for (const e of list)
    qc.setQueryData<JobEvent[]>(["job", e.job_id], (old = []) =>
      old.some((o) => o.n === e.n) ? old : [...old, e].sort((a, b) => a.n - b.n));
}

// crypto.randomUUID is missing on plain http addresses.
const newId = () =>
  "10000000-1000-4000-8000-100000000000".replace(/[018]/g, (c) =>
    (+c ^ (crypto.getRandomValues(new Uint8Array(1))[0]! & (15 >> (+c / 4)))).toString(16));

export async function send(qc: QueryClient, workspace: string, out: Outgoing, again?: string) {
  const client_id = again ?? newId();
  pending.set([...pending.get().filter((p) => p.client_id !== client_id), { client_id, ...out }]);
  try {
    receive(qc, workspace, [await call<Message>("POST", `/channels/${out.channel_id}/messages`, { body: out.body, client_id, thread_id: out.thread_id, files: out.files.map((f) => f.id) })]);
  } catch (e) {
    pending.set(pending.get().map((p) => (p.client_id === client_id ? { ...p, failed: (e as Error).message } : p)));
  }
}

export const discard = (client_id: string) => pending.set(pending.get().filter((p) => p.client_id !== client_id));
