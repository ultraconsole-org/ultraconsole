import {
  AlertDialog,
  Button,
  Chip,
  Description,
  Dropdown,
  Header,
  Input,
  Label,
  ListBox,
  Meter,
  NumberField,
  SearchField,
  Select,
  Separator,
  Skeleton,
  Slider,
  Spinner,
  Switch,
  Table,
  TextField,
  ToggleButton,
  ToggleButtonGroup,
  Tooltip,
  toast,
  type Key,
} from "@heroui/react";
import {
  IconAlertTriangle,
  IconArchive,
  IconArrowUpCircle,
  IconBan,
  IconCopy,
  IconDots,
  IconDownload,
  IconFolder,
  IconPlayerPlay,
  IconPlayerStop,
  IconPuzzle,
  IconRefresh,
  IconSettings,
  IconTrash,
  IconUserMinus,
  IconUserShield,
  IconWorld,
} from "@tabler/icons-react";
import { AnimatePresence, motion } from "motion/react";
import { useEffect, useMemo, useRef, useState } from "react";
import { AnimatedNumber, Card, EASE, KeyHint, PixelAvatar, Section } from "./ui";

/* ------------------------------------------------------------------ */
/* Servidor de prueba: el flujo completo de estados con transiciones   */
/* ------------------------------------------------------------------ */

type ServerState = "online" | "stopping" | "offline" | "starting" | "restarting";
type Level = "info" | "warn" | "error" | "ok";
type Line = { id: number; t: string; level: Level; msg: string };

const STATE: Record<ServerState, { label: string; color: string; busy?: boolean }> = {
  online: { label: "En línea", color: "var(--success)" },
  stopping: { label: "Deteniendo", color: "var(--warning)", busy: true },
  offline: { label: "Detenido", color: "#7d7c76" },
  starting: { label: "Iniciando", color: "var(--accent)", busy: true },
  restarting: { label: "Reiniciando", color: "var(--accent)", busy: true },
};

const now = () => new Date().toLocaleTimeString("es-MX", { hour12: false });
let lineId = 0;
const SEED: Line[] = [
  ["info", 'Done (4.21s)! For help, type "help"'],
  ["info", "Alex_Rivera joined the game"],
  ["warn", "Can't keep up! Running 1240ms behind"],
  ["error", "Could not load 'plugins/EssentialsX.jar'"],
  ["ok", "Respaldo de world completado (1.8 GB)"],
  ["info", "Kiki has made the advancement [Diamonds!]"],
].map(([level, msg], i) => ({ id: lineId++, t: `14:0${i}:1${i}`, level: level as Level, msg }));

const LEVEL_STYLE: Record<Level, string> = {
  info: "text-accent-text",
  warn: "text-warning",
  error: "text-danger",
  ok: "text-success",
};

function StatusPill({ state }: { state: ServerState }) {
  const s = STATE[state];
  return (
    <motion.span
      layout
      className="inline-flex h-7 items-center gap-2 overflow-hidden rounded-full border border-line-strong bg-[#0f0f0f] pr-3 pl-2.5 text-[13px]"
      transition={{ duration: 0.3, ease: EASE }}
    >
      <span className="relative grid size-2.5 place-items-center">
        {s.busy ? (
          <motion.span
            className="size-2.5 rounded-full border-[1.5px] border-t-transparent"
            style={{ borderColor: s.color, borderTopColor: "transparent" }}
            animate={{ rotate: 360 }}
            transition={{ repeat: Infinity, duration: 0.8, ease: "linear" }}
          />
        ) : (
          <motion.span
            className="size-2 rounded-full"
            animate={{ backgroundColor: s.color, boxShadow: `0 0 0 3px color-mix(in srgb, ${s.color} 22%, transparent)` }}
            transition={{ duration: 0.3 }}
          />
        )}
      </span>
      <AnimatePresence mode="popLayout" initial={false}>
        <motion.span
          key={state}
          initial={{ y: 10, opacity: 0, filter: "blur(2px)" }}
          animate={{ y: 0, opacity: 1, filter: "blur(0px)" }}
          exit={{ y: -10, opacity: 0, filter: "blur(2px)" }}
          transition={{ duration: 0.25, ease: EASE }}
        >
          {s.label}
          {s.busy && "…"}
        </motion.span>
      </AnimatePresence>
    </motion.span>
  );
}

