import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ExternalLink, Menu } from "lucide-react";
import { useState, type ReactNode } from "react";
import { call, said, type Provider, type Providers } from "../api";
import { useTeam } from "../chat/context";
import { Button, Field, Problem, Waiting } from "../ui";

type Kind = { id: string; name: string; what: string; keys?: string; color: string };
const kinds: Kind[] = [
  { id: "anthropic", name: "Anthropic", what: "Claude models", keys: "https://platform.claude.com/settings/keys", color: "#b8593a" },
  { id: "openai", name: "OpenAI", what: "GPT models", keys: "https://platform.openai.com/api-keys", color: "#2f6f62" },
  { id: "google", name: "Google", what: "Gemini models", keys: "https://aistudio.google.com/apikey", color: "#3b6fc4" },
  { id: "openrouter", name: "OpenRouter", what: "Models from many companies with one key", keys: "https://openrouter.ai/settings/keys", color: "#6a55b8" },
  { id: "custom", name: "Another server", what: "Ollama, vLLM, a gateway, or any address that speaks the OpenAI or Anthropic format", color: "#59645f" },
];

/** Where an admin sets up what the team's AI teammates think with. */
export function Settings({ onMenu }: { onMenu: () => void }) {
  const { w, admin } = useTeam();
  const q = useQuery({ queryKey: ["providers", w.id], queryFn: () => call<Providers>("GET", `/workspaces/${w.id}/providers`), enabled: admin, staleTime: 0 });
  const [open, setOpen] = useState("");
  const have = (k: Kind) => q.data?.providers.find((p) => p.kind === k.id);
  const inUse = q.data?.providers.find((p) => p.id === q.data.provider_id);
  const row = (k: Kind) => <Row key={k.id} kind={k} now={q.data!} p={have(k)} open={open === k.id} onOpen={(on) => setOpen(on ? k.id : "")} />;
  const connected = kinds.filter(have), others = kinds.filter((k) => !have(k));
  return (
    <main className="flex min-h-0 min-w-0 flex-1 flex-col">
      <header className="flex items-center gap-3 border-b px-3 py-2.5 sm:px-5">
        <button type="button" aria-label="Open the team menu" onClick={onMenu} className="rounded-lg p-1.5 hover:bg-nest md:hidden"><Menu size={20} /></button>
        <div className="min-w-0"><h2 className="truncate font-display text-lg font-bold leading-tight">Settings</h2><p className="truncate text-sm text-soft">{w.name}</p></div>
      </header>
      <div className="min-h-0 flex-1 overflow-y-auto px-4 py-6 sm:px-8">
        <div className="mx-auto max-w-2xl">
          {!admin ? <p>Only owners and admins can change the team's settings.</p> : (
            <>
              <h3 className="font-display text-xl font-bold">AI provider</h3>
              <p className="mt-1 text-soft">Your AI teammates think with a model from a provider. You pay the provider for what they use, so set a spending limit there first.</p>
              {q.isPending && <Waiting what="Loading" />}
              <Problem>{q.error && said(q.error)}</Problem>
              {q.data && (
                <>
                  <div role="status" className="mt-5 rounded-xl bg-leaf-wash p-4">
                    {inUse
                      ? <p>Teammates use <b className="break-all">{q.data.model}</b> from {kinds.find((k) => k.id === inUse.kind)?.name}.</p>
                      : <p><b>No model yet.</b> Teammates give a fixed reply until you {connected.length ? "choose a model below." : "connect a provider."}</p>}
                  </div>
                  {!q.data.can_keep_keys && <p role="alert" className="mt-3 rounded-xl border p-4">This server can't store keys yet. Whoever runs it needs to set <code>CREWHATCH_SECRET</code> in <code>.env</code> and start it again. A server of your own that needs no key works without it.</p>}
                  {connected.length > 0 && <Group title="Connected">{connected.map(row)}</Group>}
                  {others.length > 0 && <Group title={connected.length ? "More providers" : "Choose a provider"}>{others.map(row)}</Group>}
                </>
              )}
            </>
          )}
        </div>
      </div>
    </main>
  );
}

const Group = ({ title, children }: { title: string; children: ReactNode }) => (
  <section className="mt-6" aria-label={title}><h4 className="mb-2 font-semibold">{title}</h4><ul className="divide-y rounded-xl border">{children}</ul></section>
);

