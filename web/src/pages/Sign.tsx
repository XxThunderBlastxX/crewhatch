import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, Navigate, useNavigate } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { call } from "../api";
import { useMe } from "../main";
import { Button, Field, Problem, Wordmark } from "../ui";

export function Front({ title, lead, children }: { title: string; lead?: ReactNode; children: ReactNode }) {
  return (
    <main className="grid min-h-full place-items-center bg-nest p-4">
      <div className="w-full max-w-md">
        <div className="mb-5"><Wordmark /></div>
        <div className="rounded-2xl border bg-paper p-6 sm:p-8">
          <h1 className="font-display text-2xl font-bold">{title}</h1>
          {lead && <p className="mt-1 text-soft">{lead}</p>}
          <div className="mt-6">{children}</div>
        </div>
      </div>
    </main>
  );
}

export function SignForm({ mode, invite, onDone }: { mode: "in" | "up"; invite?: string; onDone: () => void }) {
  const qc = useQueryClient();
  const go = useMutation({
    mutationFn: (f: FormData) =>
      call("POST", mode === "in" ? "/auth/login" : "/auth/signup", {
        name: f.get("name") ?? "", email: f.get("email"), password: f.get("password"), invite: invite ?? "",
      }),
    onSuccess: async () => {
      await qc.resetQueries({ queryKey: ["me"] });
      onDone();
    },
  });
  return (
    <form className="space-y-4" onSubmit={(e) => { e.preventDefault(); go.mutate(new FormData(e.currentTarget)); }}>
      {mode === "up" && <Field label="Your name" name="name" autoComplete="name" required maxLength={60} autoFocus />}
      <Field label="Email" name="email" type="email" autoComplete="email" required autoFocus={mode === "in"} />
      <Field
        label="Password" name="password" type="password" required
        autoComplete={mode === "in" ? "current-password" : "new-password"}
        minLength={mode === "up" ? 10 : undefined} hint={mode === "up" ? "At least 10 characters" : undefined}
      />
      <Problem>{go.error?.message}</Problem>
      <Button type="submit" look="main" className="w-full" disabled={go.isPending}>{mode === "in" ? "Sign in" : "Create account"}</Button>
    </form>
  );
}

export function Sign({ mode }: { mode: "in" | "up" }) {
  const me = useMe();
  const navigate = useNavigate();
  if (me.data) return <Navigate to="/" replace />;
  return (
    <Front
      title={mode === "in" ? "Welcome back" : "Hatch your crew"}
      lead={mode === "in" ? "Sign in to your team." : "Create your account, then name your team and pick your AI teammates."}
    >
      <SignForm key={mode} mode={mode} onDone={() => navigate({ to: "/" })} />
      <p className="mt-5 text-soft">
        {mode === "in" ? "New here? " : "Have an account? "}
        <Link to={mode === "in" ? "/sign-up" : "/sign-in"} className="font-medium text-leaf underline underline-offset-2">
          {mode === "in" ? "Create an account" : "Sign in"}
        </Link>
      </p>
    </Front>
  );
}
