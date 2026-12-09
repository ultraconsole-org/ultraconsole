import { fmtGB } from "../servers";
import { Button, Input, ListBox, NumberField, Select, Slider, Spinner, TextField, toast } from "@heroui/react";
import { IconRefresh } from "@tabler/icons-react";
import { AnimatePresence, motion } from "motion/react";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { EASE } from "../../ui";
import { api, messageOf } from "../api";
import { Toggle } from "../common";
import { getThresholds, setThresholds } from "../health";
import { setNet } from "../network";
import { MAX_LINES, setMaxLines, useServer } from "../server";
import { getServer, getServers, refreshServers, type ServerInfo } from "../servers";
import { usedPorts } from "../setup/data";
import { useCan } from "../team";
import { PanelHttps } from "./PanelHttps";
import { CopyActions, RemoveAction, useServerActions } from "./AjustesServidor";
import { MigrateSection } from "./Migrar";
import { FactoryReset } from "./Restablecer";
import { Updates } from "./Actualizaciones";
import { useMe } from "../auth";

type V = string | number | boolean;
type Base = { k: string; label: string; desc?: string; restart?: boolean; prop?: string };
export type Field =
  | (Base & { type: "bool" })
  | (Base & { type: "text"; mono?: boolean })
  | (Base & { type: "num"; min: number; max: number })
  | (Base & { type: "select"; options: [string, string][] })
  | (Base & { type: "ram" })
  | (Base & { type: "info" });
export type Section = { id: string; title: string; fields: Field[]; custom?: ReactNode; after?: ReactNode };

const SECTIONS_SERVER: Section[] = [
  {
    id: "servidor",
    title: "Servidor",
    fields: [
      { k: "motd", label: "Mensaje del día", desc: "Aparece en la lista de servidores del juego.", type: "text", prop: "motd", restart: true },
      { k: "max", label: "Máximo de jugadores", type: "num", min: 1, max: 1000, prop: "max-players", restart: true },
      { k: "gamemode", label: "Modo de juego", desc: "Para quien entra por primera vez.", type: "select", prop: "gamemode", options: [["survival", "Supervivencia"], ["creative", "Creativo"], ["adventure", "Aventura"], ["spectator", "Espectador"]] },
      { k: "hardcore", label: "Hardcore", desc: "Al morir, el jugador pasa a espectador.", type: "bool", prop: "hardcore", restart: true },
      { k: "cmdblock", label: "Bloques de comandos", type: "bool", prop: "enable-command-block", restart: true },
    ],
  },
  {
    id: "acceso",
    title: "Acceso",
    fields: [
      { k: "online", label: "Verificar cuentas de Mojang", desc: "Desactívalo solo si usas un proxy como Velocity.", type: "bool", prop: "online-mode", restart: true },
      { k: "whitelist", label: "Whitelist", type: "bool", prop: "white-list" },
      { k: "enforce", label: "Expulsar a quien no esté en la whitelist", desc: "Al activar la whitelist o recargarla.", type: "bool", prop: "enforce-whitelist", restart: true },
      { k: "spawnprot", label: "Protección del spawn", desc: "Radio en bloques que solo los operadores pueden modificar.", type: "num", min: 0, max: 64, prop: "spawn-protection", restart: true },
    ],
  },
  {
    id: "red",
    title: "Red",
    fields: [
      { k: "port", label: "Puerto", type: "num", min: 1024, max: 65535, prop: "server-port", restart: true },
      { k: "ip", label: "IP de escucha", desc: "Vacío para escuchar en todas.", type: "text", mono: true, prop: "server-ip", restart: true },
      { k: "rcon", label: "RCON", desc: "Consola remota por TCP. Necesita rcon.password.", type: "bool", prop: "enable-rcon", restart: true },
      { k: "mgmt", label: "Protocolo de administración", desc: "Disponible desde 1.21.9.", type: "bool", prop: "management-server-enabled", restart: true },
    ],
  },
  {
    id: "rendimiento",
    title: "Rendimiento",
    fields: [
      { k: "view", label: "Distancia de visión", type: "num", min: 2, max: 32, prop: "view-distance", restart: true },
      { k: "sim", label: "Distancia de simulación", type: "num", min: 2, max: 32, prop: "simulation-distance", restart: true },
      { k: "sync", label: "Sincronizar escritura de chunks", type: "bool", prop: "sync-chunk-writes", restart: true },
    ],
  },
  {
    id: "java",
    title: "Inicio y Java",
    fields: [
      { k: "ram", label: "Memoria", type: "ram", restart: true },
      { k: "java", label: "Java", type: "select", restart: true, options: [] },
      { k: "jar", label: "Archivo del servidor", type: "select", restart: true, options: [] },
      { k: "aikar", label: "Flags de Aikar", desc: "Ajustes del recolector de basura recomendados para Paper.", type: "bool", restart: true },
      { k: "autorestart", label: "Reiniciar si se cae", desc: "Vuelve a arrancar a los 10 s. Se detiene tras 4 intentos en 5 minutos.", type: "bool" },
    ],
  },
  {
    id: "workflows",
    title: "Workflows",
    fields: [{ k: "wf_max", label: "Tiempo máximo de una ejecución", desc: "En minutos. Al pasarlo, el workflow se corta en el paso en que vaya y se liberan sus procesos.", type: "num", min: 1, max: 1440 }],
  },
  {
    id: "salud",
    title: "Salud",
    fields: [
      { k: "h_tps", label: "Avisar si el TPS baja de", type: "num", min: 10, max: 20 },
      { k: "h_mspt", label: "Avisar si el MSPT pasa de", desc: "En milisegundos. Cada tick tiene 50 ms.", type: "num", min: 20, max: 100 },
      { k: "h_heap", label: "Avisar con la memoria de Java al", desc: "Porcentaje de -Xmx.", type: "num", min: 50, max: 99 },
      { k: "h_disk", label: "Avisar con el disco al", desc: "Porcentaje usado.", type: "num", min: 50, max: 99 },
      { k: "h_backup", label: "Avisar si no hay respaldo en", desc: "Horas desde el último respaldo completo.", type: "num", min: 1, max: 168 },
      { k: "h_updates", label: "Buscar actualizaciones de plugins", desc: "Una vez al día en Modrinth, Hangar y SpigotMC.", type: "bool" },
    ],
  },
];