const ONLINE_NAMES = ["Alex_Rivera", "Tavo_mx", "blockqueen", "Kiki", "Nacho_07", "mineroLoco", "Luna_pixel", "Sofi_craft", "elPepe", "Dani_77", "zorro_gris", "Mau", "Vale_mc", "Toño", "Ari", "Beto_rd", "Caro", "Juanma", "Pixel_Ana", "Rober"];

function SidePanel({ players, online }: { players: number; online: boolean }) {
  const names = ONLINE_NAMES.slice(0, players);
  return (
    <div className="flex flex-col overflow-hidden rounded-lg border border-line bg-[#0c0c0c] lg:h-0 lg:min-h-full">
      <div className="grid grid-cols-2 border-b border-line">
        {[
          ["TPS", online ? "19.8" : "–"],
          ["MSPT", online ? "31.4" : "–"],
        ].map(([k, v], i) => (
          <div key={k} className={`px-4 py-3 ${i ? "border-l border-line" : ""}`}>
            <p className="text-xs text-subtle">{k}</p>
            <p className="num mt-0.5 text-lg font-semibold">{v}</p>
          </div>
        ))}
      </div>
      <div className="flex items-center justify-between px-4 pt-3 pb-1">
        <span className="text-[13px] font-medium">En línea</span>
        <span className="num text-xs text-subtle">
          <AnimatedNumber value={players} /> / 20
        </span>
      </div>
      <ul className="flex-1 overflow-y-auto px-2 pb-2">
        <AnimatePresence initial={false}>
          {names.map((n) => (
            <motion.li
              key={n}
              layout="position"
              initial={{ opacity: 0, x: 8 }}
              animate={{ opacity: 1, x: 0 }}
              exit={{ opacity: 0, x: -8 }}
              transition={{ duration: 0.22, ease: EASE }}
              className="flex h-9 items-center gap-2.5 rounded-md px-2 text-[13px] hover:bg-[#161616]"
            >
              <PixelAvatar seed={n} size={22} />
              <span className="truncate">{n}</span>
            </motion.li>
          ))}
        </AnimatePresence>
        {names.length === 0 && <li className="px-2 py-6 text-center text-[13px] text-subtle">Nadie conectado</li>}
      </ul>
    </div>
  );
}

