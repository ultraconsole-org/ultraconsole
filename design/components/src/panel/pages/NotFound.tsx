import { Button } from "@heroui/react";
import { IconArrowLeft, IconArrowRight, IconSearch } from "@tabler/icons-react";
import { motion } from "motion/react";
import { useMemo, type ComponentType } from "react";
import { EASE, KeyHint } from "../../ui";
import { navigate } from "../router";

/* Glifos de 5×7. El hueco del 0 es el "bloque que falta". */
const GLYPHS: Record<string, string[]> = {
  "4": ["...1.", "..11.", ".1.1.", "1..1.", "11111", "...1.", "...1."],
  "0": [".111.", "1...1", "1..11", "1.1.1", "11..1", "1...1", ".111."],
};
const TONES = ["#3987E5", "#2f74c9", "#4a95ec", "#2a66b0", "#3f8ce0"];
const CELL = 11;
const GAP = 2;
const MISSING = { digit: 1, x: 2, y: 3 };

function Blocks() {
  const cells: { x: number; y: number; d: number; c: string; missing: boolean }[] = [];
  let h = 7;
  "404".split("").forEach((ch, d) => {
    GLYPHS[ch].forEach((row, y) =>
      row.split("").forEach((v, x) => {
        if (v !== "1") return;
        h = (h * 1103515245 + 12345) >>> 0;
        cells.push({ x: d * 7 + x, y, d, c: TONES[(h >>> 16) % TONES.length], missing: d === MISSING.digit && x === MISSING.x && y === MISSING.y });
      }),
    );
  });
  const w = 19 * (CELL + GAP) - GAP;
  const hgt = 7 * (CELL + GAP) - GAP;
  return (
    <svg viewBox={`0 0 ${w} ${hgt}`} width={w} height={hgt} aria-hidden="true" className="overflow-visible" shapeRendering="crispEdges">
      {cells.map((c, i) =>
        c.missing ? (
          <motion.g key={i} initial={{ opacity: 0 }} animate={{ opacity: [0, 1, 0.35, 1] }} transition={{ delay: 0.9, duration: 1.6, repeat: Infinity, repeatType: "reverse", ease: "easeInOut" }}>
            <rect x={c.x * (CELL + GAP) + 0.5} y={c.y * (CELL + GAP) + 0.5} width={CELL - 1} height={CELL - 1} rx={1.5} fill="none" stroke="#8EB8F2" strokeDasharray="2 2" />
          </motion.g>
        ) : (
          <motion.g
            key={i}
            initial={{ opacity: 0, y: -28 }}
            animate={{ opacity: 1, y: 0 }}
            transition={{ type: "spring", stiffness: 420, damping: 26, delay: 0.05 + c.d * 0.08 + (6 - c.y) * 0.035 + c.x * 0.01 }}
          >
            <rect x={c.x * (CELL + GAP)} y={c.y * (CELL + GAP)} width={CELL} height={CELL} rx={1.5} fill={c.c} />
          </motion.g>
        ),
      )}
    </svg>
  );
}

/* ---------- Sugerencia: la sección más parecida a lo que se escribió ---------- */

type Target = { path: string; label: string; icon: ComponentType<{ className?: string }> };

const norm = (s: string) =>
  s
    .toLowerCase()
    .normalize("NFD")
    .replace(/[̀-ͯ]/g, "")
    .replace(/[^a-z0-9]/g, "");

function lev(a: string, b: string) {
  const d = Array.from({ length: a.length + 1 }, (_, i) => [i, ...Array(b.length).fill(0)]);
  for (let j = 1; j <= b.length; j++) d[0][j] = j;
  for (let i = 1; i <= a.length; i++)
    for (let j = 1; j <= b.length; j++) d[i][j] = Math.min(d[i - 1][j] + 1, d[i][j - 1] + 1, d[i - 1][j - 1] + (a[i - 1] === b[j - 1] ? 0 : 1));
  return d[a.length][b.length];
}

