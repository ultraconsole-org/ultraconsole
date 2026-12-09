import {
  AlertDialog,
  Button,
  Input,
  Label,
  ListBox,
  NumberField,
  SearchField,
  Select,
  Slider,
  Spinner,
  TextField,
  toast,
} from "@heroui/react";
import {
  IconAlertTriangle,
  IconArchive,
  IconCheck,
  IconCopy,
  IconDownload,
  IconRefreshAlert,
  IconUpload,
} from "@tabler/icons-react";
import { AnimatePresence, motion } from "motion/react";
import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { EASE } from "../../ui";
import { api, messageOf } from "../api";
import { Dot, Page, PageHeader, Panel, Toggle, stagger } from "../common";
import { ago, useServer } from "../server";
import { upload } from "../setup/data";
import { useCan } from "../team";
import { fieldCls } from "./tareas/Editors";

type World = {
  id: string;
  folder: string;
  name: string;
  dim: "overworld" | "the_nether" | "the_end" | "custom";
  key: string;
  main: boolean;
  loaded: "main" | "plugin" | "no";
  generated: boolean;
  size: number;
  chunks: number;
  seed?: string;
  spawn?: number[];
  difficulty?: string;
  rules: Record<string, string>;
  border?: { size: number; x: number; z: number };
  saved?: number;
  players: number;
};
type WorldsRes = {
  level: string;
  viewDistance: number;
  worlds: World[];
  multiverse: boolean;
};

const DIM: Record<World["dim"], { label: string; color: string }> = {
  overworld: { label: "Overworld", color: "#4f9a5a" },
  the_nether: { label: "Nether", color: "#b8473b" },
  the_end: { label: "End", color: "#8a6fd1" },
  custom: { label: "Dimensión", color: "#6b7280" },
};

const fmtSize = (b: number) =>
  b >= 1 << 30
    ? `${(b / (1 << 30)).toFixed(1)} GB`
    : b >= 1 << 20
      ? `${Math.round(b / (1 << 20))} MB`
      : `${Math.max(0, Math.round(b / 1024))} KB`;

function stateOf(w: World) {
  if (!w.generated)
    return w.dim === "the_nether" || w.dim === "the_end"
      ? "Sin generar · se crea al entrar por un portal"
      : "Sin generar";
  if (w.loaded === "main") return "Cargado";
  if (w.loaded === "plugin") return "Cargado por Multiverse";
  return w.main ? "Servidor apagado" : "No lo carga el servidor";
}

/** Los mundos se agrupan por carpeta; el nivel principal junta también world_nether y world_the_end (Paper/Spigot). */
function groupWorlds(worlds: World[], level: string) {
  const key = (w: World) =>
    [level, `${level}_nether`, `${level}_the_end`].includes(
      w.folder.split("/").pop() ?? "",
    )
      ? level
      : w.folder;
  const out: { key: string; name: string; main: boolean; worlds: World[] }[] =
    [];
  for (const w of worlds) {
    const k = key(w);
    let g = out.find((x) => x.key === k);
    if (!g)
      out.push(
        (g = {
          key: k,
          name: k === level ? level : (k.split("/").pop() ?? k),
          main: k === level,
          worlds: [],
        }),
      );
    g.worlds.push(w);
  }
  return out;
}

