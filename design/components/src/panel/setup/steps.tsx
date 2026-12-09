import { Button, Input, ListBox, Select, Spinner, TextField } from "@heroui/react";
import { RamInput, fmtGB } from "../pages/Ajustes";
import { IconAlertTriangle, IconArrowUp, IconChevronRight, IconDice5, IconExternalLink, IconFileZip, IconFolder, IconRefresh, IconUpload, IconX } from "@tabler/icons-react";
import { AnimatePresence, motion } from "motion/react";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { EASE } from "../../ui";
import { Toggle } from "../common";
import {
  cmpVersion,
  family,
  humanBytes,
  javaGuess,
  javaInstalled,
  javaLine,
  JAVA_CHOICES,
  nameFromBackend,
  nextFreePort,
  randomName,
  rememberInspection,
  SOFTWARE,
  upload,
  useBrowse,
  useInspect,
  usePortCheck,
  useVersions,
  useViaPlan,
  type Finding,
  type Inspection,
  type SoftwareId,
  type Uploaded,
  type Version,
} from "./data";
import { assignedRam, freeRam, getServers, onTarget, slug, SW_NAME, useMachine } from "../servers";
import { Check, Choice, ClientRange, Row, Seg, StateIcon, StepHead, ViaSummary, type Via } from "./ui";

/* ======================= Estado ======================= */

export type WorldType = "normal" | "flat" | "void" | "amplified" | "large_biomes";
export type CreateState = {
  sw: SoftwareId | "custom";
  /** Jar subido por el usuario. */
  custom: Uploaded | null;
  /** Versión de Minecraft del jar propio (leída del jar o elegida). */
  customV: string;
  v: string;
  /** Spigot: compilar con BuildTools o bajarlo de getbukkit. */
  source: "buildtools" | "mirror";
  experimental: boolean;
  /** Java con el que corre; 0 = el recomendado para la versión. */
  java: number;
  name: string;
  port: number;
  ram: number;
  aikar: boolean;
  autostart: boolean;
  eula: boolean;
  /** online-mode: solo entran cuentas de Minecraft verificadas. */
  online: boolean;
  world: { mode: "new" | "import"; seed: string; type: WorldType; diff: "peaceful" | "easy" | "normal" | "hard"; gm: "survival" | "creative" | "adventure"; hardcore: boolean; file: Uploaded | null };
  via: Via;
};
export type ConnectState = {
  dir: string | null;
  name: string;
  /** Memoria en GB; null = la que traía el script de arranque. */
  ram: number | null;
  fixes: ("eula" | "port")[];
  port: number;
  control: "manage" | "observe";
  backup: boolean;
  warn: boolean;
  via: Via;
};

export const createServerV = (c: CreateState) => (c.sw === "custom" ? c.customV : c.v);
export const swName = (c: CreateState) => (c.sw === "custom" ? (c.custom?.name ?? "Jar propio") : SOFTWARE.find((s) => s.id === c.sw)!.name);
const cap = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

/* ======================= Subidas ======================= */

type UploadState = { name: string; q: number } | { name: string; error: string } | null;

/** Elige un archivo (clic o arrastrar) y lo sube con progreso. */
function useUploader(ext: ".zip" | ".jar", onDone: (u: Uploaded) => void) {
  const [state, setState] = useState<UploadState>(null);
  const cancel = useRef<() => void>(() => {});
  useEffect(() => () => cancel.current(), []);
  const start = (file: File) => {
    if (!file.name.toLowerCase().endsWith(ext)) {
      setState({ name: file.name, error: `Tiene que ser un archivo ${ext}.` });
      return;
    }
    setState({ name: file.name, q: 0 });
    const up = upload(file, ext, (q) => setState({ name: file.name, q }));
    cancel.current = up.cancel;
    up.done
      .then((u) => {
        setState(null);
        onDone(u);
      })
      .catch((e: Error) => setState({ name: file.name, error: e.message }));
  };
  return { state, start, cancel: () => cancel.current(), clear: () => setState(null) };
}

function DropZone({ accept, onFile, className, children }: { accept: string; onFile: (f: File) => void; className: string; children: ReactNode }) {
  const input = useRef<HTMLInputElement>(null);
  const [over, setOver] = useState(false);
  return (
    <button
      type="button"
      onClick={() => input.current?.click()}
      onDragOver={(e) => {
        e.preventDefault();
        setOver(true);
      }}
      onDragLeave={() => setOver(false)}
      onDrop={(e) => {
        e.preventDefault();
        setOver(false);
        const f = e.dataTransfer.files[0];
        if (f) onFile(f);
      }}
      className={`${className} ${over ? "border-accent text-foreground" : ""}`}
    >
      <input
        ref={input}
        type="file"
        accept={accept}
        hidden
        onChange={(e) => {
          const f = e.target.files?.[0];
          e.target.value = "";
          if (f) onFile(f);
        }}
      />
      {children}
    </button>
  );
}

function UploadProgress({ state, onCancel, onClear }: { state: Exclude<UploadState, null>; onCancel: () => void; onClear: () => void }) {
  if ("error" in state)
    return (
      <span className="relative flex w-full items-center justify-between gap-3 px-4">
        <span className="min-w-0 text-left">
          <span className="block truncate font-mono text-xs text-muted">{state.name}</span>
          <span className="block text-xs text-danger">{state.error}</span>
        </span>
        <span
          role="button"
          onClick={(e) => {
            e.stopPropagation();
            onClear();
          }}
          className="text-xs text-subtle hover:text-foreground"
        >
          Elegir otro
        </span>
      </span>
    );
  return (
    <>
      <motion.span className="absolute inset-y-0 left-0 bg-[#111a26]" animate={{ width: `${state.q * 100}%` }} transition={{ duration: 0.15, ease: "linear" }} />
      <span className="relative flex items-center gap-3 font-mono text-xs">
        {state.q >= 1 ? <Spinner size="sm" className="size-3.5" /> : null}
        {state.name} · {state.q >= 1 ? "revisando" : `${Math.round(state.q * 100)}%`}
        {state.q < 1 && (
          <span
            role="button"
            aria-label="Cancelar subida"
            onClick={(e) => {
              e.stopPropagation();
              onCancel();
            }}
            className="font-sans text-subtle hover:text-foreground"
          >
            Cancelar
          </span>
        )}
      </span>
    </>
  );
}

/* ======================= Crear: Software ======================= */

