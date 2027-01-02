import { Check, ChevronsUpDown } from "lucide-react";
import { useId, useState } from "react";
import type { Agent, Choice, Runner } from "../api";

const names: Record<string, string> = { "claude-code": "Claude Code", codex: "Codex", opencode: "OpenCode" };
const efforts: Record<string, string> = { xhigh: "Extra high" };
const effortName = (e: string) => efforts[e] ?? e.charAt(0).toUpperCase() + e.slice(1);

/** How a choice reads in a sentence, such as "Codex, gpt-6.3-astra, high effort". */
export const choiceText = (c: Choice) => [names[c.agent] ?? c.agent, c.model, c.effort && `${effortName(c.effort).toLowerCase()} effort`].filter(Boolean).join(", ");

export const canUse = (r: Runner) => r.agents.some((a) => !a.problem);

type Saved = { agent?: string; models?: Record<string, { model: string; effort: string }> };
const key = (runner: string) => `coding-agent:${runner}`;
function saved(runner: string): Saved {
  try { return JSON.parse(localStorage.getItem(key(runner)) ?? "{}") ?? {}; } catch { return {}; }
}

/** What was picked the last time on this computer. A model it no longer has is left out. */
function last(runner: Runner, agent?: string): Choice {
  const s = saved(runner.id);
  const usable = runner.agents.filter((a) => !a.problem);
  const a = usable.find((x) => x.id === (agent ?? s.agent)) ?? usable[0];
  const was = a && s.models?.[a.id];
  const m = was && a.models?.find((x) => x.id === was.model);
  return { agent: a?.id ?? "", model: m?.id ?? "", effort: m?.efforts?.includes(was!.effort) ? was!.effort : "" };
}

/** The choice for a job on a computer. It starts with what was used there before. */
export function useChoice(runner: Runner | undefined, agent?: string) {
  const [picked, setPicked] = useState<{ runner: string; choice: Choice }>();
  const choice = !runner ? undefined : picked?.runner === runner.id ? picked.choice : last(runner, agent);
  return {
    choice,
    pick: (choice: Choice) => runner && setPicked({ runner: runner.id, choice }),
    remember: () => {
      if (!runner || !choice) return;
      const s = saved(runner.id);
      localStorage.setItem(key(runner.id), JSON.stringify({ agent: choice.agent, models: { ...s.models, [choice.agent]: { model: choice.model, effort: choice.effort } } }));
    },
  };
}

/** Picks a coding agent, its model and how hard it thinks, all in one panel. */
export function AgentPicker({ runner, choice, onPick }: { runner: Runner; choice: Choice; onPick: (c: Choice) => void }) {
  const id = useId();
  const [open, setOpen] = useState(false);
  const [search, setSearch] = useState("");
  const [shown, setShown] = useState(""); // an agent that can't be used can still be looked at
  const agent = runner.agents.find((a) => a.id === (shown || choice.agent)) ?? runner.agents[0];
  const chosen = runner.agents.find((a) => a.id === choice.agent);
  const model = chosen?.models?.find((m) => m.id === choice.model);
  const look = (a: Agent) => {
    setSearch("");
    setShown(a.problem ? a.id : "");
    if (!a.problem && a.id !== choice.agent) onPick(last(runner, a.id));
  };
  if (!agent) return null;
  const all = [{ id: "", name: "Default" }, ...(agent.models ?? []).filter((m) => m.id)];
  const words = search.toLowerCase().split(/\s+/).filter(Boolean);
  const models = all.filter((m) => words.every((w) => `${m.name} ${m.id}`.toLowerCase().includes(w)));
  return (
    <div>
      <span id={id} className="mb-1 block font-medium">Agent and model</span>
      <button type="button" aria-describedby={id} aria-expanded={open} onClick={() => setOpen(!open)} className="field flex items-center gap-2 text-left">
        <span className="min-w-0 flex-1 truncate">
          <b className="font-semibold">{chosen?.name ?? "Pick an agent"}</b>
          <span className="text-soft"> {[model?.id ? model.name : "Default model", choice.effort && `${effortName(choice.effort)} effort`].filter(Boolean).join(" · ")}</span>
        </span>
        <ChevronsUpDown size={16} className="shrink-0 text-soft" />
      </button>
      {open && (
        <div className="mt-2 overflow-hidden rounded-2xl border bg-raised sm:flex">
          <div role="group" aria-label="Coding agents" className="flex gap-1 overflow-x-auto border-b bg-paper p-1.5 sm:w-40 sm:shrink-0 sm:flex-col sm:border-b-0 sm:border-r">
            {runner.agents.map((a) => (
              <button key={a.id} type="button" aria-pressed={a.id === agent.id} onClick={() => look(a)} className={`shrink-0 rounded-xl px-3 py-2 text-left hover:bg-nest ${a.id === agent.id ? "bg-nest" : ""}`}>
                <span className={`block font-medium ${a.problem ? "text-soft" : ""}`}>{a.name}</span>
                {a.problem && <span className="block text-sm text-alarm">Not ready</span>}
              </button>
            ))}
          </div>
          <div className="min-w-0 flex-1 p-2">
            {agent.problem ? <p className="p-2 text-soft">{agent.problem} Then restart the runner.</p> : (
              <>
                {all.length > 8 && <input type="search" aria-label="Search models" placeholder="Search models" className="field mb-2" value={search} onChange={(e) => setSearch(e.target.value)} onKeyDown={(e) => e.key === "Enter" && e.preventDefault()} />}
                <ul aria-label={`Models of ${agent.name}`} className="max-h-56 overflow-y-auto">
                  {models.map((m) => {
                    const on = m.id === choice.model;
                    return (
                      <li key={m.id}>
                        <button type="button" aria-pressed={on} onClick={() => onPick({ agent: agent.id, model: m.id, effort: m.efforts?.includes(choice.effort) ? choice.effort : "" })} className={`flex w-full items-center gap-2 rounded-xl px-3 py-2 text-left hover:bg-nest ${on ? "bg-nest" : ""}`}>
                          <span className="min-w-0 flex-1 wrap-anywhere">{m.name}{!m.id && <span className="text-soft"> as set in {agent.name}</span>}</span>
                          {on && <Check size={16} className="shrink-0 text-yolk" />}
                        </button>
                      </li>
                    );
                  })}
                  {models.length === 0 && <li className="px-3 py-2 text-soft">No model matches.</li>}
                </ul>
                {model?.efforts?.length ? (
                  <label className="mt-2 flex items-center justify-between gap-3 border-t px-3 pt-2">
                    Effort
                    <select className="field max-w-44" value={choice.effort} onChange={(e) => onPick({ ...choice, effort: e.target.value })}>
                      <option value="">Default</option>
                      {model.efforts.map((e) => <option key={e} value={e}>{effortName(e)}</option>)}
                    </select>
                  </label>
                ) : null}
              </>
            )}
          </div>
        </div>
      )}
    </div>
  );
}