function WorldList({
  worlds,
  level,
  cur,
  onPick,
  onImported,
}: {
  worlds: World[];
  level: string;
  cur: string;
  onPick: (id: string) => void;
  onImported: () => void;
}) {
  const { info } = useServer();
  const canEdit = useCan(info.id)("mundos.edit");
  const total = worlds.reduce((a, w) => a + w.size, 0) || 1;
  const [up, setUp] = useState<number | null>(null);
  const importZip = async (f: File) => {
    const name =
      f.name
        .replace(/\.zip$/i, "")
        .replace(/[^A-Za-z0-9_-]+/g, "_")
        .slice(0, 48) || "mundo";
    setUp(0);
    try {
      const u = await upload(f, ".zip", setUp).done;
      setUp(1);
      const r = await api.post<{ name: string }>(
        `/api/servers/${encodeURIComponent(info.id)}/worlds/import`,
        { upload: u.id, name },
      );
      toast.success(`${r.name} importado`, {
        description:
          "Queda en la carpeta del servidor. Para jugar en él hace falta cargarlo, por ejemplo con Multiverse.",
      });
      onImported();
    } catch (e) {
      toast.danger("No se importó", { description: messageOf(e) });
    } finally {
      setUp(null);
    }
  };
  return (
    <div className="flex flex-col gap-2">
      {groupWorlds(worlds, level).map((g, gi, all) => (
        <div key={g.key} className="flex flex-col gap-2">
          {all.length > 1 && (
            <div className={`flex items-center gap-3 px-1 ${gi ? "pt-3" : ""}`}>
              <span className="font-mono text-xs text-muted">{g.name}</span>
              {g.main && <span className="text-xs text-subtle">principal</span>}
              <span className="h-px flex-1 bg-line" />
              <span className="num text-xs text-subtle">
                {fmtSize(g.worlds.reduce((a, w) => a + w.size, 0))}
              </span>
            </div>
          )}
          {g.worlds.map((w) => {
            const on = w.id === cur;
            const d = DIM[w.dim];
            return (
              <button
                key={w.id}
                onClick={() => onPick(w.id)}
                className={`relative rounded-xl border p-4 text-left transition-colors ${on ? "border-line-strong" : "border-line hover:border-line-strong"}`}
              >
                {on && (
                  <motion.span
                    layoutId="world-sel"
                    className="absolute inset-0 rounded-xl bg-[#151515]"
                    transition={{ duration: 0.25, ease: EASE }}
                  />
                )}
                <span
                  className={`relative flex items-center gap-3 ${w.generated ? "" : "opacity-60"}`}
                >
                  <span
                    className="size-8 shrink-0 rounded-md"
                    style={{
                      background: `linear-gradient(135deg, ${d.color}, color-mix(in srgb, ${d.color} 35%, #0a0a0a))`,
                    }}
                  />
                  <span className="min-w-0 flex-1">
                    <span className="block truncate font-mono text-[13px] font-medium">
                      {w.name}
                    </span>
                    <span className="block truncate text-xs text-subtle">
                      {d.label} · {stateOf(w)}
                    </span>
                  </span>
                  <span className="num text-xs text-muted">
                    {w.generated ? fmtSize(w.size) : "—"}
                  </span>
                </span>
                <span className="relative mt-3 block h-1 overflow-hidden rounded-full bg-[#1f1f1f]">
                  <motion.span
                    className="block h-full rounded-full"
                    style={{ background: d.color }}
                    initial={{ width: 0 }}
                    animate={{ width: `${(w.size / total) * 100}%` }}
                    transition={{ duration: 0.8, ease: EASE }}
                  />
                </span>
              </button>
            );
          })}
        </div>
      ))}
      {canEdit && (
      <label
        className={`relative flex h-12 cursor-pointer items-center justify-center gap-2 overflow-hidden rounded-xl border border-dashed border-line-strong text-[13px] text-muted transition-colors hover:border-[#3a3a3a] hover:text-foreground ${up !== null ? "pointer-events-none" : ""}`}
      >
        {up !== null && (
          <span
            className="absolute inset-y-0 left-0 bg-[#1d2a3b]"
            style={{ width: `${up * 100}%` }}
          />
        )}
        <span className="relative flex items-center gap-2">
          {up !== null ? (
            <>
              <Spinner size="sm" className="size-3.5" />{" "}
              {up < 1 ? `Subiendo ${Math.round(up * 100)}%` : "Descomprimiendo"}
            </>
          ) : (
            <>
              <IconUpload className="size-4" /> Importar mundo
            </>
          )}
        </span>
        <input
          type="file"
          accept=".zip"
          className="sr-only"
          onChange={(e) => {
            const f = e.target.files?.[0];
            if (f) void importZip(f);
            e.target.value = "";
          }}
        />
      </label>
      )}
    </div>
  );
}

/* ---------- Aplicar cambios con estado visible ----------
   Interruptores y selects se aplican al momento; los números esperan a que dejes de teclear;
   el borde del mundo se edita como borrador y se aplica con un botón. Cada fila muestra si se aplicó o falló. */

type Status = { s: "pending" | "saving" | "ok" | "error"; msg?: string };

function useApply() {
  const { state, info } = useServer();
  const [st, setSt] = useState<Record<string, Status>>({});
  const timers = useRef<Record<string, number>>({});
  const set = (k: string, v?: Status) =>
    setSt((x) => {
      const n = { ...x };
      if (v) n[k] = v;
      else delete n[k];
      return n;
    });
  const online = state === "online";
  /**
   * Aplica `change` al mundo (el panel lo manda a la consola y lo recuerda hasta que el servidor guarde)
   * y `props` a server.properties; si falla, llama a `revert`. `delay` espera antes de enviar (para números).
   */
  const apply = (
    k: string,
    change: Record<string, unknown> | null,
    revert?: () => void,
    delay = 0,
    props?: Record<string, string>,
  ) => {
    clearTimeout(timers.current[k]);
    set(k, { s: delay ? "pending" : "saving" });
    timers.current[k] = window.setTimeout(async () => {
      set(k, { s: "saving" });
      if (!online && change && !props) {
        revert?.();
        set(k, { s: "error", msg: "El servidor está apagado" });
        return;
      }
      try {
        for (const [key, value] of Object.entries(props ?? {}))
          await api.post(
            `/api/servers/${encodeURIComponent(info.id)}/properties`,
            { key, value },
          );
        if (online && change)
          await api.post(
            `/api/servers/${encodeURIComponent(info.id)}/worlds/apply`,
            change,
          );
        set(k, { s: "ok" });
        timers.current[k] = window.setTimeout(() => set(k), 1800);
      } catch (e) {
        revert?.();
        set(k, { s: "error", msg: messageOf(e) });
      }
    }, delay);
  };
  const fail = (k: string, msg: string) => set(k, { s: "error", msg });
  const clear = (k: string) => set(k);
  return { st, apply, fail, clear };
}

function Mark({ s }: { s?: Status }) {
  return (
    <span className="grid size-4 shrink-0 place-items-center">
      <AnimatePresence mode="wait" initial={false}>
        {s && (
          <motion.span
            key={s.s}
            initial={{ opacity: 0, scale: 0.6 }}
            animate={{ opacity: 1, scale: 1 }}
            exit={{ opacity: 0, scale: 0.6 }}
            transition={{ duration: 0.15, ease: EASE }}
            className="grid"
          >
            {s.s === "pending" ? (
              <span className="size-1.5 animate-pulse rounded-full bg-subtle" />
            ) : s.s === "saving" ? (
              <Spinner size="sm" className="size-3.5" />
            ) : s.s === "ok" ? (
              <IconCheck className="size-4 text-success" stroke={2.5} />
            ) : (
              <IconAlertTriangle className="size-4 text-danger" />
            )}
          </motion.span>
        )}
      </AnimatePresence>
    </span>
  );
}

