import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, Navigate, useLocation, useNavigate, useSearch } from "@tanstack/react-router";
import { useState, type ReactNode } from "react";
import { Refused, call } from "../api";
import { useMe } from "../main";
import { Button, Field, Problem, Waiting, Wordmark } from "../ui";

export function Front({ title, lead, children }: { title: string; lead?: ReactNode; children: ReactNode }) {
  return (
    <main className="grid min-h-full place-items-center p-4">
      <div className="w-full max-w-md">
        <div className="mb-5"><Wordmark /></div>
        <div className="rounded-3xl border bg-paper p-6 sm:p-8">
          <h1 className="text-2xl font-bold">{title}</h1>
          {lead && <p className="mt-1 text-soft">{lead}</p>}
          <div className="mt-6">{children}</div>
        </div>
        <About className="mt-4 text-center" />
      </div>
    </main>
  );
}

export const useOptions = () =>
  useQuery({ queryKey: ["sign-in options"], queryFn: () => call<{ google: boolean; mail: boolean; source: string }>("GET", "/auth/options"), staleTime: Infinity });

/** Where the source code and the licences are, for everyone who uses this server. */
export function About({ className = "" }: { className?: string }) {
  const source = useOptions().data?.source;
  return (
    <p className={`text-[13px] text-soft ${className}`}>
      {source && <><a href={source} target="_blank" rel="noreferrer" className="hover:text-ink hover:underline">Source code</a> · </>}
      <a href="/licences.txt" target="_blank" rel="noreferrer" className="hover:text-ink hover:underline">Licences</a>
    </p>
  );
}

// The server sends one of these words back in the address after Google.
const troubles: Record<string, string> = {
  password: "You already have an account with this email. Sign in with its password once, and we'll connect Google to it.",
  other: "That Google account doesn't match this Crewhatch account. Pick another one, or sign in with your password.",
  invite: "This server is invite only. Open the invite link a teammate sent you, then use Google there.",
  unverified: "Google hasn't confirmed that this email is yours. Confirm it with Google, or use a password here.",
  expired: "That took too long, or was started in another tab. Try again.",
  cancelled: "You stopped signing in with Google. Nothing was changed.",
  wait: "Too many tries. Wait ten minutes and try again.",
  failed: "Signing in with Google didn't work. Try again, or use your password.",
};

/** What went wrong with Google, if anything. */
export function useGoogleTrouble() {
  const { google } = useSearch({ strict: false }) as { google?: string };
  return google ? { connect: google === "password", text: troubles[google] ?? troubles.failed! } : undefined;
}

const googleAddress = (invite?: string) => "/api/auth/google" + (invite ? `?invite=${encodeURIComponent(invite)}` : "");

function GoogleButton({ invite }: { invite?: string }) {
  return (
    <>
      <a href={googleAddress(invite)} className="flex w-full items-center justify-center gap-2 rounded-full border bg-raised px-3.5 py-2 font-medium hover:bg-nest">
        <svg width="18" height="18" viewBox="0 0 48 48" aria-hidden>
          <path fill="#EA4335" d="M24 9.5c3.540 0 6.710 1.220 9.210 3.600l6.850-6.850C35.900 2.380 30.470 0 24 0 14.620 0 6.510 5.380 2.560 13.220l7.980 6.190C12.430 13.720 17.740 9.500 24 9.500z" />
          <path fill="#4285F4" d="M46.980 24.550c0-1.570-.150-3.090-.380-4.550H24v9.020h12.940c-.580 2.960-2.260 5.480-4.780 7.180l7.730 6c4.510-4.180 7.090-10.360 7.090-17.650z" />
          <path fill="#FBBC05" d="M10.530 28.590c-.480-1.450-.760-2.990-.760-4.590s.270-3.140.760-4.590l-7.980-6.190C.920 16.460 0 20.120 0 24c0 3.880.920 7.540 2.560 10.780l7.970-6.190z" />
          <path fill="#34A853" d="M24 48c6.480 0 11.930-2.130 15.890-5.810l-7.730-6c-2.150 1.450-4.920 2.300-8.160 2.300-6.260 0-11.570-4.220-13.470-9.910l-7.980 6.190C6.510 42.620 14.620 48 24 48z" />
        </svg>
        Continue with Google
      </a>
      <div className="my-5 flex items-center gap-3 text-sm text-soft"><span className="h-px flex-1 bg-current opacity-25" />or<span className="h-px flex-1 bg-current opacity-25" /></div>
    </>
  );
}

