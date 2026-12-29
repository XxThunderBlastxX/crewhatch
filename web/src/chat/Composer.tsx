import Document from "@tiptap/extension-document";
import HardBreak from "@tiptap/extension-hard-break";
import History from "@tiptap/extension-history";
import Mention from "@tiptap/extension-mention";
import Paragraph from "@tiptap/extension-paragraph";
import Placeholder from "@tiptap/extension-placeholder";
import Text from "@tiptap/extension-text";
import { EditorContent, Extension, useEditor } from "@tiptap/react";
import type { SuggestionProps } from "@tiptap/suggestion";
import { SendHorizontal, SquareTerminal } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { Egg, Face } from "../ui";
import { useTeam } from "./context";

type Pick = { id: string; label: string; color?: string; title?: string };

export function Composer({ placeholder, draftKey, onSend, onJob }: { placeholder: string; draftKey: string; onSend: (body: string) => void; onJob?: () => void }) {
  const { w, me, role } = useTeam();
  const [menu, setMenu] = useState<{ items: Pick[]; at: number; pick: (p: Pick) => void } | null>(null);
  const [empty, setEmpty] = useState(true);
  // The editor is built once, so it reads the newest values through this.
  const now = useRef({ menu, onSend, people: [] as Pick[] });
  now.current.menu = menu;
  now.current.onSend = onSend;
  now.current.people = [
    ...w.bots.map((b) => ({ id: b.id, label: b.handle, color: role(b)?.color, title: role(b)?.title })),
    ...w.members.filter((m) => m.id !== me.id).map((m) => ({ id: m.id, label: m.name })),
  ];

  const editor = useEditor({
    extensions: [
      Document, Paragraph, Text, HardBreak, History,
      Placeholder.configure({ placeholder }),
      Mention.configure({
        HTMLAttributes: { class: "mention" },
        renderText: ({ node }) => `@${node.attrs.label}`,
        suggestion: {
          items: ({ query }) => now.current.people.filter((p) => p.label.toLowerCase().includes(query.toLowerCase()) || p.title?.toLowerCase().includes(query.toLowerCase())).slice(0, 8),
          render: () => {
            const show = (p: SuggestionProps<Pick>) => setMenu(p.items.length ? { items: p.items, at: 0, pick: (i) => p.command(i) } : null);
            return {
              onStart: show, onUpdate: show, onExit: () => setMenu(null),
              onKeyDown: ({ event }) => {
                const m = now.current.menu;
                if (!m || event.isComposing) return false;
                const n = m.items.length;
                if (event.key === "ArrowDown") setMenu({ ...m, at: (m.at + 1) % n });
                else if (event.key === "ArrowUp") setMenu({ ...m, at: (m.at + n - 1) % n });
                else if (event.key === "Enter" || event.key === "Tab") m.pick(m.items[m.at]!);
                else if (event.key === "Escape") setMenu(null);
                else return false;
                return true;
              },
            };
          },
        },
      }),
      Extension.create({
        name: "enter-sends",
        addKeyboardShortcuts() {
          return { Enter: () => { if (now.current.menu || this.editor.view.composing) return false; submit(); return true; } };
        },
      }),
    ],
    editorProps: { attributes: { class: "editor", role: "textbox", "aria-multiline": "true", "aria-label": placeholder } },
    content: JSON.parse(sessionStorage.getItem(draftKey) ?? "null"),
    autofocus: matchMedia("(pointer: fine)").matches ? "end" : false,
    onCreate: ({ editor }) => setEmpty(!editor.getText().trim()),
    onUpdate: ({ editor }) => {
      const none = !editor.getText().trim();
      setEmpty(none);
      none ? sessionStorage.removeItem(draftKey) : sessionStorage.setItem(draftKey, JSON.stringify(editor.getJSON()));
    },
  });
  const ref = useRef(editor);
  useEffect(() => { ref.current = editor; }, [editor]);
  function submit() {
    const e = ref.current;
    const body = e?.getText({ blockSeparator: "\n" }).trim();
    if (!e || !body) return;
    now.current.onSend(body);
    e.commands.clearContent(true);
    e.commands.focus();
  }
  return (
    <div className="relative px-3 pb-3 sm:px-5 sm:pb-5">
      {menu && (
        <ul role="listbox" aria-label="Tag a teammate" className="absolute bottom-full left-3 z-10 mb-1 w-72 max-w-[calc(100%-1.5rem)] overflow-hidden rounded-xl border bg-raised p-1 shadow-xl sm:left-5">
          {menu.items.map((p, i) => (
            <li key={p.id} role="option" aria-selected={i === menu.at} onMouseDown={(e) => { e.preventDefault(); menu.pick(p); }} onMouseEnter={() => setMenu({ ...menu, at: i })} className={`flex cursor-pointer items-center gap-2.5 rounded-lg px-2 py-1.5 ${i === menu.at ? "bg-leaf-wash" : ""}`}>
              {p.color ? <Egg color={p.color} size={28} /> : <Face name={p.label} size={22} />}
              <span className="font-medium">{p.label}</span><span className="min-w-0 truncate text-sm text-soft">{p.title}</span>
            </li>
          ))}
        </ul>
      )}
      <div className="rounded-2xl border bg-raised focus-within:border-leaf">
        <EditorContent editor={editor} />
        <div className="flex items-center justify-between gap-2 px-2 pb-2">
          {onJob ? <button type="button" onClick={onJob} className="inline-flex items-center gap-2 rounded-lg px-2 py-1 text-sm font-medium text-soft hover:bg-nest hover:text-ink"><SquareTerminal size={17} />Start a coding job</button> : <span />}
          <button type="button" aria-label="Send" onClick={submit} disabled={empty} className="rounded-lg bg-yolk p-2 text-yolk-ink disabled:bg-nest disabled:text-soft"><SendHorizontal size={18} /></button>
        </div>
      </div>
    </div>
  );
}