function ErrorLine({ s, onRetry }: { s?: Status; onRetry: () => void }) {
  return (
    <AnimatePresence initial={false}>
      {s?.s === "error" && (
        <motion.span
          initial={{ opacity: 0, height: 0 }}
          animate={{ opacity: 1, height: "auto" }}
          exit={{ opacity: 0, height: 0 }}
          transition={{ duration: 0.18, ease: EASE }}
          className="block overflow-hidden text-xs text-danger"
        >
          No se aplicó · {s.msg}.{" "}
          <button
            type="button"
            onClick={onRetry}
            className="underline underline-offset-2 hover:text-foreground"
          >
            Reintentar
          </button>
        </motion.span>
      )}
    </AnimatePresence>
  );
}

/** Resumen en la cabecera de un panel: aplicando, aplicado o con errores. */
function PanelStatus({ st }: { st: Record<string, Status> }) {
  const vals = Object.values(st);
  const err = vals.filter((v) => v.s === "error").length;
  const busy = vals.some((v) => v.s === "saving" || v.s === "pending");
  const ok = vals.some((v) => v.s === "ok");
  const key = err ? "err" : busy ? "busy" : ok ? "ok" : "idle";
  return (
    <AnimatePresence mode="wait" initial={false}>
      {key !== "idle" && (
        <motion.span
          key={key}
          initial={{ opacity: 0, y: 3 }}
          animate={{ opacity: 1, y: 0 }}
          exit={{ opacity: 0, y: -3 }}
          transition={{ duration: 0.15 }}
          className={`text-xs ${err ? "text-danger" : busy ? "text-subtle" : "text-success"}`}
        >
          {err
            ? `${err} sin aplicar`
            : busy
              ? "Aplicando…"
              : "Cambios aplicados"}
        </motion.span>
      )}
    </AnimatePresence>
  );
}

/* Reglas: se muestran las que guarda el level.dat del mundo, con su nombre de esta versión (camelCase o snake_case). */
const RULE_LABELS: Record<string, string> = {
  keepInventory: "Conservar inventario al morir",
  keep_inventory: "Conservar inventario al morir",
  doDaylightCycle: "Ciclo de día y noche",
  advance_time: "Ciclo de día y noche",
  doWeatherCycle: "Ciclo del clima",
  advance_weather: "Ciclo del clima",
  mobGriefing: "Mobs destruyen bloques",
  mob_griefing: "Mobs destruyen bloques",
  doFireTick: "El fuego se propaga",
  doInsomnia: "Aparecen phantoms",
  spawn_phantoms: "Aparecen phantoms",
  announceAdvancements: "Anunciar logros",
  show_advancement_messages: "Anunciar logros",
  doImmediateRespawn: "Reaparecer sin pantalla de muerte",
  immediate_respawn: "Reaparecer sin pantalla de muerte",
  pvp: "Combate entre jugadores",
  playersSleepingPercentage: "Jugadores que deben dormir (%)",
  players_sleeping_percentage: "Jugadores que deben dormir (%)",
  randomTickSpeed: "Velocidad de ticks aleatorios",
  random_tick_speed: "Velocidad de ticks aleatorios",
  spawnRadius: "Radio de aparición",
  respawn_radius: "Radio de aparición",
  naturalRegeneration: "Regeneración natural",
  natural_health_regeneration: "Regeneración natural",
  doMobSpawning: "Aparecen mobs",
  spawn_mobs: "Aparecen mobs",
  showDeathMessages: "Mensajes de muerte",
  show_death_messages: "Mensajes de muerte",
  doMobLoot: "Los mobs sueltan objetos",
  mob_drops: "Los mobs sueltan objetos",
  doTileDrops: "Los bloques sueltan objetos",
  block_drops: "Los bloques sueltan objetos",
  commandBlockOutput: "Avisos de bloques de comandos",
  command_block_output: "Avisos de bloques de comandos",
  sendCommandFeedback: "Respuesta de comandos en el chat",
  send_command_feedback: "Respuesta de comandos en el chat",
  maxEntityCramming: "Máximo de entidades apiladas",
  max_entity_cramming: "Máximo de entidades apiladas",
  spawn_monsters: "Aparecen monstruos",
  spawn_patrols: "Aparecen patrullas",
  spawn_wardens: "Aparecen wardens",
  spawn_wandering_traders: "Aparece el comerciante errante",
  raids: "Asaltos",
  fall_damage: "Daño por caída",
  fire_damage: "Daño por fuego",
  drowning_damage: "Daño por ahogo",
  freeze_damage: "Daño por congelación",
  entity_drops: "Las entidades sueltan objetos",
  tnt_explodes: "La TNT explota",
  fire_spread_radius_around_player: "Radio en que se propaga el fuego",
  water_source_conversion: "Se crean fuentes de agua",
  lava_source_conversion: "Se crean fuentes de lava",
  spread_vines: "Las enredaderas crecen",
  projectiles_can_break_blocks: "Los proyectiles rompen bloques",
  allow_entering_nether_using_portals: "Se puede entrar al Nether por portales",
  command_blocks_work: "Funcionan los bloques de comandos",
  spawner_blocks_work: "Funcionan los generadores de mobs",
  ender_pearls_vanish_on_death: "Las perlas de ender desaparecen al morir",
  universal_anger: "Enojo de mobs contra todos",
  forgive_dead_players: "Los mobs perdonan al morir el jugador",
  locator_bar: "Barra de localización",
  reduced_debug_info: "Pantalla de depuración reducida",
  limited_crafting: "Solo recetas desbloqueadas",
  log_admin_commands: "Registrar comandos de admins",
  global_sound_events: "Sonidos globales",
  max_snow_accumulation_height: "Altura máxima de nieve",
  players_nether_portal_default_delay: "Espera del portal al Nether",
  players_nether_portal_creative_delay: "Espera del portal en creativo",
  block_explosion_drop_decay: "Explosiones de bloques pierden objetos",
  mob_explosion_drop_decay: "Explosiones de mobs pierden objetos",
  tnt_explosion_drop_decay: "Explosiones de TNT pierden objetos",
  elytra_movement_check: "Revisar movimiento con élitros",
  player_movement_check: "Revisar movimiento de jugadores",
  spectators_generate_chunks: "Los espectadores generan chunks",
  max_block_modifications: "Máximo de bloques por comando",
  max_command_sequence_length: "Largo máximo de cadenas de comandos",
  max_command_forks: "Máximo de bifurcaciones de comandos",
};
const ORDER = Object.keys(RULE_LABELS);

