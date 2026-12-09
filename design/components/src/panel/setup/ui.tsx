import { Spinner } from "@heroui/react";
import { IconAlertTriangle, IconCheck, IconCircleX, IconInfoCircle } from "@tabler/icons-react";
import { AnimatePresence, motion } from "motion/react";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { EASE } from "../../ui";
import { family, type ViaJava8, type ViaPlugin } from "./data";

export function StepHead({ title, sub }: { title: string; sub?: ReactNode }) {
  return (
    <div className="mb-7">
      <h2 className="text-[22px] font-semibold tracking-tight">{title}</h2>
      {sub && <p className="mt-1.5 max-w-[56ch] text-[13px] leading-relaxed text-muted">{sub}</p>}
    </div>
  );
}

/** Fila seleccionable tipo radio: borde de acento y marca al elegirla. */
export function Choice({
  on,
  onSelect,
  title,
  note,
  desc,
  lead,
  trail,
  disabled,
}: {
  on: boolean;
  onSelect: () => void;
  title: ReactNode;
  note?: string;
  desc?: ReactNode;
  lead?: ReactNode;
  trail?: ReactNode;
  disabled?: boolean;
}) {
  return (
    <button
      type="button"
      role="radio"
      aria-checked={on}
      disabled={disabled}
      onClick={onSelect}
      className={`group relative flex w-full items-center gap-3.5 rounded-lg border px-4 py-3.5 text-left transition-[border-color,background-color] duration-150 disabled:cursor-not-allowed disabled:opacity-40 ${
        on ? "border-accent/70 bg-[#0d1520]" : "border-line bg-surface hover:border-line-strong hover:bg-[#131313]"
      }`}
    >
      {lead}
      <span className="min-w-0 flex-1">
        <span className="flex items-baseline gap-2">
          <span className="text-[14px] font-medium">{title}</span>
          {note && <span className="text-xs text-accent-text">{note}</span>}
        </span>
        {desc && <span className="mt-0.5 block text-[13px] leading-snug text-muted">{desc}</span>}
      </span>
      {trail}
      <span className={`grid size-[18px] shrink-0 place-items-center rounded-full border transition-colors ${on ? "border-accent bg-accent" : "border-[#3a3a3a]"}`}>
        <AnimatePresence initial={false}>
          {on && (
            <motion.span initial={{ scale: 0 }} animate={{ scale: 1 }} exit={{ scale: 0 }} transition={{ duration: 0.18, ease: EASE }}>
              <IconCheck className="size-3 text-white" stroke={3} />
            </motion.span>
          )}
        </AnimatePresence>
      </span>
    </button>
  );
}

/** Control segmentado con fondo deslizante. */
export function Seg<T extends string>({ id, value, onChange, options }: { id: string; value: T; onChange: (v: T) => void; options: [T, string][] }) {
  return (
    <div role="radiogroup" className="inline-flex rounded-md border border-line bg-[#0f0f0f] p-0.5">
      {options.map(([v, l]) => (
        <button
          key={v}
          type="button"
          role="radio"
          aria-checked={value === v}
          onClick={() => onChange(v)}
          className={`relative h-7 rounded-[5px] px-3 text-[13px] transition-colors ${value === v ? "text-foreground" : "text-subtle hover:text-muted"}`}
        >
          {value === v && <motion.span layoutId={`seg-${id}`} className="absolute inset-0 rounded-[5px] bg-[#1f1f1f]" transition={{ duration: 0.22, ease: EASE }} />}
          <span className="relative">{l}</span>
        </button>
      ))}
    </div>
  );
}

/** Fila de formulario: etiqueta y ayuda a la izquierda, control a la derecha. */
export function Row({ label, hint, children }: { label: string; hint?: ReactNode; children: ReactNode }) {
  return (
    <div className="flex min-h-[64px] items-center justify-between gap-8 border-b border-line py-3.5 last:border-b-0">
      <div className="min-w-0">
        <p className="text-[13px] font-medium">{label}</p>
        {hint && <div className="mt-0.5 text-xs text-subtle">{hint}</div>}
      </div>
      <div className="shrink-0">{children}</div>
    </div>
  );
}