export function SoftwareStep({ c, set }: { c: CreateState; set: (p: Partial<CreateState>) => void }) {
  const machine = useMachine();
  const up = useUploader(".jar", (u) => {
    const fams = machine?.families ?? [];
    set({ sw: "custom", custom: u, customV: u.version || fams[fams.length - 1] || "1.21.4" });
  });

  return (
    <>
      <StepHead title="Software" sub="El programa que ejecuta tu servidor. Todos aceptan plugins de Bukkit." />
      <div role="radiogroup" className="flex flex-col gap-2">
        {SOFTWARE.map((s, i) => (
          <motion.div key={s.id} initial={{ opacity: 0, y: 6 }} animate={{ opacity: 1, y: 0 }} transition={{ delay: i * 0.04, duration: 0.25, ease: EASE }}>
            <Choice
              on={c.sw === s.id}
              onSelect={() => set({ sw: s.id, v: "", experimental: false })}
              title={s.name}
              note={s.note}
              desc={s.desc}
              lead={
                <span className="grid size-9 shrink-0 place-items-center rounded-md bg-[#161616] font-mono text-[13px] font-semibold" style={{ color: s.color }}>
                  {s.name[0]}
                </span>
              }
            />
          </motion.div>
        ))}
      </div>

      <div className="my-5 flex items-center gap-3 text-xs text-subtle">
        <span className="h-px flex-1 bg-line" />o<span className="h-px flex-1 bg-line" />
      </div>

      <AnimatePresence mode="wait" initial={false}>
        {c.custom ? (
          <motion.div key="file" initial={{ opacity: 0, scale: 0.98 }} animate={{ opacity: 1, scale: 1 }} exit={{ opacity: 0 }} transition={{ duration: 0.2, ease: EASE }}>
            <Choice
              on={c.sw === "custom"}
              onSelect={() => set({ sw: "custom" })}
              title={<span className="font-mono text-[13px]">{c.custom.name}</span>}
              desc={
                <>
                  {c.custom.software ? `${SW_NAME[c.custom.software] ?? cap(c.custom.software)} ${c.custom.version ?? ""}` : "No se reconoce el software; eliges la versión en el siguiente paso"}{" "}
                  <span className="text-subtle">· {humanBytes(c.custom.size)}</span>
                </>
              }
              lead={
                <span className="grid size-9 shrink-0 place-items-center rounded-md bg-[#161616]">
                  <IconFileZip className="size-4 text-muted" />
                </span>
              }
              trail={
                <span
                  role="button"
                  aria-label="Quitar"
                  onClick={(e) => {
                    e.stopPropagation();
                    set({ custom: null, sw: c.sw === "custom" ? "paper" : c.sw, v: c.sw === "custom" ? "" : c.v });
                  }}
                  className="grid size-7 place-items-center rounded-md text-subtle transition-colors hover:bg-[#1a1a1a] hover:text-foreground"
                >
                  <IconX className="size-4" />
                </span>
              }
            />
          </motion.div>
        ) : (
          <motion.div key="drop" initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0 }}>
            <DropZone
              accept=".jar"
              onFile={(f) => !up.state || "error" in up.state ? up.start(f) : undefined}
              className="relative flex h-[68px] w-full items-center justify-center gap-2.5 overflow-hidden rounded-lg border border-dashed border-[#2f2f2f] text-[13px] text-muted transition-colors hover:border-[#444] hover:text-foreground"
            >
              {up.state ? (
                <UploadProgress state={up.state} onCancel={up.cancel} onClear={up.clear} />
              ) : (
                <>
                  <IconUpload className="size-4" /> Subir mi propio .jar
                </>
              )}
            </DropZone>
          </motion.div>
        )}
      </AnimatePresence>
    </>
  );
}

/* ======================= Crear: Versión ======================= */

/** Elige una versión válida cuando llega la lista (o cuando la elegida ya no aplica). */
export function pickVersion(list: Version[] | null, cur: string, experimental: boolean) {
  if (!list?.length) return cur;
  const shown = list.filter((v) => experimental || !v.experimental);
  if (shown.some((v) => v.id === cur)) return cur;
  return (shown.find((v) => !v.experimental) ?? shown[0])?.id ?? cur;
}