function Rules({ world }: { world: World }) {
  const [vals, setVals] = useState<Record<string, string>>(world.rules);
  useEffect(() => setVals(world.rules), [world.rules]);
  const [q, setQ] = useState("");
  const { st, apply } = useApply();
  const ids = Object.keys(vals).sort((a, b) => {
    const ia = ORDER.indexOf(a),
      ib = ORDER.indexOf(b);
    if (ia >= 0 || ib >= 0) return (ia < 0 ? 1e9 : ia) - (ib < 0 ? 1e9 : ib);
    return a.localeCompare(b);
  });
  const label = (id: string) => RULE_LABELS[id] ?? id;
  const list = ids.filter((id) =>
    (label(id) + id).toLowerCase().includes(q.toLowerCase()),
  );
  const set = (id: string, v: string, prev: string, numeric = false) => {
    setVals((s) => ({ ...s, [id]: v }));
    apply(
      id,
      { world: world.id, rule: id, value: v },
      () => setVals((s) => ({ ...s, [id]: prev })),
      numeric ? 700 : 0,
    );
  };
  return (
    <Panel
      title={
        <span className="flex items-center gap-3">
          Reglas del juego <PanelStatus st={st} />
        </span>
      }
      action={
        <SearchField value={q} onChange={setQ} aria-label="Buscar regla">
          <SearchField.Group>
            <SearchField.SearchIcon />
            <SearchField.Input
              className="w-[180px]"
              placeholder="Buscar regla"
            />
            <SearchField.ClearButton />
          </SearchField.Group>
        </SearchField>
      }
      bodyClass="p-0"
    >
      <ul className="grid md:grid-cols-2">
        {list.map((id, i) => {
          const v = vals[id];
          const bool = v === "true" || v === "false";
          const num = /^-?\d+$/.test(v);
          return (
            <li
              key={id}
              className={`flex min-h-16 items-center justify-between gap-4 border-line px-5 py-3 ${i % 2 === 0 ? "md:border-r" : ""} ${i < list.length - (list.length % 2 === 0 ? 2 : 1) ? "border-b" : ""}`}
            >
              <span className="min-w-0">
                <span className="block text-[13px]">{label(id)}</span>
                <span className="block truncate font-mono text-[11px] text-subtle">
                  {id}
                </span>
                <ErrorLine
                  s={st[id]}
                  onRetry={() => set(id, vals[id], vals[id])}
                />
              </span>
              <span className="flex shrink-0 items-center gap-3">
                <Mark s={st[id]} />
                {bool ? (
                  <Toggle
                    label={label(id)}
                    on={v === "true"}
                    onChange={(x) => set(id, String(x), String(!x))}
                  />
                ) : num ? (
                  <NumberField
                    aria-label={label(id)}
                    value={Number(v)}
                    onChange={(x) =>
                      Number.isFinite(x) && set(id, String(x), v, true)
                    }
                    className="w-32"
                  >
                    <NumberField.Group>
                      <NumberField.DecrementButton />
                      <NumberField.Input className="w-full text-center" />
                      <NumberField.IncrementButton />
                    </NumberField.Group>
                  </NumberField>
                ) : (
                  <span className="font-mono text-xs text-muted">{v}</span>
                )}
              </span>
            </li>
          );
        })}
      </ul>
      {list.length === 0 && (
        <p className="py-10 text-center text-[13px] text-subtle">
          {ids.length
            ? "Ninguna regla coincide."
            : "Este mundo todavía no guarda reglas."}
        </p>
      )}
    </Panel>
  );
}

