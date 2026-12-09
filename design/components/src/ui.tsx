import { motion, useInView, animate } from "motion/react";
import { useEffect, useRef, useState, type ReactNode } from "react";

export const EASE = [0.25, 1, 0.5, 1] as const;

/** Avatar pixelado y simétrico generado desde el nombre (no usa skins reales). */
export function PixelAvatar({ seed, size = 28 }: { seed: string; size?: number }) {
  let h = 0;
  for (const c of seed) h = (h * 31 + c.charCodeAt(0)) >>> 0;
  const pal = ["#3987E5", "#199E70", "#F2B72C", "#D95926", "#8EB8F2", "#5FD1A8"];
  const fg = pal[h % pal.length];
  const cells: ReactNode[] = [];
  for (let y = 0; y < 5; y++)
    for (let x = 0; x < 3; x++) {
      h = (h * 1103515245 + 12345) >>> 0;
      if ((h >> 16) & 1) {
        cells.push(<rect key={`${x}-${y}`} x={x} y={y} width="1" height="1" />);
        if (x < 2) cells.push(<rect key={`${4 - x}-${y}`} x={4 - x} y={y} width="1" height="1" />);
      }
    }
  return (
    <svg
      viewBox="-1 -1 7 7"
      width={size}
      height={size}
      aria-hidden="true"
      className="shrink-0 rounded-md bg-[#1a1a1a]"
      shapeRendering="crispEdges"
    >
      <g fill={fg}>{cells}</g>
    </svg>
  );
}

const headMiss = new Set<string>();

/** Cara de la skin del jugador (la sirve el panel desde Mojang); si no tiene cuenta premium, su avatar de siempre. */
export function PlayerHead({ name, size = 28 }: { name: string; size?: number }) {
  const key = name.toLowerCase();
  const [miss, setMiss] = useState(() => headMiss.has(key) || !/^[A-Za-z0-9_]{1,16}$/.test(name));
  useEffect(() => setMiss(headMiss.has(key) || !/^[A-Za-z0-9_]{1,16}$/.test(name)), [key, name]);
  if (miss) return <PixelAvatar seed={name} size={size} />;
  return (
    <img
      src={`/api/heads/${encodeURIComponent(name)}`}
      alt=""
      width={size}
      height={size}
      loading="lazy"
      draggable={false}
      onError={() => (headMiss.add(key), setMiss(true))}
      className="shrink-0 rounded-md bg-[#1a1a1a] [image-rendering:pixelated]"
    />
  );
}

/** Número que sube desde 0 la primera vez que entra en pantalla y luego se anima entre valores. */
export function AnimatedNumber({ value, decimals = 0 }: { value: number; decimals?: number }) {
  const ref = useRef<HTMLSpanElement>(null);
  const inView = useInView(ref, { once: true });
  const prev = useRef(0);
  const [shown, setShown] = useState(0);
  useEffect(() => {
    if (!inView) return;
    const controls = animate(prev.current, value, {
      duration: prev.current === 0 ? 0.9 : 0.5,
      ease: EASE,
      onUpdate: (v) => setShown(v),
    });
    prev.current = value;
    return () => controls.stop();
  }, [value, inView]);
  return (
    <span ref={ref} className="num">
      {shown.toLocaleString(undefined, { minimumFractionDigits: decimals, maximumFractionDigits: decimals, useGrouping: false })}
    </span>
  );
}

/** Bloque de una sección del catálogo: aparece con un desplazamiento corto al entrar en pantalla. */
export function Section({
  id,
  title,
  children,
}: {
  id: string;
  title: string;
  note?: string;
  children: ReactNode;
}) {
  return (
    <motion.section
      id={id}
      data-section
      className="scroll-mt-20"
      initial={{ opacity: 0, y: 12 }}
      whileInView={{ opacity: 1, y: 0 }}
      viewport={{ once: true, margin: "-80px" }}
      transition={{ duration: 0.45, ease: EASE }}
    >
      <header className="mb-4">
        <h2 className="text-lg font-semibold tracking-tight">{title}</h2>
      </header>
      <div className="flex flex-col gap-4">{children}</div>
    </motion.section>
  );
}

export function Card({ title, note, children, className = "" }: { title?: string; note?: string; children: ReactNode; className?: string }) {
  return (
    <div className={`rounded-xl border border-line bg-surface ${className}`}>
      {title && (
        <div className="px-5 pt-4">
          <h3 className="text-sm font-semibold">{title}</h3>
          {note && <p className="mt-0.5 text-[13px] text-subtle">{note}</p>}
        </div>
      )}
      <div className="p-5">{children}</div>
    </div>
  );
}

export function KeyHint({ children }: { children: ReactNode }) {
  return (
    <kbd className="rounded border border-line-strong px-1.5 py-px font-mono text-[11px] font-medium text-subtle">
      {children}
    </kbd>
  );
}