export function VersionStep({ c, set }: { c: CreateState; set: (p: Partial<CreateState>) => void }) {
  const machine = useMachine();
  const families = machine?.families ?? [];
  const sw = c.sw === "custom" ? null : (c.sw as SoftwareId);
  const { list, error, retry } = useVersions(sw);

  useEffect(() => {
    if (!sw || !list) return;
    const v = pickVersion(list, c.v, c.experimental);
    const ver = list.find((x) => x.id === v);
    const src = ver?.sources?.includes(c.source) ? c.source : (ver?.sources?.[0] ?? c.source);
    if (v !== c.v || src !== c.source) set({ v, source: src });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [list, sw, c.experimental, c.v]);

  if (c.sw === "custom" && c.custom) {
    const v = c.customV;
    const opts = [...new Set([...(c.custom.version ? [c.custom.version] : []), ...families.slice().reverse()])];
    return (
      <>
        <StepHead title="Versión" sub={c.custom.version ? `La leímos dentro de ${c.custom.name}. Cámbiala solo si no es correcta.` : `No viene escrita en ${c.custom.name}. Elige la de Minecraft que usa.`} />
        <div className="rounded-lg border border-line bg-surface px-5">
          <Row label="Versión de Minecraft" hint="Con ella se eligen Java y los plugins de compatibilidad.">
            <VersionSelect value={v} options={opts} onChange={(x) => set({ customV: x })} />
          </Row>
          <Row label="Java" hint={javaLine(javaGuess(v))}>
            <span className="num text-[13px] text-muted">{javaGuess(v)}</span>
          </Row>
        </div>
      </>
    );
  }

  if (error)
    return (
      <>
        <StepHead title="Versión" />
        <div className="flex items-center justify-between rounded-lg border border-line bg-surface px-4 py-3.5 text-[13px]">
          <span className="text-danger">{error}</span>
          <Button size="sm" variant="secondary" onPress={retry}>
            <IconRefresh className="size-3.5" /> Reintentar
          </Button>
        </div>
      </>
    );
  if (!list)
    return (
      <>
        <StepHead title="Versión" />
        <p className="flex items-center gap-2 text-[13px] text-subtle">
          <Spinner size="sm" className="size-3.5" /> Consultando versiones de {SW_NAME[sw!]}…
        </p>
      </>
    );

  const hasExp = list.some((v) => v.experimental);
  const shown = list.filter((v) => c.experimental || !v.experimental);
  const latest = shown.find((v) => !v.experimental)?.id;
  const cur = list.find((v) => v.id === c.v);

  return (
    <>
      <StepHead title="Versión" sub="Versión de Minecraft del servidor. Java se instala automáticamente según la versión." />
      <div className="mb-3 flex items-center justify-between">
        <span className="text-xs text-subtle">{shown.length} versiones disponibles</span>
        {hasExp && (
          <Toggle on={c.experimental} onChange={(on) => set({ experimental: on })} label="Mostrar experimentales">
            <span className="text-xs text-muted">Mostrar experimentales</span>
          </Toggle>
        )}
      </div>
      <div role="radiogroup" className="max-h-[420px] overflow-y-auto rounded-lg border border-line bg-surface">
        {shown.map((v) => {
          const on = c.v === v.id;
          return (
            <button
              key={v.id}
              type="button"
              role="radio"
              aria-checked={on}
              onClick={() => set({ v: v.id })}
              className={`relative grid w-full grid-cols-[18px_110px_minmax(0,1fr)_110px_70px] items-center gap-4 border-b border-line px-4 text-left text-[13px] transition-colors last:border-b-0 ${on ? "bg-[#0d1520]" : "hover:bg-[#141414]"}`}
            >
              <span className="flex h-11 items-center">
                <span className={`grid size-[14px] place-items-center rounded-full border transition-colors ${on ? "border-accent" : "border-[#3a3a3a]"}`}>
                  {on && <motion.span layoutId="ver-dot" className="size-[6px] rounded-full bg-accent" transition={{ duration: 0.2, ease: EASE }} />}
                </span>
              </span>
              <span className="num truncate font-medium">{v.id}</span>
              <span className="truncate text-subtle">
                {v.experimental ? <span className="text-warning">Experimental</span> : v.id === latest ? <span className="text-accent-text">Última estable</span> : v.supported === false ? "Sin soporte" : ""}
              </span>
              <span className="num truncate text-subtle">{v.build ? `build ${v.build}` : sw === "spigot" ? (v.sources?.length === 1 && v.sources[0] === "mirror" ? "getbukkit" : "BuildTools") : ""}</span>
              <span className={`num text-right ${machine?.java.includes(v.java) ? "text-muted" : "text-subtle"}`}>Java {v.java}</span>
            </button>
          );
        })}
      </div>
      <p className="mt-3 text-xs text-subtle">{cur ? javaLine(cur.java) : ""}</p>
      {sw === "spigot" && cur && <SpigotSource c={c} set={set} v={cur} />}
    </>
  );
}

/** Spigot: compilar con BuildTools (oficial) o descargarlo ya compilado de getbukkit.org. */
function SpigotSource({ c, set, v }: { c: CreateState; set: (p: Partial<CreateState>) => void; v: Version }) {
  const machine = useMachine();
  const canBT = !!v.sources?.includes("buildtools");
  const canMirror = !!v.sources?.includes("mirror");
  const gitNote = machine?.git ? "" : machine?.helper ? " git no está instalado: se instala al crear." : "";
  const noGit = !machine?.git && !machine?.helper;
  return (
    <div className="mt-6">
      <p className="mb-2.5 text-[13px] font-medium">Origen del jar</p>
      <div role="radiogroup" className="flex flex-col gap-2">
        <Choice
          on={c.source === "buildtools"}
          disabled={!canBT || noGit}
          onSelect={() => set({ source: "buildtools" })}
          title="Compilar con BuildTools"
          note="Oficial"
          desc={
            !canBT
              ? `BuildTools no tiene ${v.id}.`
              : noGit
                ? "Necesita git y no está instalado. Instálalo con sudo apt install git, o ejecuta sudo ultraconsole update para que el panel lo instale."
                : `Compila Spigot en esta máquina a partir del código de SpigotMC. Tarda entre 3 y 10 minutos y requiere Java ${v.java}, que se descarga si no está instalado.${gitNote}`
          }
        />
        <Choice
          on={c.source === "mirror"}
          disabled={!canMirror}
          onSelect={() => set({ source: "mirror" })}
          title="Descargar de getbukkit.org"
          desc={canMirror ? "Descarga el jar ya compilado. Tarda unos segundos." : `getbukkit.org no tiene ${v.id}.`}
        />
      </div>
      <AnimatePresence initial={false}>
        {c.source === "mirror" && canMirror && (
          <motion.div initial={{ opacity: 0, height: 0 }} animate={{ opacity: 1, height: "auto" }} exit={{ opacity: 0, height: 0 }} transition={{ duration: 0.2, ease: EASE }} className="overflow-hidden">
            <div className="mt-3 flex gap-3 rounded-lg border border-[#f2b72c]/30 bg-[#f2b72c]/[0.06] px-4 py-3.5">
              <IconAlertTriangle className="mt-0.5 size-4 shrink-0 text-warning" />
              <div className="text-[13px] leading-relaxed">
                <p className="font-medium text-warning">Fuente no oficial</p>
                <p className="mt-1 text-muted">
                  getbukkit.org no pertenece a SpigotMC, pero es una de las fuentes de Spigot compilado más usadas por la comunidad. UltraConsole verifica el SHA-256 de cada descarga. Si necesitas que todo
                  provenga de SpigotMC, compila con BuildTools.
                </p>
                <a href="https://getbukkit.org/download/spigot" target="_blank" rel="noreferrer" className="mt-1.5 inline-flex items-center gap-1 text-xs text-subtle hover:text-foreground">
                  getbukkit.org/download/spigot <IconExternalLink className="size-3" />
                </a>
              </div>
            </div>
          </motion.div>
        )}
      </AnimatePresence>
    </div>
  );
}

function VersionSelect({ value, options, onChange }: { value: string; options: string[]; onChange: (v: string) => void }) {
  return (
    <Select aria-label="Versión" value={value} onChange={(x) => onChange(String(x))} className="w-40">
      <Select.Trigger>
        <Select.Value className="num" />
        <Select.Indicator />
      </Select.Trigger>
      <Select.Popover>
        <ListBox>
          {options.map((o) => (
            <ListBox.Item key={o} id={o} textValue={o}>
              <span className="num">{o}</span>
              <ListBox.ItemIndicator />
            </ListBox.Item>
          ))}
        </ListBox>
      </Select.Popover>
    </Select>
  );
}

/* ======================= Crear: Recursos ======================= */

/** Memoria sugerida: 6 GB o lo que quede libre. */
export const suggestedRam = () => Math.max(1, Math.min(6, freeRam()));
/** Problema con el nombre: vacío o repetido. La carpeta la revisa también el backend al crear. */
export function nameProblem(name: string) {
  const n = name.trim();
  if (!n) return "Ponle un nombre.";
  if ([...n].length > 40) return "Máximo 40 caracteres.";
  if (!slug(n)) return "Usa al menos una letra o un número.";
  const dup = getServers().find((s) => s.id === slug(n) || s.name.toLowerCase() === n.toLowerCase());
  if (dup) return `Ya hay un servidor llamado ${dup.name}.`;
  // La carpeta la revisa el backend (useNameCheck): si ya existe, no se deja seguir hasta el resumen.
  return nameFromBackend(n) ?? null;
}

/** `auto`: si el puerto lo eligió el panel y resulta ocupado, pasa solo al siguiente libre. */
export function PortHint({ port, onUse, auto = false }: { port: number; onUse: (p: number) => void; auto?: boolean }) {
  const check = usePortCheck(port);
  const busy = auto && !!check && !check.ok;
  useEffect(() => {
    if (busy) onUse(nextFreePort(Math.max(1024, port + 1)));
  }, [busy, port]);
  const state = !check || busy ? "c" : check.ok ? "f" : "u";
  return (
    <AnimatePresence mode="wait" initial={false}>
      <motion.span key={state} initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0 }} transition={{ duration: 0.12 }} className="flex items-center gap-1.5">
        {!check || busy ? (
          <>
            <Spinner size="sm" className="size-3" /> Comprobando…
          </>
        ) : check.ok ? (
          <span className="text-success">Libre</span>
        ) : (
          <span>
            <span className="text-danger">{check.message}</span>
            {" · "}
            <button type="button" className="text-accent-text hover:underline" onClick={() => onUse(nextFreePort(Math.max(1024, port + 1)))}>
              Usar {nextFreePort(Math.max(1024, port + 1))}
            </button>
          </span>
        )}
      </motion.span>
    </AnimatePresence>
  );
}

