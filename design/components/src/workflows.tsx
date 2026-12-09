import {
  Button,
  Dropdown,
  Input,
  Label,
  ListBox,
  Modal,
  NumberField,
  ProgressBar,
  Select,
  Slider,
  Spinner,
  Switch,
  TextField,
  ToggleButton,
  ToggleButtonGroup,
  toast,
  type Key,
} from "@heroui/react";
import {
  IconArchive,
  IconCheck,
  IconCircleDashed,
  IconDots,
  IconFeather,
  IconMessage,
  IconPackage,
  IconPlus,
  IconRefresh,
  IconRocket,
  IconTerminal2,
  IconBolt,
  IconBox,
  IconX,
} from "@tabler/icons-react";
import { AnimatePresence, motion } from "motion/react";
import { useEffect, useRef, useState } from "react";
import { Card, EASE, Section } from "./ui";

/* ------------------------------------------------------------------ */
/* Asistente: crear servidor                                           */
/* ------------------------------------------------------------------ */

const SOFTWARE = [
  { id: "paper", name: "Paper", desc: "Rendimiento y plugins", icon: IconBolt },
  { id: "purpur", name: "Purpur", desc: "Paper con más ajustes", icon: IconFeather },
  { id: "fabric", name: "Fabric", desc: "Mods ligeros", icon: IconPackage },
  { id: "vanilla", name: "Vanilla", desc: "Sin modificaciones", icon: IconBox },
];
const VERSIONS = ["1.21.4", "1.21.1", "1.20.6", "1.20.4"];
const STEPS = ["Software", "Versión", "Recursos", "Revisar"];

type Task = { label: string; state: "wait" | "run" | "done"; progress?: number };

function Stepper({ step }: { step: number }) {
  return (
    <ol className="flex items-center gap-3">
      {STEPS.map((s, i) => {
        const done = i < step;
        const on = i === step;
        return (
          <li key={s} className="flex flex-1 items-center gap-3 last:flex-none">
            <span className="flex items-center gap-2">
              <motion.span
                className="grid size-6 place-items-center rounded-full border text-xs font-medium"
                animate={{
                  backgroundColor: done ? "#3987e5" : on ? "#13233a" : "#111111",
                  borderColor: done || on ? "#3987e5" : "#2a2a2a",
                  color: done ? "#ffffff" : on ? "#8eb8f2" : "#7d7c76",
                }}
                transition={{ duration: 0.25 }}
              >
                <AnimatePresence mode="popLayout" initial={false}>
                  {done ? (
                    <motion.span key="c" initial={{ scale: 0.4, opacity: 0 }} animate={{ scale: 1, opacity: 1 }} transition={{ type: "spring", duration: 0.35, bounce: 0.3 }}>
                      <IconCheck className="size-3.5" stroke={2.5} />
                    </motion.span>
                  ) : (
                    <motion.span key="n" initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0 }}>
                      {i + 1}
                    </motion.span>
                  )}
                </AnimatePresence>
              </motion.span>
              <span className={`text-[13px] transition-colors ${on ? "font-medium text-foreground" : done ? "text-muted" : "text-subtle"}`}>{s}</span>
            </span>
            {i < STEPS.length - 1 && (
              <span className="relative h-px flex-1 overflow-hidden bg-line-strong">
                <motion.span
                  className="absolute inset-y-0 left-0 bg-accent"
                  animate={{ width: done ? "100%" : "0%" }}
                  transition={{ duration: 0.4, ease: EASE }}
                />
              </span>
            )}
          </li>
        );
      })}
    </ol>
  );
}