/** Un proxy: sin mundo ni jugabilidad; lo suyo es la entrada a la red. */
function proxySections(velocity: boolean): Section[] {
  const pick = (v: string, b: string) => (velocity ? v : b);
  const base = SECTIONS_SERVER.filter((s) => ["java", "workflows", "salud"].includes(s.id)).map((s) =>
    s.id === "salud"
      ? { ...s, fields: s.fields.filter((f) => !["h_tps", "h_mspt"].includes(f.k)) }
      : s.id === "java"
        ? { ...s, fields: s.fields.map((f) => (f.k === "aikar" ? { ...f, label: "Flags recomendadas", desc: "Las que recomienda Velocity para el recolector de basura." } : f)) }
        : s,
  );
  return [
    {
      id: "proxy",
      title: "Proxy",
      fields: [
        { k: "motd", label: "Mensaje del día", desc: "El que se ve en la lista de servidores del juego.", type: "text", prop: pick("motd", "listeners.motd"), restart: true },
        { k: "max", label: "Jugadores máximos que se muestran", desc: "Solo afecta a la lista; cada servidor tiene su propio límite.", type: "num", min: 1, max: 5000, prop: pick("show-max-players", "listeners.max_players"), restart: true },
        { k: "online", label: "Verificar cuentas de Mojang", desc: "Apagado, cualquiera puede entrar a la red con el nombre de otro.", type: "bool", prop: pick("online-mode", "online_mode"), restart: true },
      ],
    },
    {
      id: "red",
      title: "Red",
      fields: [
        { k: "port", label: "Puerto", desc: "Por donde entran los jugadores, en todas las interfaces.", type: "num", min: 1024, max: 65535, prop: pick("bind", "listeners.host"), restart: true },
        { k: "compression", label: "Comprimir paquetes desde", desc: "En bytes. -1 desactiva la compresión.", type: "num", min: -1, max: 1024, prop: pick("compression-threshold", "network_compression_threshold"), restart: true },
        { k: "haproxy", label: "Protocolo PROXY", desc: "Solo con un balanceador como HAProxy delante.", type: "bool", prop: pick("haproxy-protocol", "listeners.proxy_protocol"), restart: true },
      ],
    },
    ...base,
  ];
}