export function ResourcesStep({ c, set }: { c: CreateState; set: (p: Partial<CreateState>) => void }) {
  const machine = useMachine();
  const others = getServers().filter(onTarget).filter((s) => s.control !== "observe");
  const free = freeRam();
  const suggested = suggestedRam();
  const nameErr = nameProblem(c.name);
  const dir = `${machine?.serversDir ?? "/srv/ultraconsole"}/${slug(c.name) || "…"}`;
  const portTyped = useRef(false);
  const ramGB = Math.round((machine?.ramMB ?? 0) / 1024);
  const reservedGB = Math.round((machine?.reservedMB ?? 0) / 1024);

  return (
    <>
      <StepHead
        title="Recursos"
        sub={
          others.length
            ? `${ramGB} GB de memoria: ${reservedGB} GB para el sistema y ${fmtGB(assignedRam())} GB ya asignados a ${others.map((o) => o.name).join(", ")}. Quedan ${fmtGB(free)} GB.`
            : `Esta máquina tiene ${ramGB} GB de memoria, ${machine?.cores ?? 0} núcleos y ${Math.round((machine?.freeDiskMB ?? 0) / 1024)} GB libres en disco.`
        }
      />
      <div className="rounded-lg border border-line bg-surface px-5">
        <Row label="Nombre" hint={nameErr ? <span className="text-danger">{nameErr}</span> : <span className="font-mono">{dir}</span>}>
          <div className="flex items-center gap-1.5">
            <TextField aria-label="Nombre" value={c.name} onChange={(name) => set({ name })} isInvalid={!!nameErr} className="w-60">
              <Input />
            </TextField>
            <Button isIconOnly variant="ghost" size="sm" aria-label="Nombre al azar" onPress={() => set({ name: randomName("server") })}>
              <IconDice5 className="size-4" />
            </Button>
          </div>
        </Row>
        <Row label="Puerto" hint={<PortHint port={c.port} auto={!portTyped.current} onUse={(port) => set({ port })} />}>
          <TextField aria-label="Puerto" value={String(c.port)} onChange={(v) => ((portTyped.current = true), set({ port: Number(v.replace(/\D/g, "").slice(0, 5)) || 0 }))} className="w-28">
            <Input className="num text-center" />
          </TextField>
        </Row>
        <Row
          label="Memoria"
          hint={
            free < 1 ? (
              <span className="text-danger">No queda memoria sin asignar. Baja la de otro servidor en su Ajustes.</span>
            ) : c.ram === suggested ? (
              others.length ? `Sugerida · quedan ${fmtGB(free - c.ram)} GB después` : "Sugerida para esta máquina"
            ) : (
              <button type="button" className="text-accent-text hover:underline" onClick={() => set({ ram: suggested })}>
                Usar la sugerida ({fmtGB(suggested)} GB)
              </button>
            )
          }
        >
          <RamInput value={c.ram} max={Math.max(1, free)} disabled={free < 1} onChange={(ram) => set({ ram })} />
        </Row>
        <Row label="Flags de arranque optimizados" hint="Los de Aikar: menos pausas del recolector de basura.">
          <Toggle on={c.aikar} onChange={(aikar) => set({ aikar })} label="Flags optimizados" />
        </Row>
        <Row label="Encender al iniciar la máquina" hint="Si la máquina se reinicia, el servidor vuelve solo.">
          <Toggle on={c.autostart} onChange={(autostart) => set({ autostart })} label="Encender al iniciar" />
        </Row>
        <Row
          label="Verificar cuentas"
          hint={c.online ? "Solo entran jugadores con una cuenta de Minecraft comprada." : <span className="text-warning">Cualquiera puede entrar con el nombre que quiera, incluso el de un administrador.</span>}
        >
          <Toggle on={c.online} onChange={(online) => set({ online })} label="Verificar cuentas" />
        </Row>
      </div>
      <div className="mt-5">
        <Check on={c.eula} onChange={(eula) => set({ eula })}>
          Acepto el{" "}
          <a href="https://aka.ms/MinecraftEULA" target="_blank" rel="noreferrer" onClick={(e) => e.stopPropagation()} className="inline-flex items-center gap-0.5 text-foreground underline decoration-[#444] underline-offset-2 hover:decoration-foreground">
            EULA de Minecraft
            <IconExternalLink className="size-3" />
          </a>
        </Check>
      </div>
    </>
  );
}

/* ======================= Crear: Mundo ======================= */

export const TYPES: [WorldType, string][] = [
  ["normal", "Normal"],
  ["flat", "Plano"],
  ["void", "Vacío"],
  ["amplified", "Amplificado"],
  ["large_biomes", "Biomas grandes"],
];

