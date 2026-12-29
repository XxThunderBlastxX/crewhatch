import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Navigate, useNavigate } from "@tanstack/react-router";
import { Check } from "lucide-react";
import { useState } from "react";
import { call, type Catalog, type Category, type Role } from "../api";
import { useMe } from "../main";
import { Button, Egg, Field, Problem, Waiting, Wordmark } from "../ui";

export const useCatalog = () => useQuery({ queryKey: ["catalog"], queryFn: () => call<Catalog>("GET", "/roles"), staleTime: Infinity });

export function RoleCard({ role, categories, picked, onPick }: { role: Role; categories: Category[]; picked: boolean; onPick: () => void }) {
  const names = (ids: string[]) => ids.map((id) => categories.find((c) => c.id === id)?.name ?? id).join(", ");
  return (
    <button
      type="button" role="checkbox" aria-checked={picked} aria-label={role.name} onClick={onPick}
      className={`relative flex gap-4 rounded-2xl border bg-raised p-4 text-left transition-colors ${picked ? "border-leaf outline outline-leaf" : "hover:border-soft"}`}
    >
      <Egg color={role.color} size={64} hatched={picked} className="mt-1" />
      <span className="min-w-0 pr-6">
        <span className="block font-display text-lg font-bold leading-tight">{role.name}</span>
        <span className="mt-1 block">{role.description}</span>
        <span className="mt-2 block text-sm text-soft">Works with: {names(role.needs)}</span>
      </span>
      <span className={`absolute right-3 top-3 grid size-6 place-items-center rounded-full border ${picked ? "border-leaf bg-leaf text-paper" : ""}`}>{picked && <Check size={15} strokeWidth={3} />}</span>
    </button>
  );
}

export function NewTeam() {
  const me = useMe();
  const catalog = useCatalog();
  const qc = useQueryClient();
  const navigate = useNavigate();
  const [name, setName] = useState("");
  const [step, setStep] = useState<"name" | "crew">("name");
  const [chosen, setChosen] = useState<Set<string> | null>(null);
  const make = useMutation({
    mutationFn: (roles: string[]) => call<{ id: string }>("POST", "/workspaces", { name, roles }),
    onSuccess: async (r) => {
      await qc.invalidateQueries({ queryKey: ["me"] });
      navigate({ to: "/w/$workspace", params: { workspace: r.id } });
    },
  });
  if (me.data === null) return <Navigate to="/sign-in" replace />;
  if (!me.data || !catalog.data) return <Waiting what="Getting things ready" />;
  const picks = chosen ?? new Set(catalog.data.roles.filter((r) => r.recommended).map((r) => r.id));

  if (step === "name")
    return (
      <main className="grid min-h-full place-items-center bg-nest p-4">
        <form className="w-full max-w-lg" onSubmit={(e) => { e.preventDefault(); if (name.trim()) setStep("crew"); }}>
          <Wordmark />
          <h1 className="mt-10 font-display text-4xl font-bold leading-tight sm:text-5xl">What's your team called?</h1>
          <p className="mt-3 text-lg text-soft">Your company, project or just the two of you. You can invite people later.</p>
          <div className="mt-7"><Field label="Team name" value={name} onChange={(e) => setName(e.target.value)} maxLength={60} required autoFocus placeholder="Acme" /></div>
          <Button type="submit" look="main" className="mt-5 px-6" disabled={!name.trim()}>Pick teammates</Button>
        </form>
      </main>
    );
  const toggle = (id: string) => {
    const next = new Set(picks);
    next.has(id) ? next.delete(id) : next.add(id);
    setChosen(next);
  };
  return (
    <main className="min-h-full bg-nest pb-28">
      <div className="mx-auto max-w-5xl px-4 pt-8 sm:pt-12">
        <Wordmark />
        <h1 className="mt-8 font-display text-3xl font-bold sm:text-4xl">Who's on {name.trim()}?</h1>
        <p className="mt-2 text-lg text-soft">Each teammate comes with its own skills and only the kinds of tools its job needs. Add or change them any time.</p>
        <div className="mt-7 grid gap-3 sm:grid-cols-2">
          {catalog.data.roles.map((r) => (
            <RoleCard key={r.id} role={r} categories={catalog.data.categories} picked={picks.has(r.id)} onPick={() => toggle(r.id)} />
          ))}
        </div>
      </div>
      <div className="fixed inset-x-0 bottom-0 border-t bg-paper">
        <div className="mx-auto flex max-w-5xl flex-wrap items-center justify-between gap-3 px-4 py-3">
          <Button look="quiet" onClick={() => setStep("name")}>Back</Button>
          <Problem>{make.error?.message}</Problem>
          <Button look="main" className="px-6" disabled={!picks.size || make.isPending} onClick={() => make.mutate([...picks])}>
            {make.isPending ? "Hatching" : `Hatch ${picks.size} ${picks.size === 1 ? "teammate" : "teammates"}`}
          </Button>
        </div>
      </div>
    </main>
  );
}