function Row({ kind, now, p, open, onOpen }: { kind: Kind; now: Providers; p?: Provider; open: boolean; onOpen: (on: boolean) => void }) {
  const { w } = useTeam();
  const qc = useQueryClient();
  const [rekey, setRekey] = useState(false);
  const used = !!p && now.provider_id === p.id;
  const close = () => { setRekey(false); onOpen(false); };
  return (
    <li className="p-4">
      <div className="flex items-center gap-3">
        <span aria-hidden className="grid size-9 shrink-0 place-items-center rounded-[10px] font-display font-bold text-white" style={{ background: kind.color }}>{kind.name[0]}</span>
        <div className="min-w-0 flex-1">
          <p className="font-medium">{kind.name}{used && <span className="ml-2 rounded-full bg-leaf-wash px-2 py-0.5 text-sm text-leaf">In use</span>}</p>
          <p className="break-words text-sm text-soft">{used ? now.model : p?.kind === "custom" ? p.url : kind.what}</p>
        </div>
        <Button aria-expanded={open} aria-label={`${open ? "Close" : p ? "Manage" : "Connect"} ${kind.name}`} onClick={() => (open ? close() : onOpen(true))}>{open ? "Close" : p ? "Manage" : "Connect"}</Button>
      </div>
      {open && (
        <div className="mt-4 border-t pt-4">
          {p && !rekey ? (
            <>
              <Pick key={p.id} p={p} now={now} />
              <div className="mt-5 flex flex-wrap items-center gap-2 border-t pt-4">
                <Button onClick={() => setRekey(true)}>{kind.id === "custom" ? "Change address or key" : "Change key"}</Button>
                <Remove p={p} used={used} name={kind.name} onDone={close} />
              </div>
            </>
          ) : (
            <Connect kind={kind} p={p} onCancel={p ? () => setRekey(false) : undefined} onDone={(made, models) => {
              qc.setQueryData(["models", made.id], { models });
              setRekey(false);
              return qc.invalidateQueries({ queryKey: ["providers", w.id] });
            }} />
          )}
        </div>
      )}
    </li>
  );
}

function Connect({ kind, p, onDone, onCancel }: { kind: Kind; p?: Provider; onDone: (p: Provider, models: string[]) => void; onCancel?: () => void }) {
  const { w } = useTeam();
  const custom = kind.id === "custom";
  const go = useMutation({
    mutationFn: (f: FormData) => call<{ provider: Provider; models: string[] }>("POST", `/workspaces/${w.id}/providers`, { kind: kind.id, ...Object.fromEntries(f) }),
    onSuccess: (r) => onDone(r.provider, r.models),
  });
  return (
    <form className="space-y-4" onSubmit={(e) => { e.preventDefault(); go.mutate(new FormData(e.currentTarget)); }}>
      {custom && (
        <>
          <Field label="Address" name="url" type="url" required defaultValue={p?.url} placeholder="https://models.example.com/v1" autoFocus hint="For a server on your own network, whoever runs Crewhatch first allows it with CREWHATCH_LOCAL_TOOLS." />
          <label className="block"><span className="mb-1 block font-medium">Format it speaks</span>
            <select name="format" defaultValue={p?.format ?? "openai"} className="field"><option value="openai">OpenAI (most servers, such as Ollama)</option><option value="anthropic">Anthropic</option></select>
          </label>
        </>
      )}
      <div>
        <Field label={custom ? "Key, if it needs one" : `${kind.name} key`} name="key" type="password" required={!custom} autoComplete="off" autoFocus={!custom} hint="It is stored encrypted, and nobody can read it back." />
        {kind.keys && <a href={kind.keys} target="_blank" rel="noreferrer" className="mt-1 inline-flex items-center gap-1 text-sm font-medium text-leaf underline underline-offset-2">Get a key from {kind.name}<ExternalLink size={13} aria-hidden /></a>}
      </div>
      <Problem>{go.error && said(go.error)}</Problem>
      <div className="flex gap-2">
        <Button type="submit" look="main" disabled={go.isPending}>{go.isPending ? "Checking" : "Check and save"}</Button>
        {onCancel && <Button look="quiet" onClick={onCancel}>Cancel</Button>}
      </div>
    </form>
  );
}