/** Puerto ocupado en esta máquina por otro servidor o proceso. */
function portTaken(port: number, self: ServerInfo) {
  const owner = getServers().find((s) => s.id !== self.id && s.port === port);
  if (owner) return `Lo usa ${owner.name}`;
  const other = usedPorts()[port];
  return other && port !== self.port && !getServers().some((s) => s.port === port) ? `Lo usa ${other}` : null;
}

const H_KEYS = ["h_tps", "h_mspt", "h_heap", "h_disk", "h_backup", "h_updates"];

/* Lo de Ajustes que también es de otra página pide además el permiso de esa página (el backend exige lo mismo). */
const PERM_NAME: Record<string, string> = {
  "jugadores.admin": "administrar jugadores",
  "mundos.edit": "editar Mundos",
  "red.edit": "editar la Red",
  "tareas.edit": "editar Workflows",
  "salud.edit": "editar Salud",
};
function fieldPerm(k: string, px: boolean): string | undefined {
  if (k === "whitelist" || k === "enforce") return "jugadores.admin";
  if (k === "view" || k === "sim") return "mundos.edit";
  if (k === "compression" || k === "haproxy") return "red.edit";
  if (px && (k === "motd" || k === "max" || k === "online")) return "red.edit";
  if (k === "wf_max") return "tareas.edit";
  if (H_KEYS.includes(k)) return "salud.edit";
  return undefined;
}
/** Secciones que solo se muestran a quien ve esa página. */
const SECTION_VIEW: Record<string, string> = { workflows: "tareas.view", salud: "salud.view" };
const thresholds = (): Record<string, V> => ({ h_tps: getThresholds().tps, h_mspt: getThresholds().mspt, h_heap: getThresholds().heap, h_disk: getThresholds().disk, h_backup: getThresholds().backupH, h_updates: true });
const pushThresholds = (v: Record<string, V>) => setThresholds({ tps: Number(v.h_tps), mspt: Number(v.h_mspt), heap: Number(v.h_heap), disk: Number(v.h_disk), backupH: Number(v.h_backup) });

export { fmtGB };
const gb = (n: number) => `${fmtGB(n)} GB`;

/** Memoria: el deslizador para lo habitual y el campo para un valor exacto. */
export function RamInput({ value, max, onChange, min = 0.5, disabled }: { value: number; max: number; onChange: (v: number) => void; min?: number; disabled?: boolean }) {
  const top = Math.max(min, Math.floor(max * 4) / 4);
  return (
    <div className="flex shrink-0 items-center gap-4">
      <Slider aria-label="Memoria" value={Math.min(value, top)} minValue={min} maxValue={top} step={0.5} isDisabled={disabled} onChange={(x) => onChange(x as number)} className="w-56">
        <div className="flex justify-between text-xs text-subtle">
          <span>{gb(min)}</span>
          <span>{gb(top)}</span>
        </div>
        <Slider.Track>
          <Slider.Fill />
          <Slider.Thumb />
        </Slider.Track>
      </Slider>
      <NumberField aria-label="Memoria en GB" value={value} minValue={min} maxValue={top} step={0.25} isDisabled={disabled} onChange={(x) => Number.isFinite(x) && onChange(x)} className="w-32" formatOptions={{ maximumFractionDigits: 2, useGrouping: false }}>
        <NumberField.Group>
          <NumberField.DecrementButton />
          <NumberField.Input className="w-full text-center" />
          <NumberField.IncrementButton />
        </NumberField.Group>
      </NumberField>
      <span className="text-xs text-subtle">GB</span>
    </div>
  );
}

