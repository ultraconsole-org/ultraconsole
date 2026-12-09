import { useEffect, useState } from "react";
import { api } from "./api";

/** Lo que el backend lee del registro del recolector de memoria de Java (MB y ms). */
export type GCStats = {
  /** on: midiendo · restart: empieza en el próximo reinicio · off: apagado · unsupported: no se sabe qué Java usa. */
  state: "on" | "restart" | "off" | "unsupported";
  heapMB: number;
  maxMB: number;
  peakMB: number;
  pauses: number;
  avgPause: number;
  maxPause: number;
  full: number;
  hours: number;
  growthPct: number;
  /** Medias horas de las últimas 24 h; -1 sin datos. */
  heap24: number[];
  pause24: number[];
  since: number;
};

const cache = new Map<string, GCStats>();

/** Lee las estadísticas del recolector cada 30 s. */
export function useGC(id: string, state: string) {
  const [s, setS] = useState<GCStats | null>(() => cache.get(id) ?? null);
  useEffect(() => {
    let live = true;
    setS(cache.get(id) ?? null);
    const load = () =>
      api
        .get<GCStats>(`/api/servers/${encodeURIComponent(id)}/gc`)
        .then((v) => {
          cache.set(id, v);
          if (live) setS(v);
        })
        .catch(() => {});
    void load();
    const t = setInterval(load, 30_000);
    return () => {
      live = false;
      clearInterval(t);
    };
  }, [id, state]);
  return s;
}

/** Rellena los huecos (-1) con el valor más cercano; null si no hay ningún dato. */
export function fillGaps(a: number[]): number[] | null {
  const first = a.find((v) => v >= 0);
  if (first === undefined) return null;
  let prev = first;
  return a.map((v) => (v >= 0 ? (prev = v) : prev));
}