export function WorldStep({ c, set }: { c: CreateState; set: (p: Partial<CreateState>) => void }) {
  const w = c.world;
  const sw = (p: Partial<CreateState["world"]>) => set({ world: { ...w, ...p } });
  const up = useUploader(".zip", (file) => sw({ file }));

  return (
    <>
      <StepHead title="Mundo" />
      <div className="mb-5">
        <Seg
          id="world"
          value={w.mode}
          onChange={(mode) => sw({ mode })}
          options={[
            ["new", "Mundo nuevo"],
            ["import", "Importar mundo"],
          ]}
        />
      </div>
      <AnimatePresence mode="wait" initial={false}>
        {w.mode === "new" ? (
          <motion.div key="new" initial={{ opacity: 0, y: 6 }} animate={{ opacity: 1, y: 0 }} exit={{ opacity: 0, y: -6 }} transition={{ duration: 0.18, ease: EASE }} className="rounded-lg border border-line bg-surface px-5">
            <Row label="Semilla" hint={w.seed ? undefined : "Vacía: aleatoria"}>
              <div className="flex items-center gap-1.5">
                <TextField aria-label="Semilla" value={w.seed} onChange={(seed) => sw({ seed: seed.slice(0, 64) })} className="w-56">
                  <Input placeholder="Aleatoria" className="font-mono" />
                </TextField>
                <Button isIconOnly variant="ghost" size="sm" aria-label="Semilla al azar" onPress={() => sw({ seed: String(Math.floor(Math.random() * 9e17) - 4.5e17) })}>
                  <IconDice5 className="size-4" />
                </Button>
              </div>
            </Row>
            <Row label="Tipo de mundo" hint={w.type === "void" ? "Sin un solo bloque, estructuras, Nether ni End. Quien entre en supervivencia cae al vacío hasta que haya dónde pararse." : undefined}>
              <Select aria-label="Tipo de mundo" value={w.type} onChange={(x) => sw({ type: String(x) as WorldType })} className="w-48">
                <Select.Trigger>
                  <Select.Value />
                  <Select.Indicator />
                </Select.Trigger>
                <Select.Popover>
                  <ListBox>
                    {TYPES.map(([id, l]) => (
                      <ListBox.Item key={id} id={id} textValue={l}>
                        {l}
                        <ListBox.ItemIndicator />
                      </ListBox.Item>
                    ))}
                  </ListBox>
                </Select.Popover>
              </Select>
            </Row>
            <Row label="Modo de juego">
              <Seg
                id="gm"
                value={w.gm}
                onChange={(gm) => sw({ gm })}
                options={[
                  ["survival", "Supervivencia"],
                  ["creative", "Creativo"],
                  ["adventure", "Aventura"],
                ]}
              />
            </Row>
            <Row label="Dificultad">
              <Seg
                id="diff"
                value={w.diff}
                onChange={(diff) => sw({ diff })}
                options={[
                  ["peaceful", "Pacífica"],
                  ["easy", "Fácil"],
                  ["normal", "Normal"],
                  ["hard", "Difícil"],
                ]}
              />
            </Row>
            <Row label="Extremo" hint="Al morir, el jugador pasa a modo espectador.">
              <Toggle on={w.hardcore} onChange={(hardcore) => sw({ hardcore })} label="Extremo" />
            </Row>
          </motion.div>
        ) : (
          <motion.div key="import" initial={{ opacity: 0, y: 6 }} animate={{ opacity: 1, y: 0 }} exit={{ opacity: 0, y: -6 }} transition={{ duration: 0.18, ease: EASE }}>
            {w.file ? (
              <div className="rounded-lg border border-line bg-surface">
                <div className="flex items-center gap-3.5 px-4 py-3.5">
                  <span className="grid size-9 place-items-center rounded-md bg-[#161616]">
                    <IconFileZip className="size-4 text-muted" />
                  </span>
                  <span className="min-w-0 flex-1">
                    <span className="block truncate font-mono text-[13px]">{w.file.name}</span>
                    <span className="block text-xs text-subtle">{humanBytes(w.file.size)} · se descomprime al crear el servidor</span>
                  </span>
                  <Button isIconOnly variant="ghost" size="sm" aria-label="Quitar" onPress={() => sw({ file: null })}>
                    <IconX className="size-4" />
                  </Button>
                </div>
                <p className="border-t border-line px-4 py-3 text-xs text-subtle">Un mundo de una versión anterior se actualiza en el primer arranque. Uno de una versión más nueva que {createServerV(c)} no se puede abrir.</p>
              </div>
            ) : (
              <DropZone
                accept=".zip"
                onFile={(f) => (!up.state || "error" in up.state ? up.start(f) : undefined)}
                className="relative flex h-36 w-full flex-col items-center justify-center gap-2 overflow-hidden rounded-lg border border-dashed border-[#2f2f2f] text-[13px] text-muted transition-colors hover:border-[#444] hover:text-foreground"
              >
                {up.state ? (
                  <UploadProgress state={up.state} onCancel={up.cancel} onClear={up.clear} />
                ) : (
                  <>
                    <IconUpload className="size-5" />
                    Arrastra un .zip con la carpeta del mundo
                    <span className="text-xs text-subtle">o haz clic para elegirlo · hasta 8 GB</span>
                  </>
                )}
              </DropZone>
            )}
          </motion.div>
        )}
      </AnimatePresence>
    </>
  );
}

/* ======================= Java (crear) ======================= */

/** Java con el que va a correr: el elegido si alcanza para la versión, si no el recomendado. */
export const runJava = (c: CreateState, recommended: number) => (c.java >= recommended ? c.java : recommended);

/** Aviso cuando el Java no es el que pide la versión: los plugins de esa época pueden esperar otro. */
export function PluginJavaNote({ serverV, java, recommended }: { serverV: string; java: number; recommended: number }) {
  if (java === recommended) return null;
  return (
    <p className="mt-3 flex items-start gap-2 text-[13px] text-warning">
      <IconAlertTriangle className="mt-0.5 size-4 shrink-0" />
      <span>
        Algunos plugins hechos para {serverV || "esta versión"} pueden no funcionar con Java {java}. Si uno falla al cargar, búscale una versión más nueva o vuelve a Java {recommended}.
      </span>
    </p>
  );
}

export function JavaStep({ c, set, serverV, recommended }: { c: CreateState; set: (p: Partial<CreateState>) => void; serverV: string; recommended: number }) {
  useMachine();
  const cur = runJava(c, recommended);
  const opts = JAVA_CHOICES.filter((j) => j !== 16 || recommended === 16);
  return (
    <>
      <StepHead title="Java" sub={`Minecraft ${serverV} pide Java ${recommended}. La versión de Java puede cambiar según las versiones del juego que quieras dejar entrar.`} />
      <div className="flex flex-col gap-2" role="radiogroup" aria-label="Versión de Java">
        {opts.map((j) => {
          const low = j < recommended;
          return (
            <Choice
              key={j}
              on={cur === j}
              disabled={low}
              onSelect={() => set({ java: j === recommended ? 0 : j })}
              title={`Java ${j}`}
              note={j === recommended ? "Recomendada" : undefined}
              desc={low ? `Minecraft ${serverV} necesita Java ${recommended} o más nuevo` : javaInstalled(j) ? "Ya instalado" : "Se descarga al crear el servidor (Eclipse Temurin)"}
            />
          );
        })}
      </div>
      <PluginJavaNote serverV={serverV} java={cur} recommended={recommended} />
    </>
  );
}

