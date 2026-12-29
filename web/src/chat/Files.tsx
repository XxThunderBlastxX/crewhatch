import { useMutation } from "@tanstack/react-query";
import { Download, FileText, Trash2 } from "lucide-react";
import { useState } from "react";
import { call, said, type FileInfo } from "../api";
import { Problem } from "../ui";
import { useTeam } from "./context";

export const size = (n: number) => (n < 1024 ? `${n} bytes` : n < 1 << 20 ? `${Math.round(n / 1024)} KB` : `${(n / (1 << 20)).toFixed(1)} MB`);

export function Files({ files }: { files: FileInfo[] }) {
  return <ul className="mt-1.5 flex max-w-2xl flex-wrap gap-2">{files.map((f) => <Item key={f.id} f={f} />)}</ul>;
}

function Item({ f }: { f: FileInfo }) {
  const { me, admin } = useTeam();
  const [sure, setSure] = useState(false);
  const remove = useMutation({ mutationFn: () => call("DELETE", `/files/${f.id}`) });
  if (f.deleted) return <li className="rounded-xl border border-dashed px-3 py-2 text-sm text-soft">{f.name} was deleted</li>;
  const bin = f.message_id && (f.user_id === me.id || admin) && (
    sure
      ? <span className="flex items-center gap-2 text-sm"><button type="button" disabled={remove.isPending} className="font-medium text-alarm underline" onClick={() => remove.mutate()}>Delete for everyone</button><button type="button" className="text-soft underline" onClick={() => setSure(false)}>Keep</button></span>
      : <button type="button" aria-label={`Delete ${f.name}`} title="Delete" onClick={() => setSure(true)} className="rounded-md p-1 text-soft hover:bg-nest hover:text-alarm"><Trash2 size={15} /></button>
  );
  return (
    <li className="max-w-full overflow-hidden rounded-xl border bg-raised">
      {f.kind && (
        <a href={`/api/files/${f.id}`} target="_blank" rel="noreferrer" className="block">
          <img src={`/api/files/${f.id}`} alt={f.name} loading="lazy" className="max-h-72 min-h-12 min-w-24 max-w-full object-contain" />
        </a>
      )}
      <div className="flex items-center gap-2 px-3 py-1.5">
        {!f.kind && <FileText size={20} className="shrink-0 text-leaf" />}
        <span className="min-w-0 flex-1 truncate text-sm" title={f.name}><span className="font-medium">{f.name}</span> <span className="text-soft">{size(f.size)}</span></span>
        <a href={`/api/files/${f.id}?download=1`} download={f.name} aria-label={`Download ${f.name}`} title="Download" className="rounded-md p-1 text-soft hover:bg-nest hover:text-ink"><Download size={15} /></a>
        {bin}
      </div>
      <Problem>{remove.error && said(remove.error)}</Problem>
    </li>
  );
}