function CreateServerWizard() {
  const [step, setStep] = useState(0);
  const [dir, setDir] = useState(1);
  const [sw, setSw] = useState("paper");
  const [version, setVersion] = useState("1.21.4");
  const [name, setName] = useState("Creativo");
  const [ram, setRam] = useState(4);
  const [port, setPort] = useState(25566);
  const [tasks, setTasks] = useState<Task[] | null>(null);
  const timers = useRef<number[]>([]);

  useEffect(() => () => timers.current.forEach(clearTimeout), []);

  const go = (n: number) => {
    setDir(n > step ? 1 : -1);
    setStep(n);
  };

  const swName = SOFTWARE.find((s) => s.id === sw)!.name;

  const create = () => {
    const list: Task[] = [
      { label: `Descargando ${swName} ${version}`, state: "run", progress: 0 },
      { label: "Aceptando el EULA de Minecraft", state: "wait" },
      { label: "Generando el mundo", state: "wait" },
      { label: "Primer arranque", state: "wait" },
    ];
    setTasks(list);
    const upd = (fn: (t: Task[]) => Task[]) => setTasks((t) => (t ? fn(t.map((x) => ({ ...x }))) : t));
    let p = 0;
    const tick = () => {
      p = Math.min(100, p + 7 + Math.random() * 14);
      upd((t) => ((t[0].progress = p), t));
      if (p < 100) timers.current.push(window.setTimeout(tick, 140));
      else next(0);
    };
    const next = (i: number) => {
      upd((t) => {
        t[i].state = "done";
        if (t[i + 1]) t[i + 1].state = "run";
        return t;
      });
      if (i + 1 < 4) timers.current.push(window.setTimeout(() => next(i + 1), [500, 1300, 1100][i]));
      else toast.success(`${name} está listo`, { description: `${swName} ${version} · puerto ${port}` });
    };
    tick();
  };

  const reset = () => {
    timers.current.forEach(clearTimeout);
    setTasks(null);
    setStep(0);
  };

  const finished = tasks?.every((t) => t.state === "done");

  return (
    <Card className="overflow-hidden">
      <div className="mb-6 flex items-center justify-between gap-6">
        <h3 className="text-[15px] font-semibold">Nuevo servidor</h3>
        {!tasks && (
          <div className="w-[520px] max-w-full">
            <Stepper step={step} />
          </div>
        )}
      </div>

      <AnimatePresence mode="wait" initial={false}>
        {tasks ? (
          <motion.div key="run" initial={{ opacity: 0, y: 8 }} animate={{ opacity: 1, y: 0 }} transition={{ duration: 0.3, ease: EASE }}>
            <ul className="flex flex-col gap-1">
              {tasks.map((t) => (
                <li key={t.label} className="flex min-h-11 items-center gap-3 rounded-lg px-3 py-2">
                  <span className="grid size-5 place-items-center">
                    <AnimatePresence mode="popLayout" initial={false}>
                      {t.state === "done" ? (
                        <motion.span key="d" className="grid size-5 place-items-center rounded-full bg-success text-white" initial={{ scale: 0.3 }} animate={{ scale: 1 }} transition={{ type: "spring", duration: 0.35, bounce: 0.35 }}>
                          <IconCheck className="size-3.5" stroke={3} />
                        </motion.span>
                      ) : t.state === "run" ? (
                        <motion.span key="r" initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0 }}>
                          <Spinner size="sm" color="accent" />
                        </motion.span>
                      ) : (
                        <IconCircleDashed className="size-5 text-[#3a3a3a]" />
                      )}
                    </AnimatePresence>
                  </span>
                  <span className={`text-sm transition-colors ${t.state === "wait" ? "text-subtle" : "text-foreground"}`}>{t.label}</span>
                  {t.progress !== undefined && t.state === "run" && (
                    <ProgressBar value={t.progress} aria-label="Descarga" className="ms-auto w-56">
                      <ProgressBar.Track>
                        <ProgressBar.Fill />
                      </ProgressBar.Track>
                    </ProgressBar>
                  )}
                  {t.progress !== undefined && t.state === "run" && <span className="num w-10 text-right text-[13px] text-muted">{Math.round(t.progress)}%</span>}
                </li>
              ))}
            </ul>
            <AnimatePresence>
              {finished && (
                <motion.div initial={{ opacity: 0, y: 6 }} animate={{ opacity: 1, y: 0 }} transition={{ duration: 0.3, ease: EASE }} className="mt-5 flex items-center gap-3 border-t border-line pt-5">
                  <span className="text-sm text-muted">
                    <span className="text-foreground">{name}</span> quedó en línea en <span className="font-mono text-foreground">:{port}</span>
                  </span>
                  <div className="ms-auto flex gap-2">
                    <Button size="sm" variant="ghost" onPress={reset}>
                      Crear otro
                    </Button>
                    <Button size="sm" variant="primary" onPress={() => toast(`Abriendo ${name}`)}>
                      Abrir servidor
                    </Button>
                  </div>
                </motion.div>
              )}
            </AnimatePresence>
          </motion.div>
        ) : (
          <motion.div key="form" exit={{ opacity: 0, y: -8 }} transition={{ duration: 0.2 }}>
            <div className="relative min-h-[196px] overflow-hidden">
              <AnimatePresence mode="popLayout" initial={false} custom={dir}>
                <motion.div
                  key={step}
                  custom={dir}
                  variants={{
                    in: (d: number) => ({ x: d * 32, opacity: 0 }),
                    show: { x: 0, opacity: 1 },
                    out: (d: number) => ({ x: d * -32, opacity: 0 }),
                  }}
                  initial="in"
                  animate="show"
                  exit="out"
                  transition={{ duration: 0.28, ease: EASE }}
                >
                  {step === 0 && (
                    <div className="grid grid-cols-2 gap-3 md:grid-cols-4" role="radiogroup" aria-label="Software">
                      {SOFTWARE.map((s) => {
                        const on = s.id === sw;
                        const I = s.icon;
                        return (
                          <motion.button
                            key={s.id}
                            role="radio"
                            aria-checked={on}
                            onClick={() => setSw(s.id)}
                            whileTap={{ scale: 0.98 }}
                            className={`relative flex flex-col items-start gap-6 rounded-lg border p-4 text-left transition-colors duration-150 ${on ? "border-accent bg-[#0f1724]" : "border-line-strong bg-[#0f0f0f] hover:border-[#3a3a3a]"}`}
                          >
                            <span className={`grid size-9 place-items-center rounded-md ${on ? "bg-[#13233a] text-accent-text" : "bg-[#1a1a1a] text-muted"}`}>
                              <I className="size-5" />
                            </span>
                            <span>
                              <span className="block text-sm font-medium">{s.name}</span>
                              <span className="block text-[13px] text-subtle">{s.desc}</span>
                            </span>
                            <AnimatePresence>
                              {on && (
                                <motion.span
                                  className="absolute top-3 right-3 grid size-5 place-items-center rounded-full bg-accent text-white"
                                  initial={{ scale: 0.4, opacity: 0 }}
                                  animate={{ scale: 1, opacity: 1 }}
                                  exit={{ scale: 0.4, opacity: 0 }}
                                  transition={{ type: "spring", duration: 0.3, bounce: 0.3 }}
                                >
                                  <IconCheck className="size-3.5" stroke={3} />
                                </motion.span>
                              )}
                            </AnimatePresence>
                          </motion.button>
                        );
                      })}
                    </div>
                  )}
                  {step === 1 && (
                    <div className="grid max-w-md gap-5">
                      <Select value={version} onChange={(v) => setVersion(String(v))}>
                        <Label>Versión de Minecraft</Label>
                        <Select.Trigger>
                          <Select.Value />
                          <Select.Indicator />
                        </Select.Trigger>
                        <Select.Popover>
                          <ListBox>
                            {VERSIONS.map((v, i) => (
                              <ListBox.Item key={v} id={v} textValue={v}>
                                {v}
                                {i === 0 && <span className="ms-2 text-xs text-subtle">Más reciente</span>}
                                <ListBox.ItemIndicator />
                              </ListBox.Item>
                            ))}
                          </ListBox>
                        </Select.Popover>
                      </Select>
                    </div>
                  )}
                  {step === 2 && (
                    <div className="grid gap-x-6 gap-y-5 md:grid-cols-2">
                      <TextField value={name} onChange={setName}>
                        <Label>Nombre</Label>
                        <Input />
                      </TextField>
                      <NumberField value={port} minValue={1024} maxValue={65535} onChange={setPort} formatOptions={{ useGrouping: false }}>
                        <Label>Puerto</Label>
                        <NumberField.Group>
                          <NumberField.DecrementButton />
                          <NumberField.Input className="w-full" />
                          <NumberField.IncrementButton />
                        </NumberField.Group>
                      </NumberField>
                      <Slider value={ram} minValue={1} maxValue={16} step={1} onChange={(v) => setRam(v as number)} className="md:col-span-2">
                        <div className="flex items-center justify-between">
                          <Label>Memoria</Label>
                          <span className="num text-sm">{ram} GB</span>
                        </div>
                        <Slider.Track>
                          <Slider.Fill />
                          <Slider.Thumb />
                        </Slider.Track>
                      </Slider>
                    </div>
                  )}
                  {step === 3 && (
                    <dl className="grid max-w-lg grid-cols-[140px_1fr] gap-y-3 text-sm">
                      {[
                        ["Nombre", name],
                        ["Software", `${swName} ${version}`],
                        ["Memoria", `${ram} GB`],
                        ["Puerto", String(port)],
                      ].map(([k, v]) => (
                        <div key={k} className="contents">
                          <dt className="text-subtle">{k}</dt>
                          <dd className="num">{v}</dd>
                        </div>
                      ))}
                    </dl>
                  )}
                </motion.div>
              </AnimatePresence>
            </div>
            <div className="mt-6 flex items-center justify-between border-t border-line pt-5">
              <Button size="sm" variant="ghost" isDisabled={step === 0} onPress={() => go(step - 1)}>
                Atrás
              </Button>
              {step < 3 ? (
                <Button size="sm" variant="primary" onPress={() => go(step + 1)}>
                  Siguiente
                </Button>
              ) : (
                <Button size="sm" variant="primary" onPress={create}>
                  <IconRocket />
                  Crear servidor
                </Button>
              )}
            </div>
          </motion.div>
        )}
      </AnimatePresence>
    </Card>
  );
}