/** El borde se edita como borrador: arrastrar el slider no manda nada hasta pulsar Aplicar. */
function Border({ world }: { world: World }) {
  const init = {
    size: Math.round(world.border?.size ?? 59999968),
    x: String(Math.round(world.border?.x ?? 0)),
    z: String(Math.round(world.border?.z ?? 0)),
  };
  const [applied, setApplied] = useState(init);
  const [draft, setDraft] = useState(applied);
  const [secs, setSecs] = useState("0");
  const [custom, setCustom] = useState("5");
  const [unit, setUnit] = useState("60");
  const totalSecs =
    secs === "custom"
      ? Math.round(Number(custom.replace(",", ".")) * Number(unit))
      : Number(secs);
  const secsOk =
    secs !== "custom" ||
    (/^\d+([.,]\d+)?$/.test(custom) &&
      totalSecs > 0 &&
      totalSecs <= 30 * 24 * 3600);
  const { st, apply } = useApply();
  const s = st.border;
  const dirty =
    draft.size !== applied.size ||
    draft.x !== applied.x ||
    draft.z !== applied.z;
  const coordOk = /^-?\d+$/.test(draft.x) && /^-?\d+$/.test(draft.z);
  const fmt = (n: number) => n.toLocaleString("es-MX");
  const pct = (n: number) => `${(Math.min(n, 60000) / 60000) * 100}%`;

  const commit = () => {
    const prev = applied;
    setApplied(draft);
    apply(
      "border",
      {
        world: world.id,
        border: { size: draft.size, x: Number(draft.x), z: Number(draft.z) },
        secs: draft.size !== prev.size ? totalSecs : 0,
      },
      () => {
        setApplied(prev);
      },
    );
  };

  return (
    <Panel
      title={
        <span className="flex items-center gap-3">
          Borde del mundo <PanelStatus st={st} />
        </span>
      }
      bodyClass="p-0"
    >
      <div className="grid gap-6 p-5 md:grid-cols-[1fr_220px]">
        <div className="flex flex-col gap-5">
          <Slider
            value={Math.min(draft.size, 60000)}
            minValue={1000}
            maxValue={60000}
            step={500}
            onChange={(v) => setDraft((d) => ({ ...d, size: v as number }))}
          >
            <div className="flex justify-between">
              <Label>Diámetro</Label>
              <Slider.Output className="num text-[13px]">
                {draft.size !== applied.size && (
                  <span className="text-subtle line-through decoration-[#555]">
                    {fmt(applied.size)}
                  </span>
                )}{" "}
                {draft.size >= 59999968
                  ? "Sin límite"
                  : `${fmt(draft.size)} bloques`}
              </Slider.Output>
            </div>
            <Slider.Track>
              <Slider.Fill />
              <Slider.Thumb />
            </Slider.Track>
          </Slider>
          <div className="grid grid-cols-2 gap-3">
            <TextField
              value={draft.x}
              onChange={(x) => setDraft((d) => ({ ...d, x }))}
              isInvalid={!/^-?\d+$/.test(draft.x)}
            >
              <Label>Centro X</Label>
              <Input className="font-mono" />
            </TextField>
            <TextField
              value={draft.z}
              onChange={(z) => setDraft((d) => ({ ...d, z }))}
              isInvalid={!/^-?\d+$/.test(draft.z)}
            >
              <Label>Centro Z</Label>
              <Input className="font-mono" />
            </TextField>
          </div>
        </div>
        <div className="grid place-items-center rounded-lg border border-line bg-[#0c0c0c] p-4">
          <div className="relative grid size-36 place-items-center">
            <motion.div
              className="absolute rounded-sm border border-accent/70 bg-accent/[0.06]"
              animate={{ width: pct(applied.size), height: pct(applied.size) }}
              transition={{ duration: 0.5, ease: EASE }}
            />
            <AnimatePresence>
              {dirty && (
                <motion.div
                  className="absolute rounded-sm border border-dashed border-warning/80"
                  initial={{
                    opacity: 0,
                    width: pct(applied.size),
                    height: pct(applied.size),
                  }}
                  animate={{
                    opacity: 1,
                    width: pct(draft.size),
                    height: pct(draft.size),
                  }}
                  exit={{ opacity: 0 }}
                  transition={{ duration: 0.2, ease: EASE }}
                />
              )}
            </AnimatePresence>
            <span className="size-1.5 rounded-full bg-foreground" />
            <span className="absolute -bottom-1 text-[11px] text-subtle">
              centro {applied.x}, {applied.z}
            </span>
          </div>
        </div>
      </div>
      <AnimatePresence initial={false}>
        {(dirty || s) && (
          <motion.div
            initial={{ height: 0, opacity: 0 }}
            animate={{ height: "auto", opacity: 1 }}
            exit={{ height: 0, opacity: 0 }}
            transition={{ duration: 0.22, ease: EASE }}
            className="overflow-hidden"
          >
            <div className="flex min-h-14 items-center gap-3 border-t border-line px-5 py-2.5 text-[13px]">
              <Mark s={s} />
              <span className="min-w-0 flex-1 truncate">
                {s?.s === "saving" ? (
                  <span className="text-muted">Aplicando borde…</span>
                ) : s?.s === "ok" ? (
                  <span className="text-success">
                    Borde aplicado · {fmt(applied.size)} bloques
                  </span>
                ) : s?.s === "error" ? (
                  <span className="text-danger">No se aplicó · {s.msg}</span>
                ) : (
                  <span className="text-muted">
                    Sin aplicar
                    {draft.size !== applied.size && (
                      <span className="text-subtle">
                        {" "}
                        · diámetro{" "}
                        <span className="num">{fmt(applied.size)}</span> →{" "}
                        <span className="num text-foreground">
                          {fmt(draft.size)}
                        </span>
                      </span>
                    )}
                    {(draft.x !== applied.x || draft.z !== applied.z) && (
                      <span className="text-subtle">
                        {" "}
                        · centro {draft.x}, {draft.z}
                      </span>
                    )}
                  </span>
                )}
              </span>
              {dirty && s?.s !== "saving" && (
                <>
                  {draft.size !== applied.size && (
                    <Select
                      aria-label="Transición"
                      value={secs}
                      onChange={(v) => setSecs(String(v))}
                      className="w-36"
                    >
                      <Select.Trigger className="h-8">
                        <Select.Value />
                        <Select.Indicator />
                      </Select.Trigger>
                      <Select.Popover>
                        <ListBox>
                          {[
                            ["0", "Al instante"],
                            ["60", "En 1 minuto"],
                            ["600", "En 10 minutos"],
                            ["custom", "Otro tiempo"],
                          ].map(([id, l]) => (
                            <ListBox.Item key={id} id={id} textValue={l}>
                              {l}
                              <ListBox.ItemIndicator />
                            </ListBox.Item>
                          ))}
                        </ListBox>
                      </Select.Popover>
                    </Select>
                  )}
                  {draft.size !== applied.size && secs === "custom" && (
                    <span className="flex items-center gap-1.5">
                      <input
                        value={custom}
                        onChange={(e) =>
                          setCustom(
                            e.target.value.replace(/[^\d.,]/g, "").slice(0, 6),
                          )
                        }
                        inputMode="decimal"
                        aria-label="Duración de la transición"
                        className={`${fieldCls} num h-8 w-16 ${secsOk ? "" : "border-danger"}`}
                      />
                      <Select
                        aria-label="Unidad"
                        value={unit}
                        onChange={(v) => setUnit(String(v))}
                        className="w-24"
                      >
                        <Select.Trigger className="h-8">
                          <Select.Value />
                          <Select.Indicator />
                        </Select.Trigger>
                        <Select.Popover>
                          <ListBox>
                            {[
                              ["1", "segundos"],
                              ["60", "minutos"],
                              ["3600", "horas"],
                            ].map(([id, l]) => (
                              <ListBox.Item key={id} id={id} textValue={l}>
                                {l}
                                <ListBox.ItemIndicator />
                              </ListBox.Item>
                            ))}
                          </ListBox>
                        </Select.Popover>
                      </Select>
                    </span>
                  )}
                  <Button
                    size="sm"
                    variant="ghost"
                    onPress={() => setDraft(applied)}
                  >
                    Deshacer
                  </Button>
                  <Button
                    size="sm"
                    variant="primary"
                    isDisabled={
                      !coordOk || (draft.size !== applied.size && !secsOk)
                    }
                    onPress={commit}
                  >
                    Aplicar
                  </Button>
                </>
              )}
            </div>
          </motion.div>
        )}
      </AnimatePresence>
    </Panel>
  );
}

