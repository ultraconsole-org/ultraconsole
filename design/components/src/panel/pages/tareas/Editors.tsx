import { ToggleButton, ToggleButtonGroup } from "@heroui/react";
import { IconPlus, IconX } from "@tabler/icons-react";
import { AnimatePresence, motion } from "motion/react";
import { useEffect, useState, type ReactNode } from "react";
import { EASE } from "../../../ui";
import { api, messageOf } from "../../api";
import { Toggle } from "../../common";
import { CONDITIONS, DAY_SHORT, EVENT_LABEL, STEP_META, cronMatcher, fmtWhen, type EventKind, type Step, type Trigger } from "./model";

export const fieldCls =
  "h-9 rounded-md border border-line-strong bg-[#0f0f0f] px-2.5 text-[13px] text-foreground outline-none transition-[border-color,box-shadow] duration-150 [color-scheme:dark] placeholder:text-[#6b6a66] focus:border-accent focus:shadow-[0_0_0_3px_rgb(57_135_229/0.18)]";

function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <label className="flex flex-col gap-1.5">
      <span className="text-xs text-muted">{label}</span>
      {children}
    </label>
  );
}

function Sel({ value, onChange, options, className = "" }: { value: string; onChange: (v: string) => void; options: [string, string][]; className?: string }) {
  return (
    <select value={value} onChange={(e) => onChange(e.target.value)} className={`${fieldCls} pr-8 ${className}`}>
      {options.map(([v, l]) => (
        <option key={v} value={v} className="bg-[#141414]">
          {l}
        </option>
      ))}
    </select>
  );
}

const KINDS: [Trigger["kind"], string][] = [
  ["times", "Horario"],
  ["interval", "Intervalo"],
  ["once", "Una vez"],
  ["cron", "Cron"],
  ["event", "Evento"],
  ["manual", "Manual"],
];

function defaults(k: Trigger["kind"]): Trigger {
  switch (k) {
    case "times":
      return { kind: "times", times: ["04:00"], days: [] };
    case "interval":
      return { kind: "interval", every: 30, unit: "min", from: "00:00" };
    case "once": {
      const d = new Date(Date.now() + 86_400_000);
      return { kind: "once", date: d.toISOString().slice(0, 10), time: "20:00" };
    }
    case "cron":
      return { kind: "cron", expr: "0 */3 * * *" };
    case "event":
      return { kind: "event", event: "server_start", value: 15 };
    case "manual":
      return { kind: "manual" };
  }
}

/** Próximas ejecuciones calculadas por el servidor, con su zona horaria. */
function usePreview(sid: string, t: Trigger) {
  const [res, setRes] = useState<{ next: number[]; error?: string } | null>(null);
  const key = JSON.stringify(t);
  useEffect(() => {
    if (t.kind === "event" || t.kind === "manual") return;
    let live = true;
    const id = setTimeout(() => {
      api
        .post<{ next: number[] }>(`/api/servers/${encodeURIComponent(sid)}/workflows/preview`, { trigger: t })
        .then((r) => live && setRes({ next: r.next }))
        .catch((e) => live && setRes({ next: [], error: messageOf(e) }));
    }, 250);
    return () => {
      live = false;
      clearTimeout(id);
    };
  }, [sid, key]);
  return res;
}