function ServerWorkflow() {
  const [state, setState] = useState<ServerState>("online");
  const [lines, setLines] = useState<Line[]>(SEED);
  const [filter, setFilter] = useState<Set<Key>>(new Set(["all"]));
  const [confirmStop, setConfirmStop] = useState(false);
  const [players, setPlayers] = useState(12);
  const logRef = useRef<HTMLDivElement>(null);

  const push = (level: Level, msg: string) =>
    setLines((l) => [...l.slice(-40), { id: lineId++, t: now(), level, msg }]);

  useEffect(() => {
    logRef.current?.scrollTo({ top: logRef.current.scrollHeight, behavior: "smooth" });
  }, [lines]);

  // Mientras está en línea, el servidor "vive": entran y salen jugadores.
  useEffect(() => {
    if (state !== "online") return;
    const names = ["Tavo_mx", "blockqueen", "Nacho_07", "mineroLoco", "Luna_pixel"];
    const id = setInterval(() => {
      const n = names[Math.floor(Math.random() * names.length)];
      const join = Math.random() > 0.45;
      setPlayers((p) => Math.max(1, Math.min(20, p + (join ? 1 : -1))));
      push("info", `${n} ${join ? "joined" : "left"} the game`);
    }, 3200);
    return () => clearInterval(id);
  }, [state]);

  const run = (steps: [number, () => void][]) => {
    let acc = 0;
    for (const [ms, fn] of steps) {
      acc += ms;
      setTimeout(fn, acc);
    }
  };

  const stop = () => {
    setState("stopping");
    push("info", "Stopping the server");
    run([
      [600, () => push("info", "Saving players")],
      [500, () => push("info", "Saving worlds")],
      [700, () => {
        setState("offline");
        setPlayers(0);
        push("ok", "Servidor detenido");
        toast("Servidor detenido", { description: "Survival se apagó sin errores." });
      }],
    ]);
  };

  const start = () => {
    setState("starting");
    push("info", "Starting minecraft server version 1.21.4");
    run([
      [700, () => push("info", 'Preparing level "world"')],
      [800, () => push("warn", "Plugin LuckPerms tiene 2 versiones nuevas")],
      [800, () => {
        setState("online");
        setPlayers(1);
        push("ok", 'Done (3.98s)! For help, type "help"');
        toast.success("Servidor en línea", { description: "Listo para recibir jugadores." });
      }],
    ]);
  };

  const restart = () => {
    setState("restarting");
    push("info", "Reiniciando por solicitud del panel");
    run([
      [900, () => push("info", "Saving worlds")],
      [1000, () => push("info", 'Preparing level "world"')],
      [900, () => {
        setState("online");
        push("ok", 'Done (4.02s)! For help, type "help"');
        toast.success("Reinicio completo", { description: "Tardó 2.8 s." });
      }],
    ]);
  };

  const sel = [...filter][0] as string;
  const visible = lines.filter((l) => sel === "all" || (sel === "warn" ? l.level === "warn" : l.level === "error"));
  const busy = !!STATE[state].busy;

  return (
    <Card>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-3">
        <div className="flex items-center gap-3">
          <span className="text-xl font-semibold tracking-tight">Survival</span>
          <StatusPill state={state} />
        </div>
        <div className="flex items-center gap-3 text-[13px] text-muted">
          <span className="font-mono text-foreground">play.ultraconsole.net</span>
          <span className="h-3.5 w-px bg-line-strong" />
          <span>Paper 1.21.4</span>
          <span className="h-3.5 w-px bg-line-strong" />
          <span>
            <AnimatedNumber value={players} /> / 20 jugadores
          </span>
        </div>
        <div className="ml-auto flex items-center gap-2">
          <AnimatePresence mode="popLayout" initial={false}>
            {state === "offline" || state === "starting" ? (
              <motion.div key="start" initial={{ opacity: 0, scale: 0.96 }} animate={{ opacity: 1, scale: 1 }} exit={{ opacity: 0, scale: 0.96 }} transition={{ duration: 0.2, ease: EASE }}>
                <Button size="sm" variant="primary" isPending={state === "starting"} onPress={start}>
                  {({ isPending }) => (
                    <>
                      {isPending ? <Spinner color="current" size="sm" /> : <IconPlayerPlay />}
                      {isPending ? "Iniciando" : "Iniciar"}
                    </>
                  )}
                </Button>
              </motion.div>
            ) : (
              <motion.div key="run" className="flex gap-2" initial={{ opacity: 0, scale: 0.96 }} animate={{ opacity: 1, scale: 1 }} exit={{ opacity: 0, scale: 0.96 }} transition={{ duration: 0.2, ease: EASE }}>
                <Button size="sm" variant="secondary" isDisabled={busy} onPress={() => setConfirmStop(true)}>
                  <IconPlayerStop />
                  Detener
                </Button>
                <Button size="sm" variant="primary" isPending={state === "restarting"} isDisabled={state === "stopping"} onPress={restart}>
                  {({ isPending }) => (
                    <>
                      {isPending ? <Spinner color="current" size="sm" /> : <IconRefresh />}
                      {isPending ? "Reiniciando" : "Reiniciar"}
                    </>
                  )}
                </Button>
              </motion.div>
            )}
          </AnimatePresence>
        </div>
      </div>

      <div className="mt-5 grid gap-4 lg:grid-cols-[minmax(0,3fr)_minmax(0,1fr)]">
      <div className="flex flex-col overflow-hidden rounded-lg border border-line bg-[#0c0c0c]">
        <div className="flex items-center justify-between border-b border-line px-3 py-2">
          <span className="text-[13px] font-medium">Consola</span>
          <ToggleButtonGroup
            size="sm"
            selectionMode="single"
            disallowEmptySelection
            selectedKeys={filter}
            onSelectionChange={(k) => setFilter(new Set(k))}
            aria-label="Filtrar consola"
          >
            <ToggleButton id="all">Todo</ToggleButton>
            <ToggleButton id="warn">
              <ToggleButtonGroup.Separator />
              Avisos
            </ToggleButton>
            <ToggleButton id="error">
              <ToggleButtonGroup.Separator />
              Errores
            </ToggleButton>
          </ToggleButtonGroup>
        </div>
        <div ref={logRef} className="h-[460px] overflow-y-auto px-4 py-3 font-mono text-[13px] leading-[1.75]">
          <AnimatePresence initial={false}>
            {visible.map((l) => (
              <motion.div
                key={l.id}
                layout="position"
                initial={{ opacity: 0, x: -6 }}
                animate={{ opacity: 1, x: 0 }}
                exit={{ opacity: 0 }}
                transition={{ duration: 0.2, ease: EASE }}
                className="truncate"
              >
                <span className="text-[#55554f]">{l.t}</span>{" "}
                <span className={LEVEL_STYLE[l.level]}>{l.level.toUpperCase().padEnd(5, " ")}</span> {l.msg}
              </motion.div>
            ))}
          </AnimatePresence>
          {visible.length === 0 && <p className="py-6 text-center font-sans text-[13px] text-subtle">Sin líneas con este filtro.</p>}
        </div>
        <label className="mx-2 mb-2 flex h-9 items-center gap-2 rounded-md border border-line-strong bg-[#0f0f0f] px-3 font-mono text-[13px] transition-[border-color,box-shadow] duration-150 focus-within:border-accent focus-within:shadow-[0_0_0_3px_rgb(57_135_229/0.18)]">
          <span className="text-accent-text">&gt;</span>
          <input
            className="flex-1 bg-transparent text-foreground outline-none placeholder:text-[#6b6a66]"
            placeholder={state === "online" ? "Escribe un comando, por ejemplo: whitelist add Alex" : "El servidor no está en línea"}
            disabled={state !== "online"}
            onKeyDown={(e) => {
              const v = e.currentTarget.value.trim();
              if (e.key === "Enter" && v) {
                push("info", `> ${v}`);
                e.currentTarget.value = "";
              }
            }}
            aria-label="Comando de consola"
          />
          <KeyHint>Enter</KeyHint>
        </label>
      </div>
      <SidePanel players={state === "online" || state === "restarting" ? players : 0} online={state === "online"} />
      </div>

      <AlertDialog.Backdrop isOpen={confirmStop} onOpenChange={setConfirmStop}>
        <AlertDialog.Container>
          <AlertDialog.Dialog className="sm:max-w-[420px]">
            <AlertDialog.Header>
              <AlertDialog.Icon status="warning" />
              <AlertDialog.Heading>¿Detener Survival?</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body>
              <p className="text-sm text-muted">
                Hay <span className="num text-foreground">{players}</span> jugadores conectados. Se guardará el mundo y se les desconectará.
              </p>
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="secondary">
                Cancelar
              </Button>
              <Button slot="close" variant="danger" onPress={stop}>
                Detener servidor
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </Card>
  );
}

