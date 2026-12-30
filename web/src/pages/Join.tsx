import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate, useParams } from "@tanstack/react-router";
import { useState } from "react";
import { call } from "../api";
import { useMe } from "../main";
import { Button, Problem, Waiting } from "../ui";
import { Front, SignForm, useGoogleTrouble } from "./Sign";

export function Join() {
  const { token } = useParams({ from: "/join/$token" });
  const me = useMe();
  const qc = useQueryClient();
  const navigate = useNavigate();
  const trouble = useGoogleTrouble();
  const [mode, setMode] = useState<"in" | "up">(trouble?.connect ? "in" : "up");
  const invite = useQuery({ queryKey: ["invite", token], queryFn: () => call<{ workspace: string; invited_by: string; role: string }>("GET", `/invites/${token}`) });
  const join = useMutation({
    mutationFn: () => call<{ id: string }>("POST", `/invites/${token}/accept`, {}),
    onSuccess: async (r) => {
      await qc.invalidateQueries({ queryKey: ["me"] });
      navigate({ to: "/w/$workspace", params: { workspace: r.id } });
    },
  });
  if (invite.isPending || me.isPending) return <Waiting what="Opening your invite" />;
  if (invite.error) return <Front title="This invite doesn't work"><p>{invite.error.message}</p></Front>;
  return (
    <Front title={`Join ${invite.data.workspace}`} lead={`${invite.data.invited_by} invited you ${invite.data.role === "guest" ? "as a guest. You'll see the channels they picked for you" : "to work with their team and its AI teammates"}.`}>
      {me.data ? (
        <div className="space-y-4">
          <p>You're signed in as <b>{me.data.name}</b>. {trouble?.text}</p>
          <Problem>{join.error?.message}</Problem>
          <Button look="main" className="w-full" disabled={join.isPending} onClick={() => join.mutate()}>Join {invite.data.workspace}</Button>
        </div>
      ) : (
        <>
          <SignForm key={mode} mode={mode} invite={token} onDone={() => join.mutate()} />
          <Button look="quiet" className="mt-3 w-full" onClick={() => setMode(mode === "in" ? "up" : "in")}>
            {mode === "in" ? "I need a new account" : "I already have an account"}
          </Button>
        </>
      )}
    </Front>
  );
}