export function TriggerEditor({ t, onChange, sid, tz, events }: { t: Trigger; onChange: (t: Trigger) => void; sid: string; tz: string; events: EventKind[] }) {
  const [newTime, setNewTime] = useState("12:00");
  const preview = usePreview(sid, t);
  const runs = preview?.next ?? [];
  const cronOk = t.kind !== "cron" || !!cronMatcher(t.expr);
  return (
    <div className="flex flex-col gap-5">
      <ToggleButtonGroup size="sm" selectionMode="single" disallowEmptySelection selectedKeys={new Set([t.kind])} onSelectionChange={(k) => onChange(defaults([...k][0] as Trigger["kind"]))} aria-label="Tipo de disparador">
        {KINDS.map(([k, l], i) => (
          <ToggleButton key={k} id={k}>
            {i > 0 && <ToggleButtonGroup.Separator />}
            {l}
          </ToggleButton>
        ))}
      </ToggleButtonGroup>

      <AnimatePresence mode="wait" initial={false}>
        <motion.div key={t.kind} initial={{ opacity: 0, y: 6 }} animate={{ opacity: 1, y: 0 }} exit={{ opacity: 0, y: -4 }} transition={{ duration: 0.18, ease: EASE }} className="flex flex-col gap-4">
          {t.kind === "times" && (
            <>
              <Row label="Horas">
                <div className="flex flex-wrap items-center gap-2">
                  <AnimatePresence initial={false}>
                    {[...t.times].sort().map((x) => (
                      <motion.span key={x} layout initial={{ opacity: 0, scale: 0.8 }} animate={{ opacity: 1, scale: 1 }} exit={{ opacity: 0, scale: 0.8 }} className="num flex h-8 items-center gap-1.5 rounded-md border border-line-strong bg-[#161616] pr-1 pl-2.5 text-[13px]">
                        {x}
                        <button aria-label={`Quitar ${x}`} disabled={t.times.length === 1} onClick={() => onChange({ ...t, times: t.times.filter((y) => y !== x) })} className="grid size-5 place-items-center rounded text-subtle hover:text-foreground disabled:opacity-30">
                          <IconX className="size-3" />
                        </button>
                      </motion.span>
                    ))}
                  </AnimatePresence>
                  <span className="flex items-center gap-1">
                    <input type="time" value={newTime} onChange={(e) => setNewTime(e.target.value)} className={`${fieldCls} h-8 w-[104px]`} aria-label="Nueva hora" />
                    <button
                      aria-label="Agregar hora"
                      onClick={() => !t.times.includes(newTime) && onChange({ ...t, times: [...t.times, newTime] })}
                      className="grid size-8 place-items-center rounded-md border border-line-strong text-muted hover:border-accent hover:text-accent-text"
                    >
                      <IconPlus className="size-4" />
                    </button>
                  </span>
                </div>
              </Row>
              <Row label="Días">
                <div className="flex gap-1.5">
                  {[1, 2, 3, 4, 5, 6, 0].map((d) => {
                    const on = t.days.length === 0 || t.days.includes(d);
                    return (
                      <button
                        key={d}
                        aria-pressed={on}
                        onClick={() => {
                          const cur = t.days.length === 0 ? [0, 1, 2, 3, 4, 5, 6] : t.days;
                          const next = on ? cur.filter((x) => x !== d) : [...cur, d];
                          if (next.length) onChange({ ...t, days: next.length === 7 ? [] : next });
                        }}
                        className={`grid size-9 place-items-center rounded-md border text-[13px] font-medium transition-colors ${on ? "border-accent/60 bg-accent/15 text-accent-text" : "border-line-strong text-subtle hover:text-foreground"}`}
                      >
                        {DAY_SHORT[d]}
                      </button>
                    );
                  })}
                </div>
              </Row>
            </>
          )}

          {t.kind === "interval" && (
            <div className="flex flex-wrap items-end gap-3">
              <Row label="Cada">
                <input type="number" min={1} value={t.every} onChange={(e) => onChange({ ...t, every: Math.max(1, Number(e.target.value) || 1) })} className={`${fieldCls} num w-24`} />
              </Row>
              <Sel value={t.unit} onChange={(v) => onChange({ ...t, unit: v as "min" | "h" | "d" })} options={[["min", "minutos"], ["h", "horas"], ["d", "días"]]} className="w-32" />
              {t.unit !== "min" && (
                <Row label="Desde">
                  <input type="time" value={t.from} onChange={(e) => onChange({ ...t, from: e.target.value })} className={`${fieldCls} w-[110px]`} />
                </Row>
              )}
            </div>
          )}

          {t.kind === "once" && (
            <div className="flex gap-3">
              <Row label="Fecha">
                <input type="date" value={t.date} onChange={(e) => onChange({ ...t, date: e.target.value })} className={`${fieldCls} w-44`} />
              </Row>
              <Row label="Hora">
                <input type="time" value={t.time} onChange={(e) => onChange({ ...t, time: e.target.value })} className={`${fieldCls} w-[110px]`} />
              </Row>
            </div>
          )}

          {t.kind === "cron" && (
            <Row label="Expresión (minuto hora día mes día-semana)">
              <input value={t.expr} onChange={(e) => onChange({ ...t, expr: e.target.value })} spellCheck={false} className={`${fieldCls} w-72 font-mono ${cronOk ? "" : "border-danger"}`} />
              {!cronOk && <span className="text-xs text-danger">Expresión no válida</span>}
            </Row>
          )}

          {t.kind === "event" && (
            <div className="flex flex-wrap items-end gap-3">
              <Row label="Cuando">
                <Sel value={t.event} onChange={(v) => onChange({ ...t, event: v as EventKind, value: v === "tps_low" ? 15 : t.value })} options={events.map((e) => [e, EVENT_LABEL[e]] as [string, string])} className="w-64" />
              </Row>
              {t.event === "tps_low" && <input type="number" value={t.value} min={1} max={20} step={0.5} onChange={(e) => onChange({ ...t, value: Number(e.target.value) })} className={`${fieldCls} num w-20`} aria-label="TPS" />}
            </div>
          )}

          {t.kind === "manual" && <p className="text-[13px] text-muted">Solo corre con “Ejecutar ahora”.</p>}
        </motion.div>
      </AnimatePresence>

      {t.kind !== "event" && t.kind !== "manual" && (
        <div className="rounded-lg border border-line bg-[#0c0c0c] px-3.5 py-3">
          <p className="text-xs text-subtle">Próximas ejecuciones · {tz}</p>
          <ul className="mt-2 flex flex-wrap gap-x-5 gap-y-1 text-[13px]">
            {!preview ? (
              <li className="text-subtle">…</li>
            ) : preview.error ? (
              <li className="text-danger">{preview.error}</li>
            ) : runs.length ? (
              runs.map((d) => (
                <li key={d} className="num">
                  {fmtWhen(d, tz)}
                </li>
              ))
            ) : (
              <li className="text-subtle">Ninguna en los próximos 40 días</li>
            )}
          </ul>
        </div>
      )}
    </div>
  );
}