/* ------------------------------------------------------------------ */
/* Botones                                                             */
/* ------------------------------------------------------------------ */

export function ButtonsSection() {
  const [saving, setSaving] = useState(false);
  return (
    <Section id="botones" title="Botones">
      <ServerWorkflow />
      <div className="grid gap-4 md:grid-cols-2">
        <Card>
          <div className="flex flex-wrap items-center gap-2">
            <Button variant="primary">Guardar cambios</Button>
            <Button variant="secondary">Cancelar</Button>
            <Button variant="ghost">Ver detalles</Button>
            <Button variant="danger-soft">
              <IconTrash />
              Eliminar mundo
            </Button>
          </div>
          <div className="mt-4 flex flex-wrap items-center gap-2">
            <Button
              variant="primary"
              size="sm"
              isPending={saving}
              onPress={() => {
                setSaving(true);
                setTimeout(() => {
                  setSaving(false);
                  toast.success("Cambios guardados");
                }, 1400);
              }}
            >
              {({ isPending }) => (
                <>
                  {isPending && <Spinner color="current" size="sm" />}
                  {isPending ? "Guardando" : "Guardar con carga"}
                </>
              )}
            </Button>
            <Button variant="secondary" size="sm" isDisabled>
              Desactivado
            </Button>
          </div>
        </Card>
        <Card>
          <div className="flex flex-wrap items-center gap-2">
            {[
              [IconCopy, "Copiar dirección"],
              [IconFolder, "Abrir carpeta del servidor"],
              [IconArchive, "Crear respaldo"],
              [IconDownload, "Descargar registros"],
              [IconSettings, "Ajustes"],
            ].map(([Icon, label]) => {
              const I = Icon as typeof IconCopy;
              return (
                <Tooltip key={label as string} delay={300}>
                  <Button isIconOnly variant="secondary" aria-label={label as string}>
                    <I />
                  </Button>
                  <Tooltip.Content>
                    <p>{label as string}</p>
                  </Tooltip.Content>
                </Tooltip>
              );
            })}
          </div>
        </Card>
      </div>
    </Section>
  );
}

/* ------------------------------------------------------------------ */
/* Formularios                                                         */
/* ------------------------------------------------------------------ */

const DEFAULTS = { name: "Survival", motd: "Bienvenido a UltraCraft", max: 20, difficulty: "normal", ram: 6, pvp: true, whitelist: false };

