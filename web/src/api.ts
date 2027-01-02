export type Role = {
  id: string; name: string; title: string; handle: string; color: string; look: string; recommended: boolean;
  description: string; handles: string[]; asks: Record<string, string>; needs: string[]; extras: string[];
  rules: string[]; skills: { name: string; description: string }[];
};
export type Category = { id: string; name: string; description: string; options: { id: string; name: string; built_in: boolean; later: boolean }[]; private: boolean };
export type Catalog = { roles: Role[]; categories: Category[] };
export type Me = { id: string; name: string; email: string; workspaces: { id: string; name: string; role: string }[] };
export type Member = { id: string; name: string; role: "owner" | "admin" | "member" | "guest"; online: boolean };
export type Tool = { category: string; required: boolean; option: string; status: "connected" | "broken" | "chosen" | "empty"; source: string; problem: string };
export type Bot = { id: string; role_id: string; name: string; handle: string; tools: Tool[]; state: "ready" | "needs_setup" | "limited" };
export type Rule = "allow" | "ask" | "off";
export type ToolAction = { name: string; title: string; description: string; changes: boolean };
export type Connection = { id: string; name: string; url: string; has_key: boolean; problem: string; checked_at: string; actions: ToolAction[] };
export type ToolDetail = {
  shared: boolean; private: boolean; actions: (ToolAction & { rule: Rule })[]; connection?: Connection;
  workbook?: { size: number; updated_at: string; can_undo: boolean };
};
export type ActionStatus = "waiting" | "approved" | "running" | "done" | "failed" | "declined";
export type Action = {
  id: string; requested_by: string; decided_by: string | null; source: string; title: string; input: Record<string, unknown>;
  status: ActionStatus; result: string; created_at: string;
};
export type Activity = {
  id: string; at: string; cursor: number; bot: string; asked_by: string; decided_by: string; source: string; tool: string; title: string;
  result: string; changes: boolean; status: ActionStatus; private: boolean;
};
export type Channel = {
  id: string; kind: "channel" | "dm"; name: string; topic: string; read_seq: number; top_seq: number;
  /** Who is in a private channel or a direct message, and which guests are in a public channel. */
  user_ids: string[]; bot_ids: string[]; private: boolean; created_by: string | null;
};
export type Model = { id: string; name: string; efforts?: string[] };
/** A coding agent on someone's computer. One with a problem can't be used yet. */
export type Agent = { id: string; name: string; version: string; models?: Model[]; problem?: string };
/** An empty model or effort is the agent's own default. */
export type Choice = { agent: string; model: string; effort: string };
export type Runner = {
  id: string; name: string; online: boolean;
  agents: Agent[]; repos: { name: string; branch: string }[];
};
export type Workspace = {
  id: string; name: string; role: Member["role"]; members: Member[]; bots: Bot[]; channels: Channel[];
  runners: Runner[]; model: { real: boolean }; downloads: string[]; warnings: string[];
};
export type Provider = { id: string; kind: string; format: "openai" | "anthropic"; url: string; has_key: boolean };
export type Providers = { providers: Provider[]; provider_id: string | null; model: string; can_keep_keys: boolean };
export type JobStatus = "proposed" | "queued" | "running" | "done" | "failed" | "stopped";
export type Job = {
  id: string; requested_by: string; runner_id: string | null; runner_name: string; agent: string; model: string; effort: string; repo: string; task: string;
  status: JobStatus; started_at: string | null; branch: string; summary: string; diffstat: string;
};
export type Message = {
  id: string; channel_id: string; seq: number; rev: number; user_id: string | null; bot_id: string | null;
  body: string; status: "working" | "done" | "error"; client_id: string | null; created_at: string; job?: Job; action?: Action;
  task?: Task; request?: BotRequest; notes?: Note[]; files?: FileInfo[];
  /** Tools a teammate really read from for this message. untooled: it gives a link, but no tool stands behind it. */
  used?: { source: string; done: number; failed: number }[]; untooled?: boolean;
  thread_id: string | null; thread?: { replies: number; last_at: string; user_ids: string[]; bot_ids: string[] };
};
export type FileInfo = { id: string; channel_id: string; user_id: string; message_id: string | null; name: string; kind: string; size: number; deleted: boolean };
export type Notice = {
  id: string; kind: "mention" | "reply" | "message" | "answer" | "approval" | "job"; channel_id: string; thread_id: string | null; message_id: string;
  from_user: string | null; from_bot: string | null; body: string; read: boolean; created_at: string;
};
export type Found = {
  id: string; channel_id: string; thread_id: string | null; user_id: string | null; bot_id: string | null; text: string; at: string; cursor: number;
};
export type Task = { id: string; requested_by: string; status: "running" | "done" | "stopped"; stopped_by: string | null };
export type BotRequest = {
  id: string; from_bot: string; to_bot: string; goal: string; context: string; wants: string; question: string; reply: string; answer: string;
  reused: boolean; status: "working" | "question" | "done" | "declined" | "failed" | "stopped";
};
export type Note = {
  id: string; level: "team" | "channel" | "bot" | "private"; channel_id: string | null; bot_id: string | null; user_id: string;
  text: string; written_by: string | null; updated_at: string;
};
export type Limits = { task_requests: number; task_tokens: number; team_monthly: number; bot_monthly: number };
export type Usage = { limits: Limits; team: number; bots: Record<string, number> };
export type JobEvent = { job_id: string; n: number; kind: string; text: string };

export class Refused extends Error {
  constructor(public status: number, message: string) {
    super(message);
  }
}

export async function call<T = void>(method: string, path: string, body?: unknown): Promise<T> {
  let res: Response;
  const file = body instanceof Blob;
  try {
    res = await fetch("/api" + path, {
      method,
      headers: body === undefined ? {} : { "Content-Type": file ? "application/octet-stream" : "application/json" },
      body: body === undefined ? undefined : file ? body : JSON.stringify(body),
    });
  } catch {
    throw new Refused(0, "Crewhatch can't be reached. Check your connection and try again.");
  }
  const text = await res.text();
  let data: { error?: string } = {};
  try {
    data = text ? JSON.parse(text) : {};
  } catch {
    // An error page from something in between, such as a proxy.
  }
  if (!res.ok) throw new Refused(res.status, data.error ?? "Something went wrong. Try again.");
  return data as T;
}

export const said = (e: unknown) => (e instanceof Error ? e.message : "Something went wrong. Try again.");