const DIFFS: [string, string][] = [
  ["peaceful", "Pacífica"],
  ["easy", "Fácil"],
  ["normal", "Normal"],
  ["hard", "Difícil"],
];

function General({ world, view: view0 }: { world: World; view: number }) {
  const { st, apply, fail, clear } = useApply();
  const [diff, setDiff] = useState(world.difficulty ?? "easy");
  const [spawn, setSpawn] = useState(world.spawn ? world.spawn.join(" ") : "");
  const [spawnSaved, setSpawnSaved] = useState(spawn);
  const [view, setView] = useState(view0);
  const commitSpawn = () => {
    if (spawn === spawnSaved) return;
    if (!/^-?\d+ -?\d+ -?\d+$/.test(spawn.trim()))
      return fail("spawn", "usa el formato x y z");
    const prev = spawnSaved;
    setSpawnSaved(spawn.trim());
    apply(
      "spawn",
      { world: world.id, spawn: spawn.trim().split(/\s+/).map(Number) },
      () => (setSpawn(prev), setSpawnSaved(prev)),
    );
  };
  const Lbl = ({ k, children }: { k: string; children: ReactNode }) => (
    <span className="flex items-center justify-between">
      <Label>{children}</Label>
      <Mark s={st[k]} />
    </span>
  );
  return (
    <Panel
      title={
        <span className="flex items-center gap-3">
          General <PanelStatus st={st} />
        </span>
      }
    >
      <div className="grid gap-4 md:grid-cols-3">
        <div>
          <Select
            value={diff}
            onChange={(v) => {
              const prev = diff;
              setDiff(String(v));
              apply(
                "diff",
                { world: world.id, difficulty: String(v) },
                () => setDiff(prev),
                0,
                { difficulty: String(v) },
              );
            }}
          >
            <Lbl k="diff">Dificultad</Lbl>
            <Select.Trigger>
              <Select.Value />
              <Select.Indicator />
            </Select.Trigger>
            <Select.Popover>
              <ListBox>
                {DIFFS.map(([id, l]) => (
                  <ListBox.Item key={id} id={id} textValue={l}>
                    {l}
                    <ListBox.ItemIndicator />
                  </ListBox.Item>
                ))}
              </ListBox>
            </Select.Popover>
          </Select>
          <ErrorLine
            s={st.diff}
            onRetry={() =>
              apply(
                "diff",
                { world: world.id, difficulty: diff },
                undefined,
                0,
                { difficulty: diff },
              )
            }
          />
        </div>
        <div>
          <TextField
            value={spawn}
            onChange={(v) => (
              setSpawn(v),
              st.spawn?.s === "error" && clear("spawn")
            )}
            onBlur={commitSpawn}
            onKeyDown={(e) => e.key === "Enter" && commitSpawn()}
            isInvalid={st.spawn?.s === "error"}
          >
            <Lbl k="spawn">Punto de aparición</Lbl>
            <Input className="font-mono" />
          </TextField>
          <span className="mt-1 block h-4 text-xs text-subtle">
            {st.spawn?.s === "error" ? (
              <span className="text-danger">{st.spawn.msg}</span>
            ) : spawn !== spawnSaved ? (
              "Enter para aplicar"
            ) : (
              ""
            )}
          </span>
        </div>
        <div>
          <NumberField
            value={view}
            minValue={2}
            maxValue={32}
            onChange={(v) => {
              const prev = view;
              setView(v);
              apply("view", null, () => setView(prev), 700, {
                "view-distance": String(v),
              });
            }}
          >
            <Lbl k="view">Distancia de visión</Lbl>
            <NumberField.Group>
              <NumberField.DecrementButton />
              <NumberField.Input className="w-full" />
              <NumberField.IncrementButton />
            </NumberField.Group>
          </NumberField>
          <span className="mt-1 block text-xs text-subtle">
            Se guarda en server.properties; aplica al reiniciar
          </span>
        </div>
      </div>
    </Panel>
  );
}