export function FormsSection() {
  const [f, setF] = useState(DEFAULTS);
  const [base, setBase] = useState(DEFAULTS);
  const [saving, setSaving] = useState(false);
  const dirty = JSON.stringify(f) !== JSON.stringify(base);
  const set = <K extends keyof typeof f>(k: K, v: (typeof f)[K]) => setF((p) => ({ ...p, [k]: v }));

  return (
    <Section id="formularios" title="Formularios">
      <Card className="relative overflow-hidden">
        <div className="grid gap-x-6 gap-y-5 md:grid-cols-2">
          <TextField value={f.name} onChange={(v) => set("name", v)}>
            <Label>Nombre del servidor</Label>
            <Input />
            <Description>Solo se ve en el panel.</Description>
          </TextField>
          <TextField value={f.motd} onChange={(v) => set("motd", v)}>
            <Label>Mensaje del día (MOTD)</Label>
            <Input placeholder="Aparece en la lista de servidores" />
            <Description>Se muestra en la lista de servidores del juego.</Description>
          </TextField>
          <NumberField value={f.max} minValue={1} maxValue={200} onChange={(v) => set("max", v)}>
            <Label>Máximo de jugadores</Label>
            <NumberField.Group>
              <NumberField.DecrementButton />
              <NumberField.Input className="w-full" />
              <NumberField.IncrementButton />
            </NumberField.Group>
          </NumberField>
          <Select value={f.difficulty} onChange={(v) => set("difficulty", String(v))}>
            <Label>Dificultad</Label>
            <Select.Trigger>
              <Select.Value />
              <Select.Indicator />
            </Select.Trigger>
            <Select.Popover>
              <ListBox>
                {[
                  ["peaceful", "Pacífica"],
                  ["easy", "Fácil"],
                  ["normal", "Normal"],
                  ["hard", "Difícil"],
                ].map(([id, l]) => (
                  <ListBox.Item key={id} id={id} textValue={l}>
                    {l}
                    <ListBox.ItemIndicator />
                  </ListBox.Item>
                ))}
              </ListBox>
            </Select.Popover>
          </Select>
          <Slider value={f.ram} minValue={2} maxValue={16} step={1} onChange={(v) => set("ram", v as number)} className="md:col-span-2">
            <div className="flex items-center justify-between">
              <Label>Memoria asignada</Label>
              <span className="num text-sm text-foreground">{f.ram} GB</span>
            </div>
            <Slider.Track>
              <Slider.Fill />
              <Slider.Thumb />
            </Slider.Track>
          </Slider>
          <div className="flex flex-col gap-3 md:col-span-2 md:flex-row md:gap-8">
            <Switch isSelected={f.pvp} onChange={(v) => set("pvp", v)}>
              <Switch.Content>
                <Switch.Control>
                  <Switch.Thumb />
                </Switch.Control>
                Combate entre jugadores (PvP)
              </Switch.Content>
            </Switch>
            <Switch isSelected={f.whitelist} onChange={(v) => set("whitelist", v)}>
              <Switch.Content>
                <Switch.Control>
                  <Switch.Thumb />
                </Switch.Control>
                Solo jugadores en la lista blanca
              </Switch.Content>
            </Switch>
          </div>
        </div>

        <AnimatePresence>
          {dirty && (
            <motion.div
              initial={{ y: 16, opacity: 0 }}
              animate={{ y: 0, opacity: 1 }}
              exit={{ y: 16, opacity: 0 }}
              transition={{ duration: 0.28, ease: EASE }}
              className="mt-6 flex items-center gap-3 rounded-lg border border-line-strong bg-[#161616] py-2 pr-2 pl-4"
            >
              <span className="size-1.5 rounded-full bg-warning" />
              <span className="text-[13px] text-muted">Tienes cambios sin guardar</span>
              <div className="ml-auto flex gap-2">
                <Button size="sm" variant="ghost" onPress={() => setF(base)}>
                  Descartar
                </Button>
                <Button
                  size="sm"
                  variant="primary"
                  isPending={saving}
                  onPress={() => {
                    setSaving(true);
                    setTimeout(() => {
                      setSaving(false);
                      setBase(f);
                      toast.success("Ajustes guardados", { description: "Se aplican en el próximo reinicio." });
                    }, 1100);
                  }}
                >
                  {({ isPending }) => (
                    <>
                      {isPending && <Spinner color="current" size="sm" />}
                      Guardar
                    </>
                  )}
                </Button>
              </div>
            </motion.div>
          )}
        </AnimatePresence>
      </Card>
    </Section>
  );
}