/* ======================= Compatibilidad (ambos caminos) ======================= */

export function CompatStep({
  software,
  serverV,
  via,
  setVia,
  installed,
  java,
  recommended,
  onJava,
}: {
  software: string;
  serverV: string;
  via: Via;
  setVia: (v: Via) => void;
  installed?: string;
  /** Solo al crear: el Java elegido, el recomendado y cómo cambiarlo. */
  java?: number;
  recommended?: number;
  onJava?: (j: number) => void;
}) {
  const machine = useMachine();
  const families = machine?.families ?? [];
  const { plan, loading, error, java8, note } = useViaPlan(software, serverV, via.lo, via.hi, via.on, java ?? 0);
  return (
    <>
      <StepHead title="Otras versiones" sub={`El servidor es ${serverV}. Elige qué versiones de Minecraft más viejas o más nuevas también pueden entrar.`} />
      <div className="rounded-lg border border-line bg-surface px-5 py-4">
        <div className="flex items-center justify-between gap-6">
          <p className="text-[13px] font-medium">Permitir otras versiones</p>
          <Toggle on={via.on} onChange={(on) => setVia({ ...via, on })} label="Permitir otras versiones" />
        </div>
        <div className="mt-4">
          <ClientRange serverV={serverV} families={families} via={via} setVia={setVia} />
        </div>
      </div>
      <ViaSummary serverV={serverV} via={via} plan={plan} loading={loading} error={error} installed={installed} java8={java8} onJava={onJava} note={note} />
      {java && recommended ? <PluginJavaNote serverV={serverV} java={java} recommended={recommended} /> : null}
    </>
  );
}

/* ======================= Conectar: Carpeta ======================= */

const ago = (ms: number) => {
  const d = (Date.now() - ms) / 1000;
  if (d < 3600) return `hace ${Math.max(1, Math.round(d / 60))} min`;
  if (d < 86400) return `hace ${Math.round(d / 3600)} h`;
  if (d < 86400 * 60) return `hace ${Math.round(d / 86400)} días`;
  return new Date(ms).toLocaleDateString("es", { day: "numeric", month: "short", year: "numeric" });
};
const parentOf = (p: string) => (p === "/" ? "/" : p.replace(/\/[^/]+\/?$/, "") || "/");

export function FolderStep({ k, set, cwd, setCwd }: { k: ConnectState; set: (p: Partial<ConnectState>) => void; cwd: string; setCwd: (p: string) => void }) {
  const { list, error, loading, retry } = useBrowse(cwd);
  const [typed, setTyped] = useState(cwd);
  useEffect(() => setTyped(cwd), [cwd]);
  const managed = (path: string) => getServers().filter(onTarget).find((s) => s.dir === path);
  const crumbs = cwd.split("/").filter(Boolean);
  const pick = (path: string) => set({ dir: path, fixes: [], ram: null, name: cap(path.split("/").pop() ?? "") });

  return (
    <>
      <StepHead title="Carpeta del servidor" sub="La que tiene el .jar y server.properties, o velocity.toml o config.yml si es un proxy." />
      <div className="overflow-hidden rounded-lg border border-line bg-surface">
        <div className="flex h-10 items-center gap-1 border-b border-line px-3 font-mono text-xs text-subtle">
          <button type="button" disabled={cwd === "/"} onClick={() => setCwd(parentOf(cwd))} aria-label="Subir un nivel" className="mr-1 grid size-6 place-items-center rounded-md hover:bg-[#1a1a1a] hover:text-foreground disabled:opacity-30">
            <IconArrowUp className="size-3.5" />
          </button>
          <button type="button" onClick={() => setCwd("/")} className="rounded px-1 hover:text-foreground">
            /
          </button>
          {crumbs.map((c, i) => (
            <span key={i} className="flex items-center gap-1">
              {i > 0 && <span>/</span>}
              <button type="button" onClick={() => setCwd("/" + crumbs.slice(0, i + 1).join("/"))} className={`rounded px-1 hover:text-foreground ${i === crumbs.length - 1 ? "text-muted" : ""}`}>
                {c}
              </button>
            </span>
          ))}
        </div>
        <div role="radiogroup" className="max-h-[380px] min-h-[120px] overflow-y-auto">
          {loading ? (
            <p className="flex items-center gap-2 px-4 py-5 text-[13px] text-subtle">
              <Spinner size="sm" className="size-3.5" /> Leyendo {cwd}…
            </p>
          ) : error ? (
            <div className="flex items-center justify-between gap-4 px-4 py-4 text-[13px]">
              <span className="text-danger">{error}</span>
              <Button size="sm" variant="secondary" onPress={retry}>
                Reintentar
              </Button>
            </div>
          ) : list && list.length === 0 ? (
            <p className="px-4 py-5 text-[13px] text-subtle">No hay carpetas aquí.</p>
          ) : (
            list?.map((d) => {
              const on = k.dir === d.path;
              const m = managed(d.path);
              const isServer = !!d.server;
              return (
                <div
                  key={d.path}
                  className={`grid w-full grid-cols-[20px_minmax(0,1fr)_minmax(0,1fr)_110px_28px] items-center gap-4 border-b border-line px-4 text-[13px] transition-colors last:border-b-0 ${on ? "bg-[#0d1520]" : m ? "" : "hover:bg-[#141414]"}`}
                >
                  <IconFolder className={`size-4 ${m ? "text-[#444]" : isServer ? "text-accent-text" : "text-subtle"}`} />
                  <button
                    type="button"
                    role={isServer ? "radio" : undefined}
                    aria-checked={isServer ? on : undefined}
                    disabled={!!m}
                    onClick={() => (isServer ? pick(d.path) : setCwd(d.path))}
                    onDoubleClick={() => setCwd(d.path)}
                    className="col-span-2 grid grid-cols-subgrid items-center py-3 text-left disabled:cursor-not-allowed"
                  >
                    <span className={`truncate font-medium ${m ? "text-subtle" : ""}`}>{d.name}</span>
                    <span className={`truncate text-xs ${isServer && !m ? "text-muted" : "text-subtle"}`}>
                      {m ? `Ya está en el panel como ${m.name}` : d.server ? `${SW_NAME[d.server.software] ?? (d.server.software ? cap(d.server.software) : d.server.kind === "proxy" ? "Proxy" : "Servidor")} ${d.server.version ?? ""}` : ""}
                    </span>
                  </button>
                  <span className="text-right text-xs text-subtle">{d.modified ? ago(d.modified) : ""}</span>
                  <button type="button" aria-label={`Abrir ${d.name}`} onClick={() => setCwd(d.path)} className="grid size-7 place-items-center rounded-md text-subtle hover:bg-[#1a1a1a] hover:text-foreground">
                    <IconChevronRight className="size-4" />
                  </button>
                </div>
              );
            })
          )}
        </div>
      </div>
      <form
        className="mt-3 flex items-center gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          const p = typed.trim().replace(/\/+$/, "") || "/";
          if (p.startsWith("/")) pick(p);
        }}
      >
        <TextField aria-label="Ruta" value={typed} onChange={setTyped} className="flex-1">
          <Input placeholder="/ruta/al/servidor" className="font-mono text-[13px]" />
        </TextField>
        <Button type="submit" variant="secondary" isDisabled={!typed.trim().startsWith("/")}>
          Usar esta ruta
        </Button>
      </form>
      {k.dir && (
        <p className="mt-3 text-xs text-subtle">
          Elegida: <span className="font-mono text-muted">{k.dir}</span>
        </p>
      )}
    </>
  );
}

