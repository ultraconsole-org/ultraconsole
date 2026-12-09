import { motion } from "motion/react";
import { useId, useMemo, useRef, useState } from "react";

function pathFor(data: number[], w: number, h: number, lo: number, hi: number, pad = 2) {
  const span = hi - lo || 1;
  const pts = data.map((v, i) => [(i / Math.max(1, data.length - 1)) * w, pad + (1 - (v - lo) / span) * (h - pad * 2)] as const);
  const line = pts.map(([x, y], i) => `${i ? "L" : "M"}${x.toFixed(1)},${y.toFixed(1)}`).join(" ");
  return { line, area: `${line} L${w},${h} L0,${h} Z`, pts };
}

export function Sparkline({ data, color = "#3987e5", w = 88, h = 28 }: { data: number[]; color?: string; w?: number; h?: number }) {
  const lo = Math.min(...data);
  const hi = Math.max(...data);
  const { line } = pathFor(data.slice(-24), w, h, lo, hi);
  return (
    <svg width={w} height={h} viewBox={`0 0 ${w} ${h}`} aria-hidden="true" className="overflow-visible">
      <motion.path d={line} fill="none" stroke={color} strokeWidth={1.5} strokeLinejoin="round" strokeLinecap="round" animate={{ d: line }} transition={{ duration: 0.4, ease: "easeOut" }} />
    </svg>
  );
}

/** Gráfica de área con línea guía y valor al pasar el cursor. */
export function AreaChart({
  data,
  color = "#3987e5",
  height = 220,
  lo,
  hi,
  format,
  label,
  stepSeconds,
  threshold,
}: {
  data: number[];
  color?: string;
  height?: number;
  lo: number;
  hi: number;
  format: (v: number) => string;
  label: string;
  stepSeconds: number;
  threshold?: { value: number; label: string };
}) {
  const W = 1000;
  const gid = useId();
  const ref = useRef<HTMLDivElement>(null);
  const [hover, setHover] = useState<number | null>(null);
  const { line, area, pts } = useMemo(() => pathFor(data, W, height, lo, hi, 8), [data, height, lo, hi]);
  const ticks = [hi, (hi + lo) / 2, lo];
  const i = hover ?? data.length - 1;
  const secsAgo = (data.length - 1 - i) * stepSeconds;
  const when = secsAgo === 0 ? "ahora" : secsAgo < 60 ? `hace ${secsAgo} s` : secsAgo < 3600 ? `hace ${Math.round(secsAgo / 60)} min` : `hace ${(secsAgo / 3600).toFixed(secsAgo % 3600 ? 1 : 0)} h`;
  const thrY = threshold ? 8 + (1 - (threshold.value - lo) / (hi - lo || 1)) * (height - 16) : 0;

  return (
    <div className="flex gap-3">
      <div className="flex flex-col justify-between py-1 text-right text-[11px] text-subtle" style={{ height }}>
        {ticks.map((t) => (
          <span key={t} className="num">
            {format(t)}
          </span>
        ))}
      </div>
      <div
        ref={ref}
        className="relative flex-1"
        style={{ height }}
        onPointerMove={(e) => {
          const r = ref.current!.getBoundingClientRect();
          const x = Math.max(0, Math.min(1, (e.clientX - r.left) / r.width));
          setHover(Math.round(x * (data.length - 1)));
        }}
        onPointerLeave={() => setHover(null)}
        role="img"
        aria-label={`${label}: ${format(data[data.length - 1] ?? 0)} ahora`}
      >
        <svg viewBox={`0 0 ${W} ${height}`} preserveAspectRatio="none" className="absolute inset-0 size-full overflow-visible">
          <defs>
            <linearGradient id={gid} x1="0" x2="0" y1="0" y2="1">
              <stop offset="0%" stopColor={color} stopOpacity={0.22} />
              <stop offset="100%" stopColor={color} stopOpacity={0} />
            </linearGradient>
          </defs>
          {[0, 0.5, 1].map((f) => (
            <line key={f} x1={0} x2={W} y1={8 + f * (height - 16)} y2={8 + f * (height - 16)} stroke="#1f1f1f" strokeWidth={1} vectorEffect="non-scaling-stroke" />
          ))}
          {threshold && (
            <line x1={0} x2={W} y1={thrY} y2={thrY} stroke="#f2b72c" strokeOpacity={0.5} strokeDasharray="4 4" strokeWidth={1} vectorEffect="non-scaling-stroke" />
          )}
          <motion.path d={area} fill={`url(#${gid})`} animate={{ d: area }} transition={{ duration: 0.5, ease: "easeOut" }} />
          <motion.path d={line} fill="none" stroke={color} strokeWidth={1.75} vectorEffect="non-scaling-stroke" strokeLinejoin="round" animate={{ d: line }} transition={{ duration: 0.5, ease: "easeOut" }} />
        </svg>
        {threshold && (
          <span className="absolute left-1 -translate-y-full pb-0.5 text-[11px] text-warning/80" style={{ top: thrY }}>
            {threshold.label}
          </span>
        )}
        {pts[i] && (
          <>
            <div className="pointer-events-none absolute inset-y-0 w-px bg-[#3a3a3a]" style={{ left: `${(pts[i][0] / W) * 100}%`, opacity: hover === null ? 0 : 1 }} />
            <div
              className="pointer-events-none absolute size-2.5 -translate-x-1/2 -translate-y-1/2 rounded-full border-2 border-[#0a0a0a]"
              style={{ left: `${(pts[i][0] / W) * 100}%`, top: pts[i][1], background: color }}
            />
            <div
              className="pointer-events-none absolute -top-1 rounded-md border border-line-strong bg-[#161616] px-2 py-1 text-xs whitespace-nowrap shadow-[0_8px_20px_-8px_rgb(0_0_0/0.8)] transition-opacity duration-150"
              style={{
                left: `${(pts[i][0] / W) * 100}%`,
                transform: `translate(${pts[i][0] > W * 0.8 ? "-100%" : pts[i][0] < W * 0.2 ? "0" : "-50%"}, -100%)`,
                opacity: hover === null ? 0 : 1,
              }}
            >
              <span className="num font-medium">{format(data[i])}</span>
              <span className="ms-1.5 text-subtle">{when}</span>
            </div>
          </>
        )}
      </div>
    </div>
  );
}
