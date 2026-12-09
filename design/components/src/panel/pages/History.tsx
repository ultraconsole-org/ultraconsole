import { Button } from "@heroui/react";
import { IconArrowBackUp, IconGitCommit, IconUser, IconAlertTriangle, IconPuzzle } from "@tabler/icons-react";
import { motion } from "motion/react";
import { useMemo, useState } from "react";
import { EASE } from "../../ui";

/* Versiones de archivos de configuración: un repositorio git interno que el panel administra solo,
   fuera de la carpeta del servidor (servers/history.go). */

export type Who = "panel" | "external" | "plugin" | "auto";
export type Version = { id: number | string; who: Who; author: string; msg: string; when: string; text: string };

const WHO: Record<Who, { icon: typeof IconUser; cls: string }> = {
  panel: { icon: IconUser, cls: "text-accent-text" },
  external: { icon: IconAlertTriangle, cls: "text-warning" },
  plugin: { icon: IconPuzzle, cls: "text-[#b48ef2]" },
  auto: { icon: IconGitCommit, cls: "text-subtle" },
};

type D = { t: " " | "+" | "-"; s: string; a?: number; b?: number };
/** Diff por líneas (LCS). Suficiente para archivos de configuración. */
export function diff(a: string, b: string): D[] {
  const A = a.split("\n"),
    B = b.split("\n");
  const n = A.length,
    m = B.length;
  const L = Array.from({ length: n + 1 }, () => new Array<number>(m + 1).fill(0));
  for (let i = n - 1; i >= 0; i--) for (let j = m - 1; j >= 0; j--) L[i][j] = A[i] === B[j] ? L[i + 1][j + 1] + 1 : Math.max(L[i + 1][j], L[i][j + 1]);
  const out: D[] = [];
  let i = 0,
    j = 0;
  while (i < n && j < m) {
    if (A[i] === B[j]) out.push({ t: " ", s: A[i], a: ++i, b: ++j });
    else if (L[i + 1][j] >= L[i][j + 1]) out.push({ t: "-", s: A[i], a: ++i });
    else out.push({ t: "+", s: B[j], b: ++j });
  }
  while (i < n) out.push({ t: "-", s: A[i], a: ++i });
  while (j < m) out.push({ t: "+", s: B[j], b: ++j });
  return out;
}

export function HistoryView({ versions, current, onRestore }: { versions: Version[]; current: string; onRestore: (text: string) => void }) {
  const [sel, setSel] = useState(versions[1]?.id ?? versions[0]?.id);
  const v = versions.find((x) => x.id === sel) ?? versions[0];
  const d = useMemo(() => diff(v?.text ?? "", current), [v, current]);
  const changes = d.filter((x) => x.t !== " ").length;
  return (
    <div className="grid min-h-0 flex-1 grid-cols-[260px_minmax(0,1fr)]">
      <ol className="min-h-0 overflow-y-auto border-r border-line p-1.5">
        {versions.map((x, i) => {
          const W = WHO[x.who];
          const on = x.id === v?.id;
          return (
            <li key={x.id} className="relative">
              {i < versions.length - 1 && <span className="absolute top-8 bottom-0 left-[21px] w-px bg-line" />}
              <button onClick={() => setSel(x.id)} className={`relative flex w-full gap-3 rounded-md px-2.5 py-2.5 text-left ${on ? "" : "hover:bg-[#141414]"}`}>
                {on && <motion.span layoutId="ver-sel" className="absolute inset-0 rounded-md bg-[#181818]" transition={{ duration: 0.2, ease: EASE }} />}
                <span className={`relative grid size-5 shrink-0 place-items-center rounded-full border border-line-strong bg-[#0c0c0c] ${W.cls}`}>
                  <W.icon className="size-3" />
                </span>
                <span className="relative min-w-0">
                  <span className="block truncate font-sans text-[13px]">{x.msg}</span>
                  <span className="block truncate font-sans text-xs text-subtle">
                    {i === 0 ? "Actual · " : ""}
                    {x.author} · {x.when}
                  </span>
                </span>
              </button>
            </li>
          );
        })}
      </ol>
      <div className="flex min-h-0 flex-col">
        <div className="flex h-11 shrink-0 items-center gap-3 border-b border-line px-4 font-sans text-xs text-subtle">
          <span>
            {v?.when} → ahora · <span className="num text-success">+{d.filter((x) => x.t === "+").length}</span> <span className="num text-danger">−{d.filter((x) => x.t === "-").length}</span>
          </span>
          <Button size="sm" variant="secondary" className="ms-auto" isDisabled={!changes} onPress={() => v && onRestore(v.text)}>
            <IconArrowBackUp /> Restaurar esta versión
          </Button>
        </div>
        <div className="min-h-0 flex-1 overflow-auto py-2 font-mono text-[12.5px] leading-[1.7]">
          {changes === 0 && <p className="py-12 text-center font-sans text-[13px] text-subtle">Igual a la versión actual</p>}
          {changes > 0 &&
            d.map((x, i) => (
              <div key={i} className={`flex ${x.t === "+" ? "bg-[#199e70]/12" : x.t === "-" ? "bg-[#e5484d]/12" : ""}`}>
                <span className="w-9 shrink-0 text-right text-[#3f3f3c] select-none">{x.a ?? ""}</span>
                <span className="w-9 shrink-0 text-right text-[#3f3f3c] select-none">{x.b ?? ""}</span>
                <span className={`w-6 shrink-0 text-center select-none ${x.t === "+" ? "text-success" : x.t === "-" ? "text-danger" : "text-transparent"}`}>{x.t}</span>
                <span className={`whitespace-pre pr-4 ${x.t === "+" ? "text-[#9be3c4]" : x.t === "-" ? "text-[#f0a8aa]" : "text-[#8a8a85]"}`}>{x.s}</span>
              </div>
            ))}
        </div>
      </div>
    </div>
  );
}