function Control({ f, v, set, disabled, invalid, ramMax }: { f: Field; v: V; set: (v: V) => void; disabled?: boolean; invalid?: boolean; ramMax: number }) {
  switch (f.type) {
    case "bool":
      return <Toggle label={f.label} on={!!v} onChange={set} disabled={disabled} />;
    case "text":
      return (
        <TextField aria-label={f.label} value={String(v ?? "")} onChange={set} isDisabled={disabled} className="w-72 shrink-0">
          <Input className={f.mono ? "font-mono" : ""} />
        </TextField>
      );
    case "num":
      return (
        <NumberField aria-label={f.label} value={Number(v)} minValue={f.min} maxValue={f.max} onChange={(x) => Number.isFinite(x) && set(x)} isDisabled={disabled} isInvalid={invalid} className="w-36 shrink-0" formatOptions={{ useGrouping: false }}>
          <NumberField.Group>
            <NumberField.DecrementButton />
            <NumberField.Input className="w-full text-center" />
            <NumberField.IncrementButton />
          </NumberField.Group>
        </NumberField>
      );
    case "select":
      return (
        <Select aria-label={f.label} value={String(v)} onChange={(x) => set(String(x))} isDisabled={disabled} className="w-64 shrink-0">
          <Select.Trigger>
            <Select.Value />
            <Select.Indicator />
          </Select.Trigger>
          <Select.Popover>
            <ListBox>
              {f.options.map(([id, l]) => (
                <ListBox.Item key={id} id={id} textValue={l}>
                  {l}
                  <ListBox.ItemIndicator />
                </ListBox.Item>
              ))}
            </ListBox>
          </Select.Popover>
        </Select>
      );
    case "ram":
      return <RamInput value={Number(v)} max={ramMax} onChange={set} disabled={disabled} />;
    case "info":
      return <span className="shrink-0 font-mono text-[13px] text-muted">{String(v)}</span>;
  }
}