/* ------------------------------------------------------------------ */
/* Menús                                                               */
/* ------------------------------------------------------------------ */

function ItemIcon({ children, danger }: { children: React.ReactNode; danger?: boolean }) {
  return <span className={`grid size-4 shrink-0 place-items-center [&_svg]:size-4 ${danger ? "text-danger" : "text-muted"}`}>{children}</span>;
}

export function MenusSection({ onOpenPalette }: { onOpenPalette: () => void }) {
  return (
    <Section id="menus" title="Menús">
      <div className="grid gap-4 md:grid-cols-2">
        <Card>
          <Dropdown>
            <Button variant="secondary">
              Acciones del servidor
              <IconDots />
            </Button>
            <Dropdown.Popover className="min-w-64">
              <Dropdown.Menu onAction={(k) => toast(`Acción: ${String(k)}`)}>
                <Dropdown.Section>
                  <Header>Servidor</Header>
                  <Dropdown.Item id="Reiniciar" textValue="Reiniciar">
                    <ItemIcon><IconRefresh /></ItemIcon>
                    <Label>Reiniciar</Label>
                    <span className="ms-auto font-mono text-[11px] text-subtle">Ctrl R</span>
                  </Dropdown.Item>
                  <Dropdown.Item id="Crear respaldo" textValue="Crear respaldo">
                    <ItemIcon><IconArchive /></ItemIcon>
                    <Label>Crear respaldo</Label>
                  </Dropdown.Item>
                  <Dropdown.Item id="Abrir carpeta" textValue="Abrir carpeta">
                    <ItemIcon><IconFolder /></ItemIcon>
                    <Label>Abrir carpeta</Label>
                  </Dropdown.Item>
                </Dropdown.Section>
                <Separator />
                <Dropdown.Section>
                  <Header>Peligro</Header>
                  <Dropdown.Item id="Forzar detención" textValue="Forzar detención" variant="danger">
                    <ItemIcon danger><IconPlayerStop /></ItemIcon>
                    <div className="flex flex-col">
                      <Label>Forzar detención</Label>
                      <Description>No guarda el mundo</Description>
                    </div>
                  </Dropdown.Item>
                </Dropdown.Section>
              </Dropdown.Menu>
            </Dropdown.Popover>
          </Dropdown>
        </Card>
        <Card>
          <button
            onClick={onOpenPalette}
            className="flex h-9 w-full items-center gap-2 rounded-md border border-line-strong bg-[#0f0f0f] px-3 text-left text-[13px] text-subtle transition-colors hover:border-[#3a3a3a] hover:text-muted"
          >
            Buscar jugadores, plugins o acciones
            <span className="ms-auto"><KeyHint>Ctrl K</KeyHint></span>
          </button>
        </Card>
      </div>
    </Section>
  );
}

/* ------------------------------------------------------------------ */
/* Tablas y listas                                                     */
/* ------------------------------------------------------------------ */

const PLAYERS = [
  { name: "Alex_Rivera", world: "Overworld", ping: 32, time: "2 h 14 min", role: "Admin" },
  { name: "Tavo_mx", world: "Nether", ping: 88, time: "48 min", role: "Miembro" },
  { name: "blockqueen", world: "Overworld", ping: 145, time: "3 min", role: "VIP" },
  { name: "Kiki", world: "The End", ping: 54, time: "1 h 02 min", role: "Miembro" },
  { name: "Nacho_07", world: "Overworld", ping: 260, time: "26 min", role: "Miembro" },
];
const pingColor = (p: number) => (p < 80 ? "text-success" : p < 180 ? "text-warning" : "text-danger");

