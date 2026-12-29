import { useInfiniteQuery } from "@tanstack/react-query";
import { call, said, type Activity } from "../api";
import { Button, Dialog, Problem } from "../ui";
import { actionWords } from "./ActionCard";
import { useTeam } from "./context";

const when = new Intl.DateTimeFormat(undefined, { month: "short", day: "numeric", hour: "numeric", minute: "2-digit" });

export function ActivityLog({ onClose }: { onClose: () => void }) {
  const { w } = useTeam();
  const q = useInfiniteQuery({
    queryKey: ["activity", w.id], staleTime: 0, gcTime: 0, initialPageParam: 0,
    queryFn: ({ pageParam }) => call<{ activity: Activity[]; more: boolean }>("GET", `/workspaces/${w.id}/activity${pageParam ? `?before=${pageParam}` : ""}`),
    getNextPageParam: (p) => (p.more ? p.activity.at(-1)!.cursor : undefined),
  });
  const list = q.data?.pages.flatMap((p) => p.activity) ?? [];
  return (
    <Dialog title="Tool activity" onClose={onClose} wide>
      <p className="text-soft">Every time an AI teammate used a tool. What people ask in a private chat stays private, so for those you only see which tool was used.</p>
      <Problem>{q.error && said(q.error)}</Problem>
      {q.isSuccess && !list.length && <p className="mt-4">No tool has been used yet.</p>}
      {list.length > 0 && (
        <ol className="mt-4 divide-y rounded-xl border">
          {list.map((a) => (
            <li key={a.id} className="p-3">
              <p className="flex flex-wrap items-baseline justify-between gap-x-3">
                <b className="first-letter:uppercase">{(a.title || a.tool.replaceAll("_", " ")).split("\n")[0]}</b>
                <span className={`text-sm ${a.status === "failed" ? "text-alarm" : "text-soft"}`}>{actionWords[a.status]}, {when.format(new Date(a.at))}</span>
              </p>
              <p className="text-sm text-soft">{a.bot} in {a.source}, asked by {a.asked_by}{a.private && " in a private chat"}{a.decided_by && `, ${a.status === "declined" ? "declined" : "approved"} by ${a.decided_by}`}</p>
              {a.title.includes("\n") && <p className="mt-1 text-sm">{a.title.split("\n").slice(1).join(", ")}</p>}
              {a.status === "failed" && a.result && <p className="mt-1 line-clamp-3 text-sm text-alarm">{a.result}</p>}
            </li>
          ))}
        </ol>
      )}
      {q.hasNextPage && <Button className="mt-3" disabled={q.isFetchingNextPage} onClick={() => q.fetchNextPage()}>Show older</Button>}
    </Dialog>
  );
}