/** Esqueleto común de Ajustes y Ajustes del panel: índice a la izquierda, secciones y barra de guardar. */
export function SettingsLayout({
  title,
  sections,
  saved,
  vals,
  setVals,
  errors = {},
  locked = {},
  ramMax = 0,
  busy,
  onSave,
  onSaveRestart,
  footer,
  loading,
  compact,
  readOnly,
}: {
  title: string;
  sections: Section[];
  saved: Record<string, V>;
  vals: Record<string, V>;
  setVals: (fn: (v: Record<string, V>) => Record<string, V>) => void;
  errors?: Record<string, string>;
  locked?: Record<string, string>;
  ramMax?: number;
  busy: boolean;
  onSave: () => void;
  onSaveRestart?: () => void;
  footer?: ReactNode;
  loading?: boolean;
  compact?: boolean;
  /** Sin permiso para cambiar: se ve todo, nada se puede tocar. */
  readOnly?: boolean;
}) {
  const [active, setActive] = useState(sections[0].id);
  const dirtyKeys = Object.keys(vals).filter((k) => vals[k] !== saved[k]);
  const blocked = Object.keys(errors).length > 0;
  const needsRestart = !!onSaveRestart && sections.flatMap((s) => s.fields).some((f) => f.restart && dirtyKeys.includes(f.k));

  // Sección activa según el scroll. Al llegar al fondo se marca la última, aunque no alcance a subir hasta arriba.
  const lockUntil = useRef(0);
  useEffect(() => {
    if (compact) return;
    const on = () => {
      if (performance.now() < lockUntil.current) return;
      const doc = document.scrollingElement ?? document.documentElement;
      if (doc.scrollTop + window.innerHeight >= doc.scrollHeight - 8) return setActive(sections[sections.length - 1].id);
      let cur = sections[0].id;
      for (const s of sections) {
        const el = document.getElementById(s.id);
        if (el && el.getBoundingClientRect().top <= window.innerHeight * 0.3) cur = s.id;
      }
      setActive(cur);
    };
    on();
    window.addEventListener("scroll", on, { passive: true, capture: true });
    return () => window.removeEventListener("scroll", on, { capture: true });
  }, [sections, compact]);

  // Llegar con #seccion (p. ej. desde Workflows): se baja hasta ella y se resalta un momento.
  const [flash, setFlash] = useState<string | null>(null);
  useEffect(() => {
    if (loading) return;
    const h = decodeURIComponent(location.hash.slice(1));
    if (!sections.some((s) => s.id === h)) return;
    const t1 = setTimeout(() => {
      lockUntil.current = performance.now() + 900;
      setActive(h);
      document.getElementById(h)?.scrollIntoView({ behavior: "smooth", block: "start" });
      setFlash(h);
    }, 200);
    const t2 = setTimeout(() => setFlash(null), 2200);
    return () => (clearTimeout(t1), clearTimeout(t2));
  }, [loading]);

  const body = loading ? (
    <div className="grid h-60 place-items-center">
      <Spinner size="sm" />
    </div>
  ) : (
    <div className={`flex flex-col gap-10 ${compact ? "" : "pt-14"}`}>
      {sections.map((s, si) => (
        <motion.section key={s.id} id={s.id} className="scroll-mt-24" initial={{ opacity: 0, y: 10 }} animate={{ opacity: 1, y: 0 }} transition={{ duration: 0.4, ease: EASE, delay: si * 0.04 }}>
          <h2 className="mb-3 text-[15px] font-semibold">{s.title}</h2>
          <div className={`overflow-hidden rounded-xl border bg-surface transition-[border-color,box-shadow] duration-500 ${flash === s.id ? "border-accent shadow-[0_0_0_3px_rgb(57_135_229/0.18)]" : "border-line"}`}>
            {s.custom}
            {s.fields.map((f) => {
              const dirty = dirtyKeys.includes(f.k);
              return (
                <div key={f.k} className="relative flex min-h-[68px] items-center justify-between gap-8 border-b border-line px-5 py-3.5 last:border-b-0">
                  <AnimatePresence>{dirty && <motion.span initial={{ scaleY: 0 }} animate={{ scaleY: 1 }} exit={{ scaleY: 0 }} className="absolute inset-y-3 left-0 w-0.5 rounded-full bg-warning" />}</AnimatePresence>
                  <div className="min-w-0">
                    <p className="flex items-center gap-2 text-[13.5px]">
                      {f.label}
                      {f.restart && <IconRefresh className="size-3.5 text-subtle" aria-label="Se aplica al reiniciar" />}
                    </p>
                    {errors[f.k] ? <p className="mt-0.5 text-xs text-danger">{errors[f.k]}</p> : locked[f.k] ? <p className="mt-0.5 text-xs text-subtle">{locked[f.k]}</p> : f.desc && <p className="mt-0.5 text-xs text-subtle">{f.desc}</p>}
                    {f.prop && <p className="mt-0.5 font-mono text-[11px] text-[#55554f]">{f.prop}</p>}
                  </div>
                  <Control f={f} v={vals[f.k]} set={(v) => setVals((x) => ({ ...x, [f.k]: v }))} disabled={!!locked[f.k] || busy || readOnly} invalid={!!errors[f.k]} ramMax={ramMax} />
                </div>
              );
            })}
            {s.after}
          </div>
        </motion.section>
      ))}
      {footer}
    </div>
  );

  return (
    <div className={compact ? "" : "mx-auto grid w-full max-w-[1180px] grid-cols-[200px_minmax(0,1fr)] gap-10 px-8 pt-7 pb-40"}>
      {!compact && (
        <aside className="sticky top-20 self-start">
          <h1 className="mb-5 text-2xl font-semibold tracking-tight">{title}</h1>
          <nav className="flex flex-col gap-0.5 border-l border-line">
            {sections.map((s) => {
              const on = s.id === active;
              const dirty = s.fields.some((f) => dirtyKeys.includes(f.k));
              return (
                <a
                  key={s.id}
                  href={`#${s.id}`}
                  onClick={(e) => {
                    e.preventDefault();
                    setActive(s.id);
                    lockUntil.current = performance.now() + 700;
                    document.getElementById(s.id)?.scrollIntoView({ behavior: "smooth", block: "start" });
                  }}
                  className={`relative -ml-px flex h-8 items-center gap-2 pl-4 text-[13.5px] transition-colors ${on ? "text-foreground" : "text-muted hover:text-foreground"}`}
                >
                  {on && <motion.span layoutId="settings-nav" className="absolute inset-y-1 left-0 w-px bg-foreground" transition={{ type: "spring", duration: 0.35, bounce: 0.15 }} />}
                  {s.title}
                  {dirty && <span className="size-1.5 rounded-full bg-warning" />}
                </a>
              );
            })}
          </nav>
        </aside>
      )}

      {body}

      <AnimatePresence>
        {dirtyKeys.length > 0 && !readOnly && (
          <motion.div
            initial={{ y: 24, opacity: 0, x: compact ? 0 : "-50%" }}
            animate={{ y: 0, opacity: 1, x: compact ? 0 : "-50%" }}
            exit={{ y: 24, opacity: 0, x: compact ? 0 : "-50%" }}
            transition={{ duration: 0.28, ease: EASE }}
            className={`z-30 flex items-center gap-4 rounded-xl border border-line-strong bg-[#161616] py-2 pr-2 pl-4 text-[13px] whitespace-nowrap shadow-[0_16px_40px_-12px_rgb(0_0_0/0.9)] ${compact ? "sticky bottom-0 mt-6 justify-end" : "fixed bottom-6 left-[calc(50%+124px)]"}`}
          >
            <span>
              <span className="num">{dirtyKeys.length}</span> {dirtyKeys.length === 1 ? "cambio sin guardar" : "cambios sin guardar"}
              {needsRestart && <span className="text-subtle"> · requiere reinicio</span>}
            </span>
            <Button size="sm" variant="ghost" isDisabled={busy} onPress={() => setVals(() => saved)}>
              Descartar
            </Button>
            {needsRestart && (
              <Button size="sm" variant="secondary" isDisabled={blocked || busy} onPress={onSaveRestart}>
                Guardar y reiniciar
              </Button>
            )}
            <Button size="sm" variant="primary" isDisabled={blocked || busy} onPress={onSave}>
              {busy && <Spinner size="sm" color="current" />}
              Guardar
            </Button>
          </motion.div>
        )}
      </AnimatePresence>
    </div>
  );
}