/** Alias comunes para secciones con otro nombre en la URL. */
const ALIASES: Record<string, string> = { workflows: "/tareas", tasks: "/tareas", logs: "/registros", backups: "/respaldos", players: "/jugadores", worlds: "/mundos", files: "/archivos", settings: "/ajustes", console: "/consola", health: "/salud", dashboard: "/" };

function suggest(section: string, routes: Target[]) {
  const seg = norm(section.split("/").filter(Boolean)[0] ?? "");
  if (!seg) return null;
  const alias = ALIASES[seg];
  if (alias) return routes.find((r) => r.path === alias) ?? null;
  let best: { r: Target; score: number } | null = null;
  for (const r of routes) {
    if (r.path === "/") continue;
    const keys = [norm(r.path), norm(r.label)];
    for (const k of keys) {
      const score = k.startsWith(seg) || seg.startsWith(k) ? 0 : lev(seg, k);
      if (!best || score < best.score) best = { r, score };
    }
  }
  return best && best.score <= Math.max(2, Math.floor(seg.length / 3)) ? best.r : null;
}

export function NotFound({
  path,
  section,
  routes,
  onSearch,
  title = "Esta página no existe",
  fallback,
}: {
  path: string;
  /** Lo que se compara contra `routes` para sugerir: la sección dentro del servidor, o el id. */
  section: string;
  routes: Target[];
  onSearch: () => void;
  title?: string;
  fallback?: Target;
}) {
  const hint = useMemo(() => suggest(section, routes) ?? fallback ?? null, [section, routes, fallback]);
  const canBack = history.length > 1;

  const enter = (i: number) => ({ initial: { opacity: 0, y: 8 }, animate: { opacity: 1, y: 0 }, transition: { delay: 0.35 + i * 0.06, duration: 0.35, ease: EASE } });

  return (
    <div className="flex min-h-[calc(100dvh-3.5rem)] flex-col items-center justify-center px-8 pb-24">
      <Blocks />
      <motion.h1 {...enter(0)} className="mt-10 text-2xl font-semibold tracking-tight">
        {title}
      </motion.h1>
      <motion.p {...enter(1)} className="mt-2 max-w-[48ch] text-center text-[14px] text-muted">
        No hay nada en <span className="rounded bg-[#161616] px-1.5 py-0.5 font-mono text-[13px] break-all text-foreground">{path}</span>
      </motion.p>

      {hint && (
        <motion.button
          {...enter(2)}
          onClick={() => navigate(hint.path)}
          className="group mt-8 flex w-full max-w-[360px] items-center gap-3 rounded-lg border border-line bg-surface px-4 py-3 text-left transition-colors hover:border-line-strong hover:bg-[#141414]"
        >
          <span className="grid size-8 shrink-0 place-items-center rounded-md bg-[#161616] text-muted transition-colors group-hover:text-foreground">
            <hint.icon className="size-4" />
          </span>
          <span className="min-w-0 flex-1">
            <span className="block text-xs text-subtle">{hint === fallback ? "Ver" : "¿Buscabas?"}</span>
            <span className="block text-[14px] font-medium">{hint.label}</span>
          </span>
          <IconArrowRight className="size-4 text-subtle transition-transform duration-200 group-hover:translate-x-0.5 group-hover:text-foreground" />
        </motion.button>
      )}

      <motion.div {...enter(hint ? 3 : 2)} className={`flex items-center gap-2 ${hint ? "mt-4" : "mt-8"}`}>
        {canBack && (
          <Button size="sm" variant="ghost" onPress={() => history.back()}>
            <IconArrowLeft /> Volver
          </Button>
        )}
        <Button size="sm" variant="secondary" onPress={() => navigate("/")}>
          Ir al Resumen
        </Button>
        <Button size="sm" variant="secondary" onPress={onSearch}>
          <IconSearch /> Buscar <KeyHint>Ctrl K</KeyHint>
        </Button>
      </motion.div>
    </div>
  );
}