function ResetDialog({
  world,
  open,
  onOpenChange,
  onDone,
}: {
  world: World;
  open: boolean;
  onOpenChange: (v: boolean) => void;
  onDone: () => void;
}) {
  const { info, state } = useServer();
  const [typed, setTyped] = useState("");
  const [busy, setBusy] = useState(false);
  const go = async () => {
    setBusy(true);
    try {
      await api.post(
        `/api/servers/${encodeURIComponent(info.id)}/worlds/regenerate`,
        { world: world.id },
      );
      toast.warning(`Regenerando ${world.name}`, {
        description:
          state === "offline"
            ? "Respaldo y terreno nuevo en curso."
            : "Se respalda, se apaga el servidor, se borra el terreno y vuelve a encender.",
      });
      onOpenChange(false);
      onDone();
    } catch (e) {
      toast.danger("No se regeneró", { description: messageOf(e) });
    } finally {
      setBusy(false);
      setTyped("");
    }
  };
  return (
    <AlertDialog.Backdrop
      isOpen={open}
      onOpenChange={(v) => !busy && (onOpenChange(v), setTyped(""))}
    >
      <AlertDialog.Container>
        <AlertDialog.Dialog className="sm:max-w-[440px]">
          <AlertDialog.Header>
            <AlertDialog.Icon status="danger" />
            <AlertDialog.Heading>¿Regenerar {world.name}?</AlertDialog.Heading>
          </AlertDialog.Header>
          <AlertDialog.Body>
            <p className="text-sm text-muted">
              Se borran{" "}
              <span className="num text-foreground">
                {world.chunks.toLocaleString("es-MX")}
              </span>{" "}
              chunks y vuelven a generarse con la misma semilla. Antes se guarda
              un respaldo de la carpeta.
              {state !== "offline" && " El servidor se reinicia."}
            </p>
            <TextField value={typed} onChange={setTyped} className="mt-4">
              <Label>
                Escribe{" "}
                <span className="font-mono text-foreground">{world.name}</span>{" "}
                para confirmar
              </Label>
              <Input className="font-mono" />
            </TextField>
          </AlertDialog.Body>
          <AlertDialog.Footer>
            <Button slot="close" variant="secondary" isDisabled={busy}>
              Cancelar
            </Button>
            <Button
              variant="danger"
              isDisabled={typed !== world.name}
              isPending={busy}
              onPress={go}
            >
              {busy ? "Regenerando" : "Regenerar mundo"}
            </Button>
          </AlertDialog.Footer>
        </AlertDialog.Dialog>
      </AlertDialog.Container>
    </AlertDialog.Backdrop>
  );
}