export function StepEditor({ s, onChange, profiles }: { s: Step; onChange: (s: Step) => void; profiles: [string, string][] }) {
  const set = (k: string, v: string | number | boolean) => onChange({ ...s, cfg: { ...s.cfg, [k]: v } });
  const c = s.cfg;
  return (
    <div className="flex flex-col gap-4">
      <Row label="Nombre del paso">
        <input value={s.name} onChange={(e) => onChange({ ...s, name: e.target.value })} className={`${fieldCls} w-72`} />
      </Row>
      {s.type === "message" && (
        <Row label="Mensaje (say)">
          <input value={String(c.text ?? "")} onChange={(e) => set("text", e.target.value)} placeholder="El servidor se reinicia en 5 minutos" className={`${fieldCls} w-full max-w-xl`} />
        </Row>
      )}
      {s.type === "command" && (
        <Row label="Comandos, uno por línea">
          <textarea value={String(c.cmd ?? "")} onChange={(e) => set("cmd", e.target.value)} rows={4} spellCheck={false} placeholder="save-all" className={`${fieldCls} h-auto w-full max-w-xl py-2 font-mono leading-relaxed`} />
        </Row>
      )}
      {s.type === "command" && (
        <div className="flex flex-wrap items-end gap-3">
          <Row label="Esperar este texto en la consola (opcional)">
            <input value={String(c.expect ?? "")} onChange={(e) => set("expect", e.target.value)} placeholder="Task started" spellCheck={false} className={`${fieldCls} w-80 font-mono`} />
          </Row>
          <Row label="Fallar si no aparece en">
            <span className="flex items-center gap-2">
              <input type="number" min={1} disabled={!String(c.expect ?? "").trim()} value={Number(c.timeout ?? 60)} onChange={(e) => set("timeout", Math.max(1, Number(e.target.value) || 1))} className={`${fieldCls} num w-24 disabled:opacity-40`} />
              <span className="text-[13px] text-subtle">segundos</span>
            </span>
          </Row>
        </div>
      )}
      {s.type === "wait" && (
        <div className="flex items-end gap-3">
          <Row label="Esperar">
            <input type="number" min={1} value={Number(c.amount)} onChange={(e) => set("amount", Math.max(1, Number(e.target.value) || 1))} className={`${fieldCls} num w-24`} />
          </Row>
          <Sel value={String(c.unit)} onChange={(v) => set("unit", v)} options={[["s", "segundos"], ["min", "minutos"], ["h", "horas"]]} className="w-32" />
        </div>
      )}
      {s.type === "backup" && (
        <Row label="Perfil de respaldo">
          <Sel value={String(c.profile)} onChange={(v) => set("profile", v)} options={profiles} className="w-72" />
        </Row>
      )}
      {s.type === "condition" && (
        <div className="flex flex-wrap gap-3">
          <Row label="Condición">
            <Sel value={String(c.when)} onChange={(v) => set("when", v)} options={Object.entries(CONDITIONS) as [string, string][]} className="w-64" />
          </Row>
          <Row label="Si no se cumple">
            <Sel value={String(c.otherwise)} onChange={(v) => set("otherwise", v)} options={[["skip", "Omitir el resto"], ["skip-next-3", "Omitir los 3 siguientes"], ["fail", "Marcar como fallido"]]} className="w-56" />
          </Row>
        </div>
      )}
      {s.type === "webhook" && (
        <>
          <Row label="URL del webhook">
            <input value={String(c.url ?? "")} onChange={(e) => set("url", e.target.value)} placeholder="https://discord.com/api/webhooks/…" spellCheck={false} className={`${fieldCls} w-full max-w-xl font-mono`} />
          </Row>
          <Row label="Mensaje">
            <input value={String(c.text ?? "")} onChange={(e) => set("text", e.target.value)} placeholder="Reinicio completado" className={`${fieldCls} w-full max-w-xl`} />
          </Row>
        </>
      )}
      {s.type === "restart" && (
        <Toggle on={!!c.waitOnline} onChange={(v) => set("waitOnline", v)}>
          <span className="text-[13px]">Esperar a que vuelva a estar en línea</span>
        </Toggle>
      )}
      {(s.type === "save" || s.type === "stop" || s.type === "start") && <p className="text-[13px] text-subtle">{STEP_META[s.type].label} sin opciones extra.</p>}
    </div>
  );
}