type Loaded = { values: Record<string, V>; java: number[]; jars: string[]; minMB: number; maxMB: number };

export function Ajustes() {
  const { restart, info, state } = useServer();
  const can = useCan(info.id);
  const px = info.kind === "proxy";
  const base = useState(() => (px ? proxySections(info.sw === "Velocity") : SECTIONS_SERVER))[0];
  const [meta, setMeta] = useState<Loaded | null>(null);
  const [saved, setSaved] = useState<Record<string, V>>({});
  const [vals, setVals] = useState<Record<string, V>>({});
  const [busy, setBusy] = useState(false);
  const [loadErr, setLoadErr] = useState<string | null>(null);
  const proxy = info.behind ? getServer(info.behind) : undefined;
  const actions = useServerActions();

  const load = async () => {
    setLoadErr(null);
    try {
      const sid = encodeURIComponent(info.id);
      const [st, wf] = await Promise.all([api.get<Loaded>(`/api/servers/${sid}/settings`), api.get<{ maxMin: number }>(`/api/servers/${sid}/workflows`)]);
      const v: Record<string, V> = { ...st.values, wf_max: wf.maxMin, ...thresholds() };
      if (px && info.net) Object.assign(v, { motd: info.net.motd, max: info.net.showMax, online: info.net.onlineMode });
      setMeta(st);
      setSaved(v);
      setVals(v);
    } catch (e) {
      setLoadErr(messageOf(e));
    }
  };
  useEffect(() => {
    void load();
  }, [info.id]);

  // Java y jar: las opciones reales de este servidor.
  const sections: Section[] = base.filter((s) => !SECTION_VIEW[s.id] || can(SECTION_VIEW[s.id])).map((s) => ({
    ...s,
    fields: s.fields.map((f): Field => {
      if (f.k === "java" && f.type === "select") return { ...f, options: (meta?.java ?? []).map((j) => [String(j), `Java ${j} (Temurin)`] as [string, string]) };
      if (f.k === "jar" && f.type === "select") return { ...f, options: (meta?.jars ?? []).map((j) => [j, j] as [string, string]) };
      return f;
    }),
  }));
  // Clonar, comprimir y quitar van al final de la primera sección (Servidor / Proxy), cada una con su permiso.
  if (sections[0] && (actions.clone || actions.archive || actions.remove))
    sections[0] = {
      ...sections[0],
      after: (
        <>
          <CopyActions />
          {actions.remove && <RemoveAction />}
        </>
      ),
    };
  // Migrar va en su propia sección, justo después.
  if (sections[0] && actions.migrate) sections.splice(1, 0, { id: "migrar", title: "Migrar", fields: [], custom: <MigrateSection /> });

  // Lo que decide el proxy que tiene delante.
  const locked: Record<string, string> = proxy
    ? {
        online: `Las cuentas las verifica ${proxy.name}. Sácalo de la red para cambiarlo.`,
        ...(info.bind === "local" ? { ip: `Solo ${proxy.name} entra, por 127.0.0.1. Se cambia desde Red en ${proxy.name}.` } : {}),
      }
    : {};
  if (can("ajustes.edit"))
    for (const s of sections)
      for (const f of s.fields) {
        const p = fieldPerm(f.k, px);
        if (p && !can(p) && !locked[f.k]) locked[f.k] = `Tu rol no permite ${PERM_NAME[p]}.`;
      }
  const errors: Record<string, string> = {};
  const taken = portTaken(Number(vals.port), info);
  if (taken && vals.port !== saved.port) errors.port = taken;
  if (proxy && Number(vals.port) === proxy.port) errors.port = `Es el puerto de ${proxy.name}`;

  const save = async (andRestart: boolean) => {
    const changed = Object.keys(vals).filter((k) => vals[k] !== saved[k]);
    const netKeys = px ? ["motd", "max", "online"] : [];
    const backend = changed.filter((k) => k !== "wf_max" && !H_KEYS.includes(k) && !netKeys.includes(k));
    setBusy(true);
    try {
      const sid = encodeURIComponent(info.id);
      let res: { restart: boolean; live: string[] } = { restart: false, live: [] };
      if (backend.length) res = await api.post(`/api/servers/${sid}/settings`, { values: Object.fromEntries(backend.map((k) => [k, vals[k]])) });
      if (changed.includes("wf_max")) await api.post(`/api/servers/${sid}/workflows/settings`, { maxMin: Number(vals.wf_max) });
      if (changed.some((k) => H_KEYS.includes(k))) pushThresholds(vals);
      if (px && info.net && changed.some((k) => netKeys.includes(k))) {
        setNet(info.id, { motd: String(vals.motd), showMax: Number(vals.max), onlineMode: !!vals.online });
        res.restart = res.restart || state !== "offline";
      }
      // El proxy tiene anotado el puerto de este servidor.
      if (proxy?.net && changed.includes("port")) setNet(proxy.id, { backends: proxy.net.backends.map((b) => (b.serverId === info.id ? { ...b, port: Number(vals.port) } : b)) });
      setSaved(vals);
      void refreshServers();
      if (andRestart) {
        restart();
        toast.success("Ajustes guardados", { description: "Reiniciando para aplicarlos." });
      } else if (res.restart) {
        toast.success("Ajustes guardados", { description: "Algunos se aplican al reiniciar.", actionProps: { children: "Reiniciar", onPress: () => restart() } });
      } else {
        toast.success("Ajustes guardados", { description: res.live.length ? "Aplicados en el servidor." : undefined });
      }
    } catch (e) {
      toast.danger("No se guardaron los ajustes", { description: messageOf(e) });
    } finally {
      setBusy(false);
    }
  };

  if (loadErr)
    return (
      <div className="mx-auto flex max-w-md flex-col items-center gap-3 px-8 pt-24 text-center">
        <p className="text-[13.5px] text-danger">{loadErr}</p>
        <Button size="sm" variant="secondary" onPress={() => void load()}>
          Reintentar
        </Button>
      </div>
    );

  return (
    <SettingsLayout
      title="Ajustes"
      sections={sections}
      saved={saved}
      vals={vals}
      setVals={setVals}
      errors={errors}
      locked={locked}
      ramMax={(meta?.maxMB ?? 0) / 1024}
      busy={busy}
      loading={!meta}
      readOnly={!can("ajustes.edit")}
      onSave={() => void save(false)}
      onSaveRestart={state === "offline" || !can("resumen.power") ? undefined : () => void save(true)}
    />
  );
}