export function Mundos() {
  const { info, state } = useServer();
  const canEdit = useCan(info.id)("mundos.edit");
  const [data, setData] = useState<WorldsRes | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const load = useCallback(async () => {
    try {
      setData(
        await api.get<WorldsRes>(
          `/api/servers/${encodeURIComponent(info.id)}/worlds`,
        ),
      );
      setErr(null);
    } catch (e) {
      setErr(messageOf(e));
    }
  }, [info.id]);
  useEffect(() => {
    void load();
    const t = window.setInterval(load, 30_000);
    return () => clearInterval(t);
  }, [load, state]);
  const [cur, setCur] = useState("");
  const [reset, setReset] = useState(false);
  const [backing, setBacking] = useState(false);
  const worlds = data?.worlds ?? [];
  const w = worlds.find((x) => x.id === cur) ?? worlds[0];
  const mainW = worlds.find((x) => x.main && x.dim === "overworld");

  const backup = async () => {
    if (!w) return;
    setBacking(true);
    try {
      // Queda en Respaldos como cualquier otro, y se puede restaurar desde ahí.
      const { job } = await api.post<{ job: string }>(
        `/api/servers/${encodeURIComponent(info.id)}/backups`,
        { items: [`w:${w.id}`], note: "Desde Mundos", format: "zip" },
      );
      for (;;) {
        await new Promise((r) => setTimeout(r, 1000));
        const j = await api.get<{
          done: boolean;
          error?: string;
          result?: { size?: number };
        }>(`/api/jobs/${encodeURIComponent(job)}`);
        if (!j.done) continue;
        if (j.error) throw new Error(j.error);
        toast.success(`Respaldo de ${w.name} creado`, {
          description: `${fmtSize(j.result?.size ?? 0)} · está en Respaldos`,
        });
        break;
      }
    } catch (e) {
      toast.danger("No se respaldó", { description: messageOf(e) });
    } finally {
      setBacking(false);
    }
  };
  const download = () => {
    if (!w) return;
    const a = document.createElement("a");
    a.href = `/api/servers/${encodeURIComponent(info.id)}/worlds/download?world=${encodeURIComponent(w.id)}`;
    a.download = "";
    document.body.appendChild(a);
    a.click();
    a.remove();
    toast(`Preparando ${w.folder}.zip`, {
      description:
        state === "online"
          ? "Se guarda el mundo a disco y empieza la descarga."
          : "La descarga empieza en unos segundos.",
    });
  };

  return (
    <Page>
      <PageHeader
        title="Mundos"
        meta={
          data ? (
            <>
              <span>
                Nivel{" "}
                <span className="font-mono text-foreground">{data.level}</span>
              </span>
              <Dot />
              <span>
                {fmtSize(worlds.reduce((a, x) => a + x.size, 0))} en total
              </span>
              {mainW?.saved ? (
                <>
                  <Dot />
                  <span>Guardado {ago(mainW.saved)}</span>
                </>
              ) : null}
            </>
          ) : undefined
        }
      />
      {!data ? (
        <p className="py-16 text-center text-[13px] text-subtle">
          {err ? (
            <span className="text-danger">{err}</span>
          ) : (
            "Leyendo la carpeta del servidor…"
          )}
        </p>
      ) : !w ? (
        <p className="py-16 text-center text-[13px] text-subtle">
          No hay mundos todavía: se crean la primera vez que arranca el
          servidor.
        </p>
      ) : (
        <motion.div
          variants={stagger.item}
          className="grid items-start gap-5 lg:grid-cols-[280px_minmax(0,1fr)]"
        >
          <div className="lg:sticky lg:top-20">
            <WorldList
              worlds={worlds}
              level={data.level}
              cur={w.id}
              onPick={setCur}
              onImported={load}
            />
          </div>
          <AnimatePresence mode="wait" initial={false}>
            <motion.div
              key={w.id}
              initial={{ opacity: 0, y: 8 }}
              animate={{ opacity: 1, y: 0 }}
              exit={{ opacity: 0, y: -4 }}
              transition={{ duration: 0.22, ease: EASE }}
              className="flex min-w-0 flex-col gap-5"
            >
              <div className="flex flex-wrap items-center gap-x-6 gap-y-3 rounded-xl border border-line bg-surface px-5 py-4">
                <div className="flex items-center gap-3">
                  <span
                    className="size-10 rounded-lg"
                    style={{
                      background: `linear-gradient(135deg, ${DIM[w.dim].color}, color-mix(in srgb, ${DIM[w.dim].color} 35%, #0a0a0a))`,
                    }}
                  />
                  <div>
                    <p className="font-mono text-[15px] font-semibold">
                      {w.name}
                    </p>
                    <p className="flex flex-wrap items-center gap-x-2 text-xs text-subtle">
                      <span>
                        {DIM[w.dim].label} · {stateOf(w)}
                        {w.generated &&
                          ` · ${w.chunks.toLocaleString("es-MX")} chunks`}
                        {w.loaded !== "no" &&
                          w.players > 0 &&
                          ` · ${w.players} ${w.players === 1 ? "jugador" : "jugadores"}`}
                        {w.saved ? ` · guardado ${ago(w.saved)}` : ""}
                      </span>
                      {w.seed && (
                        <button
                          onClick={() => (
                            navigator.clipboard?.writeText(w.seed!),
                            toast.success("Semilla copiada")
                          )}
                          className="group flex items-center gap-1 hover:text-foreground"
                        >
                          · semilla <span className="font-mono">{w.seed}</span>
                          <IconCopy className="size-3 group-hover:text-foreground" />
                        </button>
                      )}
                    </p>
                  </div>
                </div>
                <div className="ml-auto flex gap-2">
                  {canEdit && (
                  <Button
                    size="sm"
                    variant="secondary"
                    isDisabled={backing || !w.generated}
                    onPress={backup}
                    className="min-w-[118px]"
                  >
                    {backing ? (
                      <>
                        <Spinner size="sm" className="size-3.5" /> Respaldando
                      </>
                    ) : (
                      <>
                        <IconArchive /> Respaldar
                      </>
                    )}
                  </Button>
                  )}
                  <Button
                    size="sm"
                    variant="secondary"
                    isDisabled={!w.generated}
                    onPress={download}
                  >
                    <IconDownload /> Descargar
                  </Button>
                  {canEdit && (
                  <Button
                    size="sm"
                    variant="danger-soft"
                    isDisabled={
                      !w.generated ||
                      state === "starting" ||
                      state === "stopping" ||
                      state === "restarting"
                    }
                    onPress={() => setReset(true)}
                  >
                    <IconRefreshAlert /> Regenerar
                  </Button>
                  )}
                </div>
              </div>
              {w.loaded === "no" && !w.main ? (
                <p className="rounded-xl border border-line bg-surface px-5 py-6 text-[13px] text-muted">
                  {w.folder} está en la carpeta pero el servidor no lo carga
                  {data.multiverse
                    ? ": no aparece en la configuración de Multiverse."
                    : "."}
                </p>
              ) : (
                <div inert={!canEdit} className="flex flex-col gap-5">
                  {!canEdit && <p className="-mb-2 text-xs text-subtle">Solo lectura: tus roles no incluyen cambiar mundos.</p>}
                  <Rules world={w} />
                  {(w.loaded !== "no" || w.main) && w.generated && (
                    <Border key={`b-${w.id}`} world={w} />
                  )}
                  {w.main && w.dim === "overworld" && (
                    <General
                      key={`g-${w.id}`}
                      world={w}
                      view={data.viewDistance}
                    />
                  )}
                </div>
              )}
            </motion.div>
          </AnimatePresence>
        </motion.div>
      )}
      {w && (
        <ResetDialog
          world={w}
          open={reset}
          onOpenChange={setReset}
          onDone={() => window.setTimeout(load, 5000)}
        />
      )}
    </Page>
  );
}