/* ------------------------------------------------------------------ */
/* Trabajo en curso: respaldo                                          */
/* ------------------------------------------------------------------ */

type JobStep = { label: string; detail?: string; ms: number };
const JOB: JobStep[] = [
  { label: "Pausar guardado automático", ms: 500 },
  { label: "Guardar el mundo", detail: "save-all flush", ms: 900 },
  { label: "Comprimir world", detail: "1.8 GB", ms: 2600 },
  { label: "Verificar archivo", detail: "SHA-256", ms: 800 },
  { label: "Reanudar guardado automático", ms: 400 },
];

function BackupJob() {
  const [i, setI] = useState(-1);
  const [took, setTook] = useState<number[]>([]);
  const [pct, setPct] = useState(0);
  const start = useRef(0);

  const running = i >= 0 && i < JOB.length;
  const done = i === JOB.length;

  useEffect(() => {
    if (!running) return;
    start.current = performance.now();
    let raf = 0;
    const total = JOB[i].ms;
    const loop = () => {
      const p = Math.min(1, (performance.now() - start.current) / total);
      if (i === 2) setPct(p * 100);
      if (p < 1) raf = requestAnimationFrame(loop);
      else {
        setTook((t) => [...t, total / 1000]);
        setI((n) => n + 1);
      }
    };
    raf = requestAnimationFrame(loop);
    return () => cancelAnimationFrame(raf);
  }, [i, running]);

  useEffect(() => {
    if (done) toast.success("Respaldo completado", { description: "world-2026-12-02.tar.zst · 1.1 GB" });
  }, [done]);

  const run = () => {
    setTook([]);
    setPct(0);
    setI(0);
  };

  const overall = Math.round((Math.max(0, Math.min(i, JOB.length)) / JOB.length) * 100 + (running ? (i === 2 ? pct : 50) / JOB.length : 0));

  return (
    <Card className="h-full">
      <div className="flex items-start justify-between gap-3">
        <div>
          <h3 className="flex items-center gap-2 text-[15px] font-semibold">
            <IconArchive className="size-4 text-muted" />
            Respaldo de world
          </h3>
          <p className="mt-1 text-[13px] text-subtle">
            {done ? "Completado hace un momento" : running ? "En curso" : "Último: hoy, 04:00"}
          </p>
        </div>
        <Button size="sm" variant={done || i < 0 ? "secondary" : "ghost"} isDisabled={running} onPress={run}>
          {done ? <IconRefresh /> : null}
          {done ? "Repetir" : "Crear respaldo"}
        </Button>
      </div>

      <div className="mt-5 h-1 overflow-hidden rounded-full bg-[#1f1f1f]">
        <motion.div className={`h-full rounded-full ${done ? "bg-success" : "bg-accent"}`} animate={{ width: `${i < 0 ? 0 : overall}%` }} transition={{ duration: 0.3, ease: EASE }} />
      </div>

      <ol className="relative mt-5 flex flex-col">
        {JOB.map((s, k) => {
          const state = k < i ? "done" : k === i ? "run" : "wait";
          return (
            <li key={s.label} className="relative flex gap-3 pb-4 last:pb-0">
              {k < JOB.length - 1 && (
                <span className="absolute top-6 bottom-0 left-[9px] w-px bg-line-strong">
                  <motion.span className="block w-full bg-success" animate={{ height: state === "done" ? "100%" : "0%" }} transition={{ duration: 0.35, ease: EASE }} />
                </span>
              )}
              <span className="relative z-1 mt-0.5 grid size-[19px] shrink-0 place-items-center rounded-full bg-surface">
                {state === "done" ? (
                  <motion.span initial={{ scale: 0.3 }} animate={{ scale: 1 }} transition={{ type: "spring", duration: 0.35, bounce: 0.35 }} className="grid size-[19px] place-items-center rounded-full bg-success text-white">
                    <IconCheck className="size-3" stroke={3} />
                  </motion.span>
                ) : state === "run" ? (
                  <Spinner size="sm" color="accent" />
                ) : (
                  <span className="size-[19px] rounded-full border border-dashed border-[#3a3a3a]" />
                )}
              </span>
              <div className="flex min-w-0 flex-1 items-baseline justify-between gap-3">
                <span className={`text-sm ${state === "wait" ? "text-subtle" : "text-foreground"}`}>
                  {s.label}
                  {s.detail && <span className="ms-2 font-mono text-xs text-subtle">{s.detail}</span>}
                </span>
                <span className="num shrink-0 text-xs text-subtle">
                  {state === "done" ? `${took[k]?.toFixed(1)} s` : state === "run" && k === 2 ? `${Math.round(pct)}%` : ""}
                </span>
              </div>
            </li>
          );
        })}
      </ol>
    </Card>
  );
}

