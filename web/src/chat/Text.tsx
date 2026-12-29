import { memo } from "react";
import Markdown from "react-markdown";
import gfm from "remark-gfm";
import { useTeam } from "./context";

type Node = { type: string; value?: string; children?: Node[]; data?: object };

/** Turns "@Engineer" into a highlighted tag, but not inside code or links. */
function tags(names: string[]) {
  const list = names.map((n) => n.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")).sort((a, b) => b.length - a.length);
  const at = new RegExp(`(?<![\\p{L}\\p{N}_@.])@(?:${list.join("|")})(?![\\p{L}\\p{N}_])`, "giu");
  const walk = (n: Node) => {
    if (!n.children || n.type === "link") return;
    n.children = n.children.flatMap((c) => {
      if (c.type !== "text") { walk(c); return [c]; }
      const out: Node[] = [];
      let from = 0;
      for (const m of c.value!.matchAll(at)) {
        if (m.index > from) out.push({ type: "text", value: c.value!.slice(from, m.index) });
        out.push({ type: "mention", data: { hName: "span", hProperties: { className: "mention" } }, children: [{ type: "text", value: m[0] }] });
        from = m.index + m[0].length;
      }
      if (from < c.value!.length) out.push({ type: "text", value: c.value!.slice(from) });
      return out;
    });
  };
  return () => (tree: Node) => walk(tree);
}

export const Text = memo(function Text({ children }: { children: string }) {
  const { w } = useTeam();
  const names = [...w.bots.map((b) => b.handle), ...w.members.map((m) => m.name)];
  return (
    <div className="prose">
      <Markdown
        remarkPlugins={[gfm, tags(names)]}
        components={{
          a: ({ node: _, ...p }) => <a {...p} target="_blank" rel="noreferrer noopener" />,
          // Loading a picture would tell its server who is reading, so show a link.
          img: ({ src, alt }) => <a href={typeof src === "string" ? src : undefined} target="_blank" rel="noreferrer noopener">{alt || "Picture"}</a>,
        }}
      >
        {children}
      </Markdown>
    </div>
  );
});