/* ---------- Ajustes del panel: valen para todos los servidores ---------- */

const PANEL_SECTIONS: Section[] = [
  {
    id: "general",
    title: "General",
    fields: [
      { k: "lang", label: "Idioma", desc: "Por ahora solo en español.", type: "select", options: [["es", "Español"]] },
    ],
  },
  { id: "https", title: "Conexión segura", fields: [], custom: <PanelHttps /> },
  {
    id: "archivos",
    title: "Archivos",
    fields: [{ k: "confhist", label: "Historial de configuración", desc: "Guarda una versión cada vez que cambia un archivo de configuración.", type: "bool" }],
  },
  {
    id: "navegador",
    title: "Este navegador",
    fields: [
      { k: "maxlines", label: "Líneas en la consola", desc: "Las más viejas se descartan de la vista. El archivo completo sigue en Registros.", type: "num", min: 100, max: 5000 },
    ],
  },
];

export function AjustesPanel({ compact }: { compact?: boolean }) {
  const isOwner = !!useMe()?.owner;
  // Actualizaciones va después de General; Restablecer, al final y solo para el propietario.
  const sections: Section[] = [
    PANEL_SECTIONS[0],
    { id: "actualizaciones", title: "Actualizaciones", fields: [], custom: <Updates /> },
    ...PANEL_SECTIONS.slice(1),
    ...(isOwner ? [{ id: "restablecer", title: "Restablecer", fields: [], custom: <FactoryReset /> }] : []),
  ];
  const [saved, setSaved] = useState<Record<string, V> | null>(null);
  const [vals, setVals] = useState<Record<string, V>>({});
  const [owner, setOwner] = useState(true);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    api
      .get<{ confHistory: boolean; listen: string }>("/api/panel/settings")
      .then((r) => {
        const v = { lang: "es", confhist: r.confHistory, maxlines: MAX_LINES };
        setSaved(v);
        setVals(v);
      })
      .catch((e) => toast.danger("No se pudieron leer los ajustes del panel", { description: messageOf(e) }));
  }, []);

  const save = async () => {
    if (!saved) return;
    setBusy(true);
    try {
      if (vals.confhist !== saved.confhist) {
        try {
          await api.post("/api/panel/settings", { confHistory: !!vals.confhist });
        } catch (e) {
          setOwner(false);
          throw e;
        }
      }
      if (vals.maxlines !== saved.maxlines) setMaxLines(Number(vals.maxlines));
      setSaved(vals);
      toast.success("Ajustes del panel guardados");
    } catch (e) {
      toast.danger("No se guardaron los ajustes", { description: e instanceof Error && !("status" in e) ? e.message : messageOf(e) });
    } finally {
      setBusy(false);
    }
  };

  return (
    <SettingsLayout
      title="Ajustes del panel"
      sections={sections}
      saved={saved ?? {}}
      vals={vals}
      setVals={setVals}
      locked={{ lang: "Por ahora solo en español.", ...(owner ? {} : { confhist: "Solo el propietario puede cambiarlo." }) }}
      busy={busy}
      loading={!saved}
      compact={compact}
      onSave={() => void save()}
    />
  );
}