export function SignForm({ mode, invite, onDone }: { mode: "in" | "up"; invite?: string; onDone: () => void }) {
  const qc = useQueryClient();
  const options = useOptions();
  const trouble = useGoogleTrouble();
  const connect = mode === "in" && !!trouble?.connect;
  const go = useMutation({
    mutationFn: (f: FormData) =>
      call("POST", mode === "in" ? "/auth/login" : "/auth/signup", {
        name: f.get("name") ?? "", email: f.get("email"), password: f.get("password"), invite: invite ?? "",
      }),
    onSuccess: async () => {
      if (connect) return location.assign(googleAddress(invite)); // back to Google, now signed in here
      await qc.resetQueries({ queryKey: ["me"] });
      onDone();
    },
  });
  return (
    <>
      {trouble && <p role="alert" className="mb-5 rounded-xl border bg-nest p-3">{trouble.text}</p>}
      {options.data?.google && !connect && <GoogleButton invite={invite} />}
      <form className="space-y-4" onSubmit={(e) => { e.preventDefault(); go.mutate(new FormData(e.currentTarget)); }}>
        {mode === "up" && <Field label="Your name" name="name" autoComplete="name" required maxLength={60} autoFocus />}
        <Field label="Email" name="email" type="email" autoComplete="email" required autoFocus={mode === "in"} />
        <Field
          label="Password" name="password" type="password" required
          autoComplete={mode === "in" ? "current-password" : "new-password"}
          minLength={mode === "up" ? 10 : undefined} hint={mode === "up" ? "At least 10 characters" : undefined}
        />
        {mode === "in" && <p className="-mt-2 text-sm"><Link to="/forgot" className="link">Forgot your password?</Link></p>}
        <Problem>{go.error?.message}</Problem>
        <Button type="submit" look="main" className="w-full" disabled={go.isPending}>{connect ? "Sign in and connect Google" : mode === "in" ? "Sign in" : "Create account"}</Button>
      </form>
    </>
  );
}

export function Sign({ mode }: { mode: "in" | "up" }) {
  const me = useMe();
  const navigate = useNavigate();
  const trouble = useGoogleTrouble();
  if (me.data && !trouble) return <Navigate to="/" replace />;
  if (me.data) return (
    <Front title="Google isn't connected">
      <div className="space-y-4">
        <p>You're signed in as <b>{me.data.name}</b> ({me.data.email}). {trouble!.text}</p>
        <Button look="main" className="w-full" onClick={() => location.assign("/")}>Go to Crewhatch</Button>
      </div>
    </Front>
  );
  return (
    <Front
      title={mode === "in" ? "Welcome back" : "Hatch your crew"}
      lead={mode === "in" ? "Sign in to your team." : "Create your account, then name your team and pick your AI teammates."}
    >
      <SignForm key={mode} mode={mode} onDone={() => navigate({ to: "/" })} />
      <p className="mt-5 text-soft">
        {mode === "in" ? "New here? " : "Have an account? "}
        <Link to={mode === "in" ? "/sign-up" : "/sign-in"} className="link">
          {mode === "in" ? "Create an account" : "Sign in"}
        </Link>
      </p>
    </Front>
  );
}

const backToSignIn = <p className="mt-5"><Link to="/sign-in" className="link">Back to sign in</Link></p>;

export function Forgot() {
  const options = useOptions();
  const [sent, setSent] = useState("");
  const ask = useMutation({ mutationFn: (email: string) => call("POST", "/auth/forgot", { email }), onSuccess: (_, email) => setSent(email) });
  if (options.isPending) return <Waiting what="Opening" />;
  if (options.error) return <Front title="Forgot your password?"><Problem>{options.error.message}</Problem></Front>;
  if (!options.data.mail) return (
    <Front title="Forgot your password?">
      <p>This server can't send email. Ask whoever runs it for a link to choose a new password.</p>
      {backToSignIn}
    </Front>
  );
  if (sent) return (
    <Front title="Look in your inbox">
      <p>If <b className="break-words">{sent}</b> has an account here, a link to choose a new password is on its way. It works for one hour.</p>
      <p className="mt-3 text-soft">Nothing after a few minutes? Look in your spam folder, and check that this is the email you signed up with.</p>
      {backToSignIn}
    </Front>
  );
  return (
    <Front title="Forgot your password?" lead="We'll email you a link to choose a new one.">
      <form className="space-y-4" onSubmit={(e) => { e.preventDefault(); ask.mutate(String(new FormData(e.currentTarget).get("email")).trim()); }}>
        <Field label="Email" name="email" type="email" autoComplete="email" required autoFocus />
        <Problem>{ask.error?.message}</Problem>
        <Button type="submit" look="main" className="w-full" disabled={ask.isPending}>Email me a link</Button>
      </form>
      {backToSignIn}
    </Front>
  );
}

/** Starts over when another link is opened in the same tab. */
export function Reset() {
  const token = useLocation({ select: (l) => l.hash });
  return <NewPassword key={token} token={token} />;
}

function NewPassword({ token }: { token: string }) {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const set = useMutation({
    mutationFn: (password: string) => call("POST", "/auth/reset", { token, password }),
    onSuccess: async () => {
      await qc.resetQueries({ queryKey: ["me"] });
      navigate({ to: "/", replace: true });
    },
  });
  const gone = set.error instanceof Refused && set.error.status === 404;
  if (!token || gone) return (
    <Front title="This link doesn't work">
      <p>{set.error?.message ?? "Part of the link is missing. Copy all of it, or ask for a new one."}</p>
      <p className="mt-5"><Link to="/forgot" className="link">Get a new link</Link></p>
    </Front>
  );
  return (
    <Front title="Choose a new password" lead="You'll be signed out everywhere else.">
      <form className="space-y-4" onSubmit={(e) => { e.preventDefault(); set.mutate(String(new FormData(e.currentTarget).get("password"))); }}>
        <Field label="New password" name="password" type="password" autoComplete="new-password" required minLength={10} hint="At least 10 characters" autoFocus />
        <Problem>{set.error?.message}</Problem>
        <Button type="submit" look="main" className="w-full" disabled={set.isPending}>Save and sign in</Button>
      </form>
    </Front>
  );
}
