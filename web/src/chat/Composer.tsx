import Document from "@tiptap/extension-document";
import HardBreak from "@tiptap/extension-hard-break";
import History from "@tiptap/extension-history";
import Mention from "@tiptap/extension-mention";
import Paragraph from "@tiptap/extension-paragraph";
import Placeholder from "@tiptap/extension-placeholder";
import Text from "@tiptap/extension-text";
import { EditorContent, Extension, useEditor } from "@tiptap/react";
import type { SuggestionProps } from "@tiptap/suggestion";
import { ArrowUp, AtSign, Loader, Paperclip, SquareTerminal, X } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { call, said, type FileInfo, type Role } from "../api";
import { Hatchling } from "../looks";
import { Face, Problem } from "../ui";
import { size } from "./Files";
import { useTeam } from "./context";

type Upload = { key: number; name: string; size: number; done?: FileInfo; problem?: string };
let uploads = 0;
const most = { files: 10, bytes: 25 << 20 };

type Pick = { id: string; label: string; role?: Role; title?: string };
/** Puts text or a tag into the box, for a person to finish and send. */
export type Insert = (what: string | { id: string; label: string }) => void;

export function Composer({ channel, placeholder, draftKey, onSend, onJob, insert }: { insert?: React.RefObject<Insert>; channel: string; placeholder: string; draftKey: string; onSend: (body: string, files: FileInfo[]) => void; onJob?: () => void }) {
  const { w, me, role, inside } = useTeam();
  const [menu, setMenu] = useState<{ items: Pick[]; at: number; pick: (p: Pick) => void } | null>(null);
  const [empty, setEmpty] = useState(true);
  const [files, setFiles] = useState<Upload[]>([]);
  const [over, setOver] = useState(false);
  const picker = useRef<HTMLInputElement>(null);
  // Files go up right away, so sending is quick. One that is never sent is
  // removed by the server after a day.
  function add(list: Iterable<File>) {
    for (const f of [...list].slice(0, Math.max(0, most.files - files.length))) {
      const key = ++uploads;
      const change = (x: Partial<Upload>) => setFiles((all) => all.map((u) => (u.key === key ? { ...u, ...x } : u)));
      const large = f.size > most.bytes;
      setFiles((all) => [...all, { key, name: f.name, size: f.size, problem: large ? "Files can be up to 25 MB." : undefined }]);
      if (!large) call<FileInfo>("POST", `/channels/${channel}/files?${new URLSearchParams({ name: f.name })}`, f).then((done) => change({ done }), (e) => change({ problem: said(e) }));
    }
  }
  const busy = files.some((f) => !f.done && !f.problem);
  const ready = files.flatMap((f) => f.done ?? []);
  // The editor is built once, so it reads the newest values through this.
  const now = useRef({ menu, onSend, people: [] as Pick[], add, busy, ready });
  now.current.menu = menu;
  Object.assign(now.current, { onSend, add, busy, ready });
  now.current.people = [
    ...w.bots.map((b) => ({ id: b.id, label: b.handle, role: role(b), title: role(b)?.title })),
    ...inside(w.channels.find((c) => c.id === channel)!).filter((m) => m.id !== me.id).map((m) => ({ id: m.id, label: m.name })),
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
    editorProps: { attributes: { class: "editor", role: "textbox", "aria-multiline": "true", "aria-label": placeholder },
      handlePaste: (_, e) => {
        // Copied spreadsheet cells arrive as text and a picture of them. The text is meant.
        const list = e.clipboardData?.files;
        if (!list?.length || e.clipboardData!.getData("text/plain")) return false;
        now.current.add(list);
        return true;
      },
      handleDrop: (_, e) => !!e.dataTransfer?.files.length, // the box around it takes them
    },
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
  useEffect(() => {
    if (!insert) return;
    insert.current = (what) => {
      const e = ref.current;
      e?.chain().insertContentAt(e.state.doc.content.size - 1, typeof what === "string" ? { type: "text", text: what } : [{ type: "mention", attrs: what }, { type: "text", text: " " }]).focus("end").run();
    };
  }, [insert]);
  function tag() {
    const e = ref.current;
    if (!e) return;
    const { $from } = e.state.selection;
    // A tag only starts after a space.
    const glued = /\S$/.test($from.parent.textBetween(0, $from.parentOffset, undefined, "x"));
    e.chain().focus().insertContent(glued ? " @" : "@").run();
  }
  function submit() {
    const e = ref.current;
    const body = e?.getText({ blockSeparator: "\n" }).trim();
    const { ready, busy } = now.current;
    if (!e || busy || (!body && !ready.length)) return;
    now.current.onSend(body ?? "", ready);
    setFiles([]);
    e.commands.clearContent(true);
    e.commands.focus();
  }
  return (
    <div className="relative mx-auto w-full max-w-4xl px-3 pb-3 sm:px-5 sm:pb-4">
      {menu && (
        <ul role="listbox" aria-label="Tag a teammate" className="absolute bottom-full left-3 z-10 mb-1 w-72 max-w-[calc(100%-1.5rem)] overflow-hidden rounded-2xl border bg-raised p-1.5 shadow-xl sm:left-5">
          {menu.items.map((p, i) => (
            <li key={p.id} role="option" aria-selected={i === menu.at} onMouseDown={(e) => { e.preventDefault(); menu.pick(p); }} onMouseEnter={() => setMenu({ ...menu, at: i })} className={`flex cursor-pointer items-center gap-2.5 rounded-lg px-2 py-1.5 ${i === menu.at ? "bg-nest" : ""}`}>
              {p.role ? <Hatchling role={p.role} size={28} /> : <Face name={p.label} size={22} />}
              <span className="font-medium">{p.label}</span><span className="min-w-0 truncate text-sm text-soft">{p.title}</span>
            </li>
          ))}
        </ul>
      )}
      <div
        className={`rounded-3xl border bg-raised transition-colors focus-within:border-edge ${over ? "border-yolk bg-yolk-wash" : ""}`}
        onDragOver={(e) => { if (e.dataTransfer.types.includes("Files")) { e.preventDefault(); setOver(true); } }}
        onDragLeave={() => setOver(false)}
        onDrop={(e) => { setOver(false); if (e.dataTransfer.files.length) { e.preventDefault(); add(e.dataTransfer.files); } }}
      >
        {files.length > 0 && (
          <ul aria-label="Files to send" className="flex flex-wrap gap-2 px-3 pt-3">
            {files.map((f) => (
              <li key={f.key} className="flex max-w-full items-center gap-2 rounded-lg border bg-paper py-1 pl-2.5 pr-1 text-sm">
                {!f.done && !f.problem && <Loader size={14} className="shrink-0 animate-spin text-soft" aria-label="Uploading" />}
                <span className="min-w-0 truncate"><span className="font-medium">{f.name}</span> <span className="text-soft">{size(f.size)}</span></span>
                <Problem>{f.problem}</Problem>
                <button type="button" aria-label={`Remove ${f.name}`} onClick={() => { if (f.done) call("DELETE", `/files/${f.done.id}`).catch(() => {}); setFiles((all) => all.filter((x) => x.key !== f.key)); }} className="shrink-0 rounded-md p-1 text-soft hover:bg-nest hover:text-ink"><X size={14} /></button>
              </li>
            ))}
          </ul>
        )}
        <EditorContent editor={editor} />
        <div className="flex items-center justify-between gap-2 px-2.5 pb-2.5">
          <div className="flex items-center gap-1">
          <input ref={picker} type="file" multiple hidden onChange={(e) => { add(e.target.files ?? []); e.target.value = ""; }} />
          <button type="button" onClick={() => picker.current?.click()} disabled={files.length >= most.files} aria-label="Add files" title="Add files" className="icon disabled:opacity-50"><Paperclip size={18} /></button>
          <button type="button" onClick={tag} aria-label="Tag a teammate" title="Tag a teammate" className="icon"><AtSign size={18} /></button>
          {onJob && <button type="button" onClick={onJob} className="icon flex! gap-2 px-2.5 text-sm font-medium"><SquareTerminal size={17} />Start a coding job</button>}
          </div>
          <button type="button" aria-label="Send" onClick={submit} disabled={busy || (empty && !ready.length)} className="grid size-9 place-items-center rounded-full bg-ink text-void transition-colors hover:bg-ink/85 disabled:bg-nest disabled:text-soft"><ArrowUp size={19} strokeWidth={2.4} /></button>
        </div>
      </div>
    </div>
  );
}