export function TablesSection() {
  const [q, setQ] = useState("");
  const rows = useMemo(() => PLAYERS.filter((p) => p.name.toLowerCase().includes(q.toLowerCase())), [q]);
  return (
    <Section id="tablas" title="Tablas y listas">
      <Card>
        <div className="mb-4 flex items-center justify-between gap-3">
          <SearchField value={q} onChange={setQ} aria-label="Buscar jugador">
            <SearchField.Group>
              <SearchField.SearchIcon />
              <SearchField.Input className="w-[240px]" placeholder="Buscar jugador" />
              <SearchField.ClearButton />
            </SearchField.Group>
          </SearchField>
          <span className="num text-[13px] text-subtle">
            {rows.length} de {PLAYERS.length} en línea
          </span>
        </div>
        <Table>
          <Table.ScrollContainer>
            <Table.Content aria-label="Jugadores en línea" className="min-w-[640px]">
              <Table.Header>
                <Table.Column isRowHeader>Jugador</Table.Column>
                <Table.Column>Mundo</Table.Column>
                <Table.Column>Ping</Table.Column>
                <Table.Column>Conectado</Table.Column>
                <Table.Column>Rol</Table.Column>
                <Table.Column className="text-end">Acciones</Table.Column>
              </Table.Header>
              <Table.Body renderEmptyState={() => <p className="py-8 text-center text-[13px] text-subtle">Nadie coincide con “{q}”.</p>}>
                {rows.map((p) => (
                  <Table.Row key={p.name} id={p.name}>
                    <Table.Cell>
                      <div className="flex items-center gap-3">
                        <PixelAvatar seed={p.name} />
                        <span className="font-medium">{p.name}</span>
                      </div>
                    </Table.Cell>
                    <Table.Cell>
                      <span className="inline-flex items-center gap-1.5 text-muted">
                        <IconWorld className="size-3.5" />
                        {p.world}
                      </span>
                    </Table.Cell>
                    <Table.Cell>
                      <span className={`num ${pingColor(p.ping)}`}>{p.ping} ms</span>
                    </Table.Cell>
                    <Table.Cell>
                      <span className="num text-muted">{p.time}</span>
                    </Table.Cell>
                    <Table.Cell>
                      <Chip size="sm" color={p.role === "Admin" ? "accent" : p.role === "VIP" ? "warning" : "default"}>
                        {p.role}
                      </Chip>
                    </Table.Cell>
                    <Table.Cell className="text-end">
                      <Dropdown>
                        <Button isIconOnly size="sm" variant="ghost" aria-label={`Acciones para ${p.name}`}>
                          <IconDots />
                        </Button>
                        <Dropdown.Popover placement="bottom end">
                          <Dropdown.Menu onAction={(k) => toast(`${String(k)}: ${p.name}`)}>
                            <Dropdown.Item id="Hacer operador" textValue="Hacer operador">
                              <ItemIcon><IconUserShield /></ItemIcon>
                              <Label>Hacer operador</Label>
                            </Dropdown.Item>
                            <Dropdown.Item id="Expulsar" textValue="Expulsar">
                              <ItemIcon><IconUserMinus /></ItemIcon>
                              <Label>Expulsar</Label>
                            </Dropdown.Item>
                            <Dropdown.Item id="Banear" textValue="Banear" variant="danger">
                              <ItemIcon danger><IconBan /></ItemIcon>
                              <Label>Banear</Label>
                            </Dropdown.Item>
                          </Dropdown.Menu>
                        </Dropdown.Popover>
                      </Dropdown>
                    </Table.Cell>
                  </Table.Row>
                ))}
              </Table.Body>
            </Table.Content>
          </Table.ScrollContainer>
        </Table>
      </Card>
    </Section>
  );
}

/* ------------------------------------------------------------------ */
/* Estados y avisos                                                    */
/* ------------------------------------------------------------------ */

function LiveMeter({ label, value, max, unit, warnAt, decimals = 0 }: { label: string; value: number; max: number; unit: string; warnAt: number; decimals?: number }) {
  const pct = (value / max) * 100;
  return (
    <Meter value={value} maxValue={max} aria-label={label} color={pct >= warnAt ? "warning" : "accent"}>
      <div className="flex items-center justify-between">
        <Label>{label}</Label>
        <span className="num text-[13px] text-muted">
          {value.toFixed(decimals)}
          {unit === "%" ? "%" : ` / ${max} ${unit}`}
        </span>
      </div>
      <Meter.Track>
        <Meter.Fill />
      </Meter.Track>
    </Meter>
  );
}

const PLUGINS = [
  { name: "EssentialsX", v: "2.21.0", s: "error" },
  { name: "LuckPerms", v: "5.4.141", s: "update" },
  { name: "WorldEdit", v: "7.3.9", s: "ok" },
];