/* ======================= Conectar: Detección ======================= */

/** Hallazgo con los arreglos marcados ya aplicados. */
function withFix(f: Finding, k: ConnectState): Finding {
  if (f.fix === "eula" && k.fixes.includes("eula")) return { ...f, value: "Se acepta al conectar", state: "ok", detail: undefined };
  if (f.fix === "port" && k.fixes.includes("port")) return { ...f, value: `Puerto ${k.port}`, state: "ok", detail: "Se cambia en la configuración al conectar" };
  return f;
}
export const findingsOf = (d: Inspection, k: ConnectState) => d.findings.map((f) => withFix(f, k));

/** Lo que impide conectar con lo elegido hasta ahora. */
export function connectBlockers(d: Inspection | null, k: ConnectState) {
  if (!d) return ["Sin leer"];
  const out: string[] = [];
  if (!d.usable) out.push(d.problem ?? "Esta carpeta no se puede conectar.");
  if (d.managed) out.push(`Ya está en el panel como ${d.managed}.`);
  const observe = k.control === "observe" && !!d.running;
  if (!observe) for (const f of findingsOf(d, k)) if (f.state === "error") out.push(`${f.label}: ${f.value}`);
  if (!observe && d.portBusy && !k.fixes.includes("port")) out.push(`El puerto ${d.port} lo usa ${d.portBusy}.`);
  return out;
}

export function DetectStep({ k, set, inspection }: { k: ConnectState; set: (p: Partial<ConnectState>) => void; inspection: ReturnType<typeof useInspect> }) {
  const { data: d, error, loading, retry } = inspection;
  useEffect(() => {
    if (d) rememberInspection(d);
  }, [d]);

  if (loading)
    return (
      <>
        <StepHead title="Leyendo la carpeta…" sub={<span className="font-mono text-xs">{k.dir}</span>} />
        <p className="flex items-center gap-2 text-[13px] text-subtle">
          <Spinner size="sm" className="size-3.5" /> Buscando el jar, la configuración, los mundos y si está encendido
        </p>
      </>
    );
  if (error || !d)
    return (
      <>
        <StepHead title="Detección" sub={<span className="font-mono text-xs">{k.dir}</span>} />
        <div className="flex items-center justify-between gap-4 rounded-lg border border-line bg-surface px-4 py-3.5 text-[13px]">
          <span className="text-danger">{error ?? "No se pudo leer la carpeta."}</span>
          <Button size="sm" variant="secondary" onPress={retry}>
            Reintentar
          </Button>
        </div>
      </>
    );

  const findings = findingsOf(d, k);
  const blockers = connectBlockers(d, k);
  const warns = findings.filter((f) => f.state === "warn").length;
  const title = d.kind ? `${SW_NAME[d.software] ?? (d.software ? cap(d.software) : "Servidor")} ${d.version}`.trim() : "Sin servidor";

  return (
    <>
      <StepHead title={title} sub={<span className="font-mono text-xs">{d.dir}</span>} />
      {d.problem ? (
        <p className="rounded-lg border border-line bg-surface px-4 py-3.5 text-[13px] text-danger">{d.problem}</p>
      ) : (
        <div className="overflow-hidden rounded-lg border border-line bg-surface">
          {findings.map((f, i) => (
            <motion.div
              key={f.k}
              initial={{ opacity: 0, y: 4 }}
              animate={{ opacity: 1, y: 0 }}
              transition={{ delay: i * 0.05, duration: 0.2, ease: EASE }}
              className="grid grid-cols-[18px_150px_minmax(0,1fr)_auto] items-center gap-4 border-b border-line px-4 py-3 last:border-b-0"
            >
              <span className="grid place-items-center">
                <StateIcon state={f.state} />
              </span>
              <span className="text-[13px] text-muted">{f.label}</span>
              <span className="min-w-0">
                <span className="block truncate text-[13px]">{f.value}</span>
                {f.detail && <span className={`block truncate text-xs ${f.state === "warn" ? "text-warning" : f.state === "error" ? "text-danger" : "text-subtle"}`}>{f.detail}</span>}
              </span>
              <span>
                {f.fix === "eula" && (f.state === "error" || k.fixes.includes("eula")) && (
                  <Button size="sm" variant="secondary" onPress={() => set({ fixes: k.fixes.includes("eula") ? k.fixes.filter((x) => x !== "eula") : [...k.fixes, "eula"] })}>
                    {k.fixes.includes("eula") ? "Deshacer" : "Aceptar EULA"}
                  </Button>
                )}
                {f.fix === "port" &&
                  (k.fixes.includes("port") ? (
                    <Button size="sm" variant="secondary" onPress={() => set({ fixes: k.fixes.filter((x) => x !== "port") })}>
                      Deshacer
                    </Button>
                  ) : (
                    <Button size="sm" variant="secondary" onPress={() => set({ fixes: [...k.fixes, "port"], port: d.freePort })}>
                      Usar {d.freePort}
                    </Button>
                  ))}
              </span>
            </motion.div>
          ))}
        </div>
      )}
      {k.fixes.includes("eula") && (
        <p className="mt-3 text-xs text-subtle">
          Al aceptar, confirmas el{" "}
          <a href="https://aka.ms/MinecraftEULA" target="_blank" rel="noreferrer" className="underline decoration-[#444] underline-offset-2 hover:text-foreground">
            EULA de Minecraft
          </a>
          .
        </p>
      )}
      {d.move && !d.problem && (
        <p className="mt-3 text-xs leading-relaxed text-subtle">
          Al conectarlo, la carpeta pasa a <span className="font-mono text-muted">{d.move.replace(/[^/]+$/, "")}{slug(k.name) || d.move.split("/").pop()}</span> y en <span className="font-mono text-muted">{d.dir}</span> queda un enlace que apunta ahí, para que tus scripts sigan funcionando.
        </p>
      )}
      <p className={`mt-3 text-xs ${blockers.length ? "text-danger" : "text-subtle"}`}>
        {blockers.length ? `${blockers.length} ${blockers.length === 1 ? "problema impide" : "problemas impiden"} conectar.` : warns ? `${warns} ${warns === 1 ? "aviso" : "avisos"}; se puede conectar igual.` : "Todo listo."}
      </p>
    </>
  );
}