/** Casilla propia: toda la fila es clicable salvo los enlaces que contenga. */
export function Check({ on, onChange, children }: { on: boolean; onChange: (v: boolean) => void; children: ReactNode }) {
  return (
    <div
      role="checkbox"
      aria-checked={on}
      tabIndex={0}
      onClick={(e) => {
        if ((e.target as HTMLElement).closest("a")) return;
        onChange(!on);
      }}
      onKeyDown={(e) => {
        if (e.key === " ") {
          e.preventDefault();
          onChange(!on);
        }
      }}
      className="group flex cursor-pointer items-start gap-2.5 rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-focus focus-visible:ring-offset-2 focus-visible:ring-offset-background"
    >
      <span className={`mt-px grid size-4 shrink-0 place-items-center rounded-[4px] border transition-colors duration-150 ${on ? "border-accent bg-accent" : "border-[#3a3a3a] bg-[#0f0f0f] group-hover:border-[#4a4a4a]"}`}>
        <svg viewBox="0 0 12 12" className="size-3" aria-hidden="true">
          <motion.path d="M2.5 6.2l2.3 2.3 4.7-5" fill="none" stroke="white" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" initial={false} animate={{ pathLength: on ? 1 : 0, opacity: on ? 1 : 0 }} transition={{ duration: 0.18, ease: EASE }} />
        </svg>
      </span>
      <span className="text-[13px] leading-snug text-muted select-none">{children}</span>
    </div>
  );
}

export function StateIcon({ state }: { state: "ok" | "warn" | "error" | "info" | "pending" }) {
  if (state === "pending") return <Spinner size="sm" className="size-4" />;
  if (state === "ok") return <IconCheck className="size-4 text-success" stroke={2.5} />;
  if (state === "warn") return <IconAlertTriangle className="size-4 text-warning" />;
  if (state === "error") return <IconCircleX className="size-4 text-danger" />;
  return <IconInfoCircle className="size-4 text-accent-text" />;
}

/* ---------- Compatibilidad con otras versiones ---------- */

/** Rango de clientes que pueden entrar, en líneas de versión (1.12, 1.21, 26.1…). */
export type Via = { on: boolean; lo: string; hi: string };

/** Por defecto: tres líneas hacia atrás y hasta la más nueva publicada. */
export const defaultVia = (serverV: string, families: string[]): Via => {
  const f = family(serverV);
  const i = Math.max(0, families.indexOf(f));
  return { on: false, lo: families[Math.max(0, i - 3)] ?? f, hi: families[families.length - 1] ?? f };
};

/** Rango de versiones de cliente: clic o arrastre a la izquierda del servidor mueve el mínimo, a la derecha el máximo. */
export function ClientRange({ serverV, families, via, setVia }: { serverV: string; families: string[]; via: Via; setVia: (v: Via) => void }) {
  const sf = family(serverV);
  // Los clientes 1.7 entran con ViaRewind aunque no haya servidores 1.7.
  const base = families.includes("1.7") ? families : ["1.7", ...families];
  const cells = base.includes(sf) ? base : [...base, sf];
  const si = cells.indexOf(sf);
  const drag = useRef(false);
  const [hover, setHover] = useState<number | null>(null);
  const loIdx = cells.indexOf(via.lo);
  const hiIdx = cells.indexOf(via.hi);
  const lo = via.on ? (loIdx < 0 ? si : Math.min(loIdx, si)) : si;
  const hi = via.on ? (hiIdx < 0 ? cells.length - 1 : Math.max(hiIdx, si)) : si;

  useEffect(() => {
    const up = () => (drag.current = false);
    window.addEventListener("pointerup", up);
    return () => window.removeEventListener("pointerup", up);
  }, []);

  const pick = (n: number, press = false) => {
    // Al encenderlo, el lado que no se tocó empieza en la versión del servidor: elegir solo clientes más
    // nuevos no debe traer también los de abajo (ni ViaBackwards).
    if (n < si) setVia({ ...via, on: true, lo: cells[n], hi: via.on ? via.hi : sf });
    else if (n > si) setVia({ ...via, on: true, hi: cells[n], lo: via.on ? via.lo : sf });
    else if (press && via.on) {
      // Tocar la versión del servidor quita el lado que queda pegado a ella; si ya no queda ninguna otra, se apaga.
      const next = lo < si ? { lo: sf, hi: cells[hi] } : { lo: sf, hi: sf };
      setVia({ ...via, ...next, on: next.hi !== sf });
    }
  };

  return (
    <div className={`select-none transition-opacity duration-200 ${via.on ? "" : "opacity-60"}`} onPointerLeave={() => setHover(null)}>
      <div className="grid gap-[3px]" style={{ gridTemplateColumns: `repeat(${cells.length}, minmax(0, 1fr))` }}>
        {cells.map((f, n) => {
          const inRange = n >= lo && n <= hi;
          const isServer = n === si;
          const preview = hover !== null && via.on && ((hover < si && n >= hover && n < lo) || (hover > si && n <= hover && n > hi));
          return (
            <button
              key={f}
              type="button"
              aria-label={f}
              onPointerDown={(e) => {
                e.preventDefault();
                drag.current = true;
                pick(n, true);
              }}
              onPointerEnter={() => {
                setHover(n);
                if (drag.current) pick(n);
              }}
              className="group flex flex-col items-center gap-2 pt-5"
            >
              <span className="relative h-9 w-full">
                {isServer && <span className="absolute -top-5 left-1/2 -translate-x-1/2 text-[11px] whitespace-nowrap text-accent-text">Servidor</span>}
                <motion.span
                  className="absolute inset-0 rounded-[4px]"
                  initial={false}
                  animate={{ backgroundColor: isServer ? "#3987E5" : inRange ? "#1b3150" : preview ? "#16243a" : "#151515" }}
                  transition={{ duration: 0.18 }}
                />
                {!inRange && !isServer && <span className="absolute inset-0 rounded-[4px] ring-1 ring-transparent ring-inset transition-shadow group-hover:ring-[#2f2f2f]" />}
              </span>
              <span className={`num text-[10.5px] transition-colors ${inRange ? "text-foreground" : "text-subtle"}`}>{f}</span>
            </button>
          );
        })}
      </div>
    </div>
  );
}