export function StatusSection() {
  const [cpu, setCpu] = useState(38);
  const [ram, setRam] = useState(3.1);
  const [loading, setLoading] = useState(false);

  useEffect(() => {
    const id = setInterval(() => {
      setCpu((c) => Math.max(8, Math.min(96, c + (Math.random() - 0.45) * 18)));
      setRam((r) => Math.max(2, Math.min(5.8, r + (Math.random() - 0.5) * 0.4)));
    }, 1600);
    return () => clearInterval(id);
  }, []);

  const reload = () => {
    setLoading(true);
    setTimeout(() => setLoading(false), 1500);
  };

  return (
    <Section id="estados" title="Estados y avisos">
      <div className="grid gap-4 md:grid-cols-2">
        <Card title="Uso en vivo">
          <div className="flex flex-col gap-5">
            <LiveMeter label="CPU" value={cpu} max={100} unit="%" warnAt={80} />
            <LiveMeter label="Memoria" value={ram} max={6} unit="GB" warnAt={85} decimals={1} />
            <LiveMeter label="Disco" value={41} max={100} unit="GB" warnAt={90} />
          </div>
        </Card>
        <Card>
          <div className="flex flex-wrap gap-2">
            <Chip color="success">En línea</Chip>
            <Chip color="accent">Iniciando</Chip>
            <Chip>Detenido</Chip>
            <Chip color="warning">2 por actualizar</Chip>
            <Chip color="danger">No cargó</Chip>
          </div>
          <p className="mt-5 mb-2 text-[13px] text-subtle">Notificaciones</p>
          <div className="flex flex-wrap gap-2">
            <Button size="sm" variant="secondary" onPress={() => toast.success("Respaldo completado", { description: "world · 1.8 GB" })}>
              Éxito
            </Button>
            <Button size="sm" variant="secondary" onPress={() => toast.warning("TPS bajo", { description: "18.2 en los últimos 5 minutos." })}>
              Aviso
            </Button>
            <Button size="sm" variant="secondary" onPress={() => toast.danger("EssentialsX no cargó", { description: "Revisa la consola para ver el error." })}>
              Error
            </Button>
            <Button size="sm" variant="secondary" onPress={() => toast("Steve se unió", { description: "Ahora hay 13 jugadores." })}>
              Normal
            </Button>
          </div>
        </Card>
      </div>
      <Card>
        <div className="mb-3 flex items-center justify-between">
          <div>
            <h3 className="text-sm font-semibold">Plugins</h3>
          </div>
          <Button size="sm" variant="secondary" onPress={reload} isDisabled={loading}>
            <IconRefresh className={loading ? "animate-spin" : ""} />
            Recargar
          </Button>
        </div>
        <div className="flex flex-col">
          <AnimatePresence mode="wait" initial={false}>
            {loading ? (
              <motion.div key="sk" initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0 }} transition={{ duration: 0.15 }} className="flex flex-col">
                {PLUGINS.map((p) => (
                  <div key={p.name} className="flex items-center gap-3 px-2 py-2.5">
                    <Skeleton className="size-7 rounded-md" />
                    <Skeleton className="h-3 w-40 rounded" />
                    <Skeleton className="ms-auto h-3 w-24 rounded" />
                  </div>
                ))}
              </motion.div>
            ) : (
              <motion.div key="ok" initial="h" animate="s" variants={{ s: { transition: { staggerChildren: 0.05 } } }} className="flex flex-col">
                {PLUGINS.map((p) => (
                  <motion.div
                    key={p.name}
                    variants={{ h: { opacity: 0, y: 6 }, s: { opacity: 1, y: 0, transition: { duration: 0.25, ease: EASE } } }}
                    className="flex items-center gap-3 rounded-lg px-2 py-2.5 text-sm transition-colors hover:bg-[#161616]"
                  >
                    <span className="grid size-7 place-items-center rounded-md bg-[#1a1a1a] text-muted">
                      <IconPuzzle className="size-4" />
                    </span>
                    <span className="font-medium">{p.name}</span>
                    <span className="font-mono text-xs text-subtle">{p.v}</span>
                    <span className="ms-auto">
                      {p.s === "error" ? (
                        <span className="inline-flex items-center gap-1.5 text-[13px] text-danger">
                          <IconAlertTriangle className="size-4" /> No cargó
                        </span>
                      ) : p.s === "update" ? (
                        <span className="inline-flex items-center gap-1.5 text-[13px] text-warning">
                          <IconArrowUpCircle className="size-4" /> 2 versiones nuevas
                        </span>
                      ) : (
                        <span className="text-[13px] text-subtle">Al día</span>
                      )}
                    </span>
                  </motion.div>
                ))}
              </motion.div>
            )}
          </AnimatePresence>
        </div>
      </Card>
    </Section>
  );
}