/* ------------------------------------------------------------------ */
/* Tareas programadas                                                  */
/* ------------------------------------------------------------------ */

type Freq = "hourly" | "daily" | "weekly";
type Action = "restart" | "backup" | "command" | "message";
type Sched = { id: number; name: string; action: Action; freq: Freq; time: string; on: boolean; last: "ok" | "fail" | null; extra?: string };

const ACTIONS: Record<Action, { label: string; icon: typeof IconRefresh }> = {
  restart: { label: "Reiniciar servidor", icon: IconRefresh },
  backup: { label: "Crear respaldo", icon: IconArchive },
  command: { label: "Ejecutar comando", icon: IconTerminal2 },
  message: { label: "Enviar mensaje", icon: IconMessage },
};
const FREQ: Record<Freq, string> = { hourly: "Cada hora", daily: "Todos los días", weekly: "Cada domingo" };

function nextRun(freq: Freq, time: string, from = new Date()) {
  const [h, m] = time.split(":").map(Number);
  const d = new Date(from);
  if (freq === "hourly") {
    d.setMinutes(m, 0, 0);
    if (d <= from) d.setHours(d.getHours() + 1);
    return d;
  }
  d.setHours(h, m, 0, 0);
  if (freq === "daily") {
    if (d <= from) d.setDate(d.getDate() + 1);
    return d;
  }
  const add = (7 - d.getDay()) % 7;
  d.setDate(d.getDate() + add);
  if (d <= from) d.setDate(d.getDate() + 7);
  return d;
}
function inText(d: Date) {
  const mins = Math.round((d.getTime() - Date.now()) / 60000);
  if (mins < 60) return `en ${mins} min`;
  const h = Math.floor(mins / 60);
  if (h < 24) return `en ${h} h ${mins % 60} min`;
  return `en ${Math.floor(h / 24)} d ${h % 24} h`;
}
const schedText = (s: Pick<Sched, "freq" | "time">) => (s.freq === "hourly" ? `Cada hora, al minuto ${s.time.split(":")[1]}` : `${FREQ[s.freq]} · ${s.time}`);

