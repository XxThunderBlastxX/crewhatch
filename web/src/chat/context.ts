import { useMutation, useQueryClient } from "@tanstack/react-query";
import { createContext, useContext } from "react";
import { call, type Bot, type Catalog, type Channel, type Me, type Member, type Role, type Workspace } from "../api";

type Shared = {
  me: Me; w: Workspace; catalog: Catalog;
  /** Opens a channel, and in it a thread or one message. */
  go: (channel: string, thread?: string | null, message?: string) => void;
};
export const Context = createContext<Shared | null>(null);

export function useTeam() {
  const s = useContext(Context)!;
  const role = (b: Bot): Role | undefined => s.catalog.roles.find((r) => r.id === b.role_id);
  return {
    ...s, role,
    admin: s.w.role === "owner" || s.w.role === "admin",
    guest: s.w.role === "guest",
    /** The people who can read a channel. */
    inside: (c: Channel) => s.w.members.filter((m) => c.user_ids.includes(m.id) || (c.kind === "channel" && !c.private && m.role !== "guest")),
    bot: (id: string | null) => s.w.bots.find((b) => b.id === id),
    person: (id: string | null) => s.w.members.find((m) => m.id === id),
    /** The bot or person on the other side of a direct message. */
    other(c: Channel): { bot?: Bot; person?: Member; name: string } {
      const bot = s.w.bots.find((b) => c.bot_ids.includes(b.id));
      if (bot) return { bot, name: bot.name };
      const person = s.w.members.find((m) => m.id !== s.me.id && c.user_ids.includes(m.id));
      return { person, name: person?.name ?? "Someone who left" };
    },
  };
}

/** Opens the private chat with a teammate, and makes it the first time. */
export function useOpenChat(then: (channel: string) => void) {
  const { w } = useTeam();
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (to: { bot_id?: string; user_id?: string }) => call<Channel>("POST", `/workspaces/${w.id}/dms`, to),
    onSuccess: async (c) => { await qc.invalidateQueries({ queryKey: ["workspace", w.id] }); then(c.id); },
  });
}
