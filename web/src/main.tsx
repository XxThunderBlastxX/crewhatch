import { MutationCache, QueryCache, QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import { Navigate, Outlet, RouterProvider, createRootRoute, createRoute, createRouter } from "@tanstack/react-router";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { Refused, call, said, type Me } from "./api";
import { Join } from "./pages/Join";
import { NewTeam } from "./pages/NewTeam";
import { Forgot, Reset, Sign } from "./pages/Sign";
import { WorkspacePage } from "./pages/Workspace";
import "./styles.css";
import { Button, Waiting, Wordmark } from "./ui";

const signedOut = (e: unknown) => {
  if (e instanceof Refused && e.status === 401) qc.setQueryData(["me"], null);
};
const qc: QueryClient = new QueryClient({
  queryCache: new QueryCache({ onError: signedOut }),
  mutationCache: new MutationCache({ onError: signedOut }),
  defaultOptions: { queries: { staleTime: 30_000, retry: (n, e) => n < 2 && !(e instanceof Refused && e.status >= 400 && e.status < 500) } },
});

export const useMe = () =>
  useQuery({
    queryKey: ["me"],
    queryFn: () =>
      call<Me>("GET", "/me").catch((e) => {
        if (e instanceof Refused && e.status === 401) return null;
        throw e;
      }),
  });

function Lost({ text = "This page doesn't exist." }: { text?: string }) {
  return (
    <div className="grid h-full place-items-center p-6 text-center">
      <div className="space-y-4"><Wordmark /><p>{text}</p><Button onClick={() => location.assign("/")}>Go to Crewhatch</Button></div>
    </div>
  );
}

function Home() {
  const me = useMe();
  if (me.error) return <Lost text={me.error.message} />;
  if (me.isPending) return <Waiting what="Opening Crewhatch" />;
  if (!me.data) return <Navigate to="/sign-in" replace />;
  const last = localStorage.getItem("workspace");
  const w = me.data.workspaces.find((x) => x.id === last) ?? me.data.workspaces[0];
  return w ? <Navigate to="/w/$workspace" params={{ workspace: w.id }} replace /> : <Navigate to="/new" replace />;
}

const root = createRootRoute({ component: Outlet, notFoundComponent: () => <Lost />, errorComponent: ({ error }) => <Lost text={said(error)} /> });
const at = <P extends string>(path: P, component: () => React.ReactNode) => createRoute({ getParentRoute: () => root, path, component });
const router = createRouter({
  routeTree: root.addChildren([
    at("/", Home),
    at("/sign-in", () => <Sign mode="in" />),
    at("/sign-up", () => <Sign mode="up" />),
    at("/forgot", Forgot),
    at("/reset", Reset),
    at("/join/$token", Join),
    at("/new", NewTeam),
    at("/w/$workspace", () => <WorkspacePage />),
    at("/w/$workspace/settings", () => <WorkspacePage settings />),
    createRoute({
      getParentRoute: () => root, path: "/w/$workspace/c/$channel", component: () => <WorkspacePage />,
      validateSearch: (s: Record<string, unknown>): { thread?: string; m?: string } => ({
        thread: typeof s.thread === "string" ? s.thread : undefined, m: typeof s.m === "string" ? s.m : undefined,
      }),
    }),
  ]),
});
declare module "@tanstack/react-router" {
  interface Register { router: typeof router }
}

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <QueryClientProvider client={qc}><RouterProvider router={router} /></QueryClientProvider>
  </StrictMode>,
);