let schedId = 10;

function NewTaskModal({ open, onOpenChange, onCreate }: { open: boolean; onOpenChange: (v: boolean) => void; onCreate: (s: Sched) => void }) {
  const [action, setAction] = useState<Action>("restart");
  const [freq, setFreq] = useState<Set<Key>>(new Set(["daily"]));
  const [time, setTime] = useState("04:00");
  const [cmd, setCmd] = useState("");
  const f = [...freq][0] as Freq;
  const runs = [0, 1, 2].reduce<Date[]>((acc) => [...acc, nextRun(f, time, acc.length ? new Date(acc[acc.length - 1].getTime() + 1000) : new Date())], []);
  const fmt = new Intl.DateTimeFormat("es-MX", { weekday: "short", day: "numeric", month: "short", hour: "2-digit", minute: "2-digit", hour12: false });
  const needsText = action === "command" || action === "message";

  return (
    <Modal.Backdrop isOpen={open} onOpenChange={onOpenChange}>
      <Modal.Container>
        <Modal.Dialog className="sm:max-w-[460px]">
          <Modal.CloseTrigger />
          <Modal.Header>
            <Modal.Heading>Nueva tarea</Modal.Heading>
          </Modal.Header>
          <Modal.Body className="flex flex-col gap-5">
            <Select value={action} onChange={(v) => setAction(v as Action)}>
              <Label>Acción</Label>
              <Select.Trigger>
                <Select.Value />
                <Select.Indicator />
              </Select.Trigger>
              <Select.Popover>
                <ListBox>
                  {(Object.keys(ACTIONS) as Action[]).map((a) => (
                    <ListBox.Item key={a} id={a} textValue={ACTIONS[a].label}>
                      {ACTIONS[a].label}
                      <ListBox.ItemIndicator />
                    </ListBox.Item>
                  ))}
                </ListBox>
              </Select.Popover>
            </Select>
            <AnimatePresence initial={false}>
              {needsText && (
                <motion.div initial={{ height: 0, opacity: 0 }} animate={{ height: "auto", opacity: 1 }} exit={{ height: 0, opacity: 0 }} transition={{ duration: 0.25, ease: EASE }} className="-m-1 overflow-hidden p-1">
                  <TextField value={cmd} onChange={setCmd}>
                    <Label>{action === "command" ? "Comando" : "Mensaje"}</Label>
                    <Input className={action === "command" ? "font-mono" : ""} placeholder={action === "command" ? "say Reinicio en 5 minutos" : "El servidor se reinicia en 5 minutos"} />
                  </TextField>
                </motion.div>
              )}
            </AnimatePresence>
            <div className="flex flex-col gap-2">
              <span className="text-sm font-medium">Frecuencia</span>
              <ToggleButtonGroup selectionMode="single" disallowEmptySelection selectedKeys={freq} onSelectionChange={(k) => setFreq(new Set(k))} aria-label="Frecuencia" className="w-full">
                <ToggleButton id="hourly" className="flex-1">Cada hora</ToggleButton>
                <ToggleButton id="daily" className="flex-1"><ToggleButtonGroup.Separator />Diaria</ToggleButton>
                <ToggleButton id="weekly" className="flex-1"><ToggleButtonGroup.Separator />Semanal</ToggleButton>
              </ToggleButtonGroup>
            </div>
            <TextField value={time} onChange={setTime}>
              <Label>{f === "hourly" ? "Minuto de cada hora" : "Hora"}</Label>
              <Input type="time" className="num" />
            </TextField>
            <div className="rounded-lg border border-line bg-[#0f0f0f] px-3 py-2.5">
              <p className="mb-1.5 text-xs text-subtle">Próximas ejecuciones</p>
              <ul className="flex flex-col gap-1 text-[13px]">
                <AnimatePresence mode="popLayout" initial={false}>
                  {runs.map((d, k) => (
                    <motion.li key={`${f}-${time}-${k}`} className="num first-letter:uppercase" initial={{ opacity: 0, y: 4 }} animate={{ opacity: 1, y: 0 }} exit={{ opacity: 0 }} transition={{ duration: 0.2, delay: k * 0.04 }}>
                      {fmt.format(d)}
                    </motion.li>
                  ))}
                </AnimatePresence>
              </ul>
            </div>
          </Modal.Body>
          <Modal.Footer>
            <Button slot="close" variant="secondary">
              Cancelar
            </Button>
            <Button
              slot="close"
              variant="primary"
              onPress={() => {
                onCreate({ id: schedId++, name: ACTIONS[action].label, action, freq: f, time, on: true, last: null, extra: needsText ? cmd : undefined });
                toast.success("Tarea creada", { description: schedText({ freq: f, time }) });
              }}
            >
              Crear tarea
            </Button>
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}

function ScheduledTasks() {
  const [list, setList] = useState<Sched[]>([
    { id: 1, name: "Reinicio diario", action: "restart", freq: "daily", time: "04:00", on: true, last: "ok" },
    { id: 2, name: "Respaldo de world", action: "backup", freq: "daily", time: "03:30", on: true, last: "ok" },
    { id: 3, name: "Aviso de reinicio", action: "message", freq: "daily", time: "03:55", on: true, last: "ok", extra: "El servidor se reinicia en 5 minutos" },
    { id: 4, name: "Limpiar entidades", action: "command", freq: "hourly", time: "00:15", on: false, last: "fail", extra: "kill @e[type=item]" },
  ]);
  const [open, setOpen] = useState(false);
  const [, force] = useState(0);
  useEffect(() => {
    const id = setInterval(() => force((n) => n + 1), 30000);
    return () => clearInterval(id);
  }, []);

  return (
    <Card>
      <div className="mb-3 flex items-center justify-between">
        <h3 className="text-[15px] font-semibold">Tareas programadas</h3>
        <Button size="sm" variant="secondary" onPress={() => setOpen(true)}>
          <IconPlus />
          Nueva tarea
        </Button>
      </div>
      <ul className="flex flex-col">
        <AnimatePresence initial={false}>
          {list.map((s) => {
            const A = ACTIONS[s.action];
            const I = A.icon;
            return (
              <motion.li
                key={s.id}
                layout
                initial={{ opacity: 0, height: 0 }}
                animate={{ opacity: 1, height: "auto" }}
                exit={{ opacity: 0, height: 0 }}
                transition={{ duration: 0.3, ease: EASE }}
                className="overflow-hidden"
              >
                <div className={`flex items-center gap-4 rounded-lg px-3 py-3 transition-[background-color,opacity] duration-200 hover:bg-[#161616] ${s.on ? "" : "opacity-55"}`}>
                  <span className="grid size-8 shrink-0 place-items-center rounded-md bg-[#1a1a1a] text-muted">
                    <I className="size-4" />
                  </span>
                  <div className="min-w-0 flex-1">
                    <p className="truncate text-sm font-medium">{s.name}</p>
                    <p className="truncate text-[13px] text-subtle">
                      {schedText(s)}
                      {s.extra && <span className="ms-2 font-mono text-xs">{s.extra}</span>}
                    </p>
                  </div>
                  <div className="hidden w-36 text-right md:block">
                    <p className="num text-[13px]">{s.on ? inText(nextRun(s.freq, s.time)) : "Pausada"}</p>
                    <p className="text-xs text-subtle">
                      {s.last === "ok" ? (
                        <span className="inline-flex items-center gap-1.5"><span className="size-1.5 rounded-full bg-success" />Última: correcta</span>
                      ) : s.last === "fail" ? (
                        <span className="inline-flex items-center gap-1.5 text-danger"><IconX className="size-3" />Última: falló</span>
                      ) : (
                        "Aún no se ejecuta"
                      )}
                    </p>
                  </div>
                  <Switch isSelected={s.on} onChange={(v) => setList((l) => l.map((x) => (x.id === s.id ? { ...x, on: v } : x)))} aria-label={`Activar ${s.name}`}>
                    <Switch.Control>
                      <Switch.Thumb />
                    </Switch.Control>
                  </Switch>
                  <Dropdown>
                    <Button isIconOnly size="sm" variant="ghost" aria-label={`Opciones de ${s.name}`}>
                      <IconDots />
                    </Button>
                    <Dropdown.Popover placement="bottom end">
                      <Dropdown.Menu
                        onAction={(k) => {
                          if (k === "run") toast(`Ejecutando: ${s.name}`);
                          if (k === "delete") {
                            setList((l) => l.filter((x) => x.id !== s.id));
                            toast("Tarea eliminada", { description: s.name });
                          }
                        }}
                      >
                        <Dropdown.Item id="run" textValue="Ejecutar ahora">
                          <Label>Ejecutar ahora</Label>
                        </Dropdown.Item>
                        <Dropdown.Item id="delete" textValue="Eliminar" variant="danger">
                          <Label>Eliminar</Label>
                        </Dropdown.Item>
                      </Dropdown.Menu>
                    </Dropdown.Popover>
                  </Dropdown>
                </div>
              </motion.li>
            );
          })}
        </AnimatePresence>
      </ul>
      <NewTaskModal open={open} onOpenChange={setOpen} onCreate={(s) => setList((l) => [s, ...l])} />
    </Card>
  );
}

export function WorkflowsSection() {
  return (
    <Section id="workflows" title="Workflows">
      <CreateServerWizard />
      <div className="grid gap-4 lg:grid-cols-[minmax(0,5fr)_minmax(0,7fr)]">
        <BackupJob />
        <ScheduledTasks />
      </div>
    </Section>
  );
}