// These can't hold a conversation. Someone who needs one can still type its name.
const notChat = /embed|whisper|tts|dall-e|moderation|realtime|audio|transcri|image|sora|veo|rerank/i;

function Pick({ p, now }: { p: Provider; now: Providers }) {
  const { w } = useTeam();
  const qc = useQueryClient();
  const used = now.provider_id === p.id ? now.model : "";
  const [text, setText] = useState("");
  const [picked, setPicked] = useState(used);
  const q = useQuery({ queryKey: ["models", p.id], queryFn: () => call<{ models: string[] }>("GET", `/workspaces/${w.id}/providers/${p.id}/models`), staleTime: 300_000, retry: false });
  const save = useMutation({ mutationFn: () => call("PUT", `/workspaces/${w.id}/model`, { provider_id: p.id, model: picked }), onSuccess: () => qc.invalidateQueries({ queryKey: ["providers", w.id] }) });
  const typed = text.trim();
  const chat = q.data?.models.filter((m) => !notChat.test(m)) ?? [];
  const list = chat.filter((m) => m.toLowerCase().includes(typed.toLowerCase()));
  const options = typed && !list.includes(typed) ? [...list, typed] : list;
  const choose = (m: string) => { setPicked(m); save.reset(); };
  return (
    <form onSubmit={(e) => { e.preventDefault(); if (picked) save.mutate(); }}>
      <Field label="Model" type="search" value={text} onChange={(e) => setText(e.target.value)} placeholder="Search, or type an exact name" autoComplete="off" onKeyDown={(e) => { if (e.key === "Enter") { e.preventDefault(); if (options[0]) choose(options[0]); } }} />
      {q.isFetching && !q.data && <p role="status" className="mt-2 text-soft">Loading the models</p>}
      <Problem>{q.error && said(q.error)}</Problem>
      {options.length > 0 && (
        <ul className="mt-2 max-h-64 divide-y overflow-y-auto rounded-xl border" aria-label="Models">
          {options.map((m) => (
            <li key={m}><label className="flex cursor-pointer items-center gap-3 px-3 py-2 hover:bg-nest">
              <input type="radio" name="model" className="accent-(--leaf)" checked={picked === m} onChange={() => choose(m)} disabled={save.isPending} />
              <span className="min-w-0 flex-1 break-all">{m}</span>
              {m === used ? <span className="text-sm text-leaf">In use</span> : m === typed && !chat.includes(m) && <span className="text-sm text-soft">As typed</span>}
            </label></li>
          ))}
        </ul>
      )}
      {q.data && !options.length && <p className="mt-2 text-soft">It lists no chat models. Type the exact name above.</p>}
      <div className="mt-3 flex flex-wrap items-center gap-3">
        <Button type="submit" look="main" disabled={!picked || picked === used || save.isPending}>{save.isPending ? "Asking it something short" : "Use this model"}</Button>
        <span role="status" className="text-sm text-soft">{save.isSuccess ? <span className="text-leaf">It answered. Your teammates use it now.</span> : save.isPending ? "" : "We first send it one short test."}</span>
      </div>
      <Problem>{save.error && said(save.error)}</Problem>
    </form>
  );
}

function Remove({ p, used, name, onDone }: { p: Provider; used: boolean; name: string; onDone: () => void }) {
  const { w } = useTeam();
  const qc = useQueryClient();
  const [sure, setSure] = useState(false);
  const go = useMutation({ mutationFn: () => call("DELETE", `/workspaces/${w.id}/providers/${p.id}`), onSuccess: () => { onDone(); return qc.invalidateQueries({ queryKey: ["providers", w.id] }); } });
  if (!sure) return <Button look="quiet" onClick={() => setSure(true)}>Remove</Button>;
  return (
    <div className="w-full">
      <p>{used ? "Teammates will give a fixed reply until you choose another model." : "Its key is deleted from this server."}</p>
      <div className="mt-2 flex gap-2"><Button look="danger" disabled={go.isPending} onClick={() => go.mutate()}>Remove {name}</Button><Button look="quiet" onClick={() => setSure(false)}>Keep</Button></div>
      <Problem>{go.error && said(go.error)}</Problem>
    </div>
  );
}