/* ======================= Conectar: Control ======================= */

const since = (ms: number) => {
  const m = Math.max(1, Math.round((Date.now() - ms) / 60000));
  if (m < 60) return `${m} min`;
  if (m < 60 * 48) return `${Math.round(m / 60)} h`;
  return `${Math.round(m / 1440)} días`;
};

/** Memoria con la que arranca al conectarlo, en GB. */
export function connectRam(d: Inspection | null, k: ConnectState) {
  if (k.ram !== null) return k.ram;
  const mb = d?.start?.ramMB || d?.running?.ramMB || 0;
  return mb ? Math.max(1, Math.round(mb / 1024)) : Math.max(1, Math.min(4, freeRam()));
}

export function ControlStep({ k, set, d }: { k: ConnectState; set: (p: Partial<ConnectState>) => void; d: Inspection }) {
  const machine = useMachine();
  const r = d.running;
  const observe = !!r && k.control === "observe";
  const needHelper = !observe && (!!r || !!d.move) && !machine?.helper;
  const nameErr = nameProblem(k.name);
  const ram = connectRam(d, k);
  const room = freeRam();
  const how = r?.unit ? `su servicio ${r.unit} se desactiva` : r?.session ? `se cierra su sesión de ${r.session}` : "se detiene el proceso";
  return (
    <>
      <StepHead
        title={r ? "Ya está encendido" : "En el panel"}
        sub={r ? `Corre fuera de UltraConsole desde hace ${since(r.since)} (PID ${r.pid}, usuario ${r.user}).` : "No está corriendo. UltraConsole lo enciende al terminar."}
      />
      {r && (
        <div role="radiogroup" className="mb-5 flex flex-col gap-2">
          <Choice
            on={k.control === "manage"}
            onSelect={() => set({ control: "manage" })}
            title="Que UltraConsole lo administre"
            note="Recomendado"
            desc={`Se detiene una vez (${how}) y vuelve a encender desde el panel. ${d.kind === "proxy" ? "Los jugadores de toda la red se desconectan unos segundos." : "Los jugadores conectados ven un reinicio de unos 30 s."}`}
          />
          <Choice on={k.control === "observe"} onSelect={() => set({ control: "observe" })} title="Solo observar" desc="Sigue corriendo como ahora. El panel muestra si está en línea y quién juega, pero no lo enciende ni lo apaga." />
        </div>
      )}
      {needHelper && (
        <p className="mb-5 flex gap-2 rounded-lg border border-[#f2b72c]/30 bg-[#f2b72c]/[0.06] px-4 py-3 text-[13px] text-muted">
          <IconAlertTriangle className="mt-0.5 size-4 shrink-0 text-warning" />
          <span>
            Para {r ? "detenerlo" : "moverlo"} hace falta el ayudante del sistema, que no está instalado. Ejecuta <span className="font-mono text-foreground">sudo ultraconsole update</span> en la máquina y vuelve a intentarlo.
          </span>
        </p>
      )}
      <div className="rounded-lg border border-line bg-surface px-5">
        <Row label="Nombre en el panel" hint={nameErr ? <span className="text-danger">{nameErr}</span> : undefined}>
          <TextField aria-label="Nombre" value={k.name} onChange={(name) => set({ name })} isInvalid={!!nameErr} className="w-60">
            <Input />
          </TextField>
        </Row>
        {!observe && (
          <Row
            label="Memoria"
            hint={
              ram > room ? (
                <span className="text-danger">{room ? `Solo quedan ${fmtGB(room)} GB sin asignar.` : "No queda memoria sin asignar."}</span>
              ) : k.ram === null && (d.start?.ramMB || d.running?.ramMB) ? (
                d.start?.ramMB ? `La de ${d.start.file}` : "La que usa ahora"
              ) : (
                `Quedan ${fmtGB(room - ram)} GB después`
              )
            }
          >
            <RamInput value={ram} max={Math.max(1, room)} disabled={room < 1} onChange={(ram) => set({ ram })} />
          </Row>
        )}
      </div>
      {!observe && (
        <div className="mt-5 flex flex-col gap-3">
          <Check on={k.backup} onChange={(backup) => set({ backup })}>
            Hacer un respaldo antes de conectar <span className="text-subtle">· {humanBytes(d.size)}</span>
          </Check>
          {r && d.rcon && (
            <Check on={k.warn} onChange={(warn) => set({ warn })}>
              Avisar en el chat 1 minuto antes del reinicio
            </Check>
          )}
        </div>
      )}
    </>
  );
}

/* ======================= Resumen ======================= */

export function Summary({ rows, onEdit }: { rows: { label: string; value: React.ReactNode; step?: number }[]; onEdit: (i: number) => void }) {
  return (
    <div className="overflow-hidden rounded-lg border border-line bg-surface">
      {rows.map((r, i) => (
        <motion.div
          key={r.label}
          initial={{ opacity: 0, y: 4 }}
          animate={{ opacity: 1, y: 0 }}
          transition={{ delay: i * 0.03, duration: 0.2, ease: EASE }}
          className="grid grid-cols-[170px_minmax(0,1fr)_60px] items-center gap-4 border-b border-line px-4 py-3 text-[13px] last:border-b-0"
        >
          <span className="text-subtle">{r.label}</span>
          <span className="min-w-0">{r.value}</span>
          <span className="text-right">
            {r.step !== undefined && (
              <button type="button" onClick={() => onEdit(r.step!)} className="text-xs text-subtle transition-colors hover:text-foreground">
                Editar
              </button>
            )}
          </span>
        </motion.div>
      ))}
    </div>
  );
}

export { cmpVersion, family };