export function ViaSummary({
  serverV,
  via,
  plan,
  loading,
  error,
  installed,
  java8,
  onJava,
  note,
}: {
  serverV: string;
  via: Via;
  plan: ViaPlugin[] | null;
  loading: boolean;
  error: string | null;
  installed?: string;
  java8?: ViaJava8;
  /** Cambiar el Java del servidor (solo al crear). */
  onJava?: (j: number) => void;
  /** Aviso del servidor: p. ej. clientes más nuevos de lo que ViaVersion admite todavía. */
  note?: string;
}) {
  return (
    <div className="mt-6">
      <p className="text-[13px]">
        {via.on ? (
          <>
            Pueden entrar clientes de <span className="num font-medium">{via.lo}</span> a <span className="num font-medium">{via.hi}</span>
          </>
        ) : (
          <>
            Solo clientes <span className="num font-medium">{family(serverV)}</span>
          </>
        )}
      </p>
      <div className="mt-3 overflow-hidden rounded-lg border border-line bg-surface">
        <AnimatePresence initial={false} mode="popLayout">
          {!via.on ? (
            <motion.p key="off" initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0 }} className="px-4 py-3.5 text-[13px] text-subtle">
              No se instala ningún plugin.
            </motion.p>
          ) : error ? (
            <motion.p key="err" initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0 }} className="px-4 py-3.5 text-[13px] text-danger">
              {error}
            </motion.p>
          ) : loading || !plan ? (
            <motion.p key="load" initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0 }} className="flex items-center gap-2 px-4 py-3.5 text-[13px] text-subtle">
              <Spinner size="sm" className="size-3.5" /> Buscando las versiones de Via…
            </motion.p>
          ) : plan.length === 0 ? (
            <motion.p key="none" initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0 }} className="px-4 py-3.5 text-[13px] text-subtle">
              No hace falta instalar nada.
            </motion.p>
          ) : (
            plan.map((p) => (
              <motion.div
                key={p.id}
                layout
                initial={{ opacity: 0, y: -6 }}
                animate={{ opacity: 1, y: 0 }}
                exit={{ opacity: 0, y: -6 }}
                transition={{ duration: 0.2, ease: EASE }}
                className="flex items-center gap-3 border-b border-line px-4 py-3 last:border-b-0"
              >
                <span className="min-w-0 flex-1">
                  <span className="block text-[13px] font-medium">
                    {p.name} <span className="num font-normal text-subtle">{p.version}</span>
                  </span>
                  <span className="block text-xs text-subtle">{p.why}</span>
                </span>
                {installed && p.id === "vv" && <span className="text-xs text-warning">Reemplaza la {installed}</span>}
              </motion.div>
            ))
          )}
        </AnimatePresence>
      </div>
      {via.on && note && (
        <div className="mt-3 flex items-start gap-3 text-[13px] text-warning">
          <IconAlertTriangle className="mt-0.5 size-4 shrink-0" />
          <p className="min-w-0 flex-1">{note}</p>
        </div>
      )}
      {via.on && java8 && (
        <div className="mt-3 flex items-start gap-3 text-[13px] text-warning">
          <IconAlertTriangle className="mt-0.5 size-4 shrink-0" />
          <p className="min-w-0 flex-1">
            Via pide Java {java8.need}. Con Java {java8.java} se instalan sus compilaciones para Java 8, que solo se actualizan con cada lanzamiento y no tienen soporte oficial.
          </p>
          {onJava && (
            <button type="button" onClick={() => onJava(java8.need)} className="h-7 shrink-0 rounded-md border border-line px-2.5 text-xs text-foreground transition-colors hover:bg-[#1a1a1a]">
              Usar Java {java8.need}
            </button>
          )}
        </div>
      )}
    </div>
  );
}
