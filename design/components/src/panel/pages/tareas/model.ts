/* Modelo de workflows: disparadores flexibles + etapas en secuencia; los pasos de una misma etapa corren en paralelo. */

export type StepType = "message" | "command" | "wait" | "save" | "backup" | "restart" | "stop" | "start" | "condition" | "webhook";
export type Cfg = Record<string, string | number | boolean>;
export type Step = { id: string; type: StepType; name: string; cfg: Cfg };

export type EventKind = "server_start" | "server_crash" | "player_join" | "empty" | "tps_low";
export type Trigger =
  | { kind: "times"; times: string[]; days: number[] }
  | { kind: "interval"; every: number; unit: "min" | "h" | "d"; from: string }
  | { kind: "once"; date: string; time: string }
  | { kind: "cron"; expr: string }
  | { kind: "event"; event: EventKind; value: number }
  | { kind: "manual" };

export type StepStatus = "pending" | "running" | "ok" | "fail" | "skipped";
export type RunStatus = "running" | "ok" | "fail" | "timeout" | "cancelled" | "skipped";
export type StepRun = { status: StepStatus; logs: string[]; start?: number; end?: number };
export type Run = { id: string; n: number; at: number; end?: number; by: "Programado" | "Manual" | "Evento"; status: RunStatus; error?: string; limit: number; stages: Step[][]; steps: Record<string, StepRun> };
/** stages[i] = pasos que corren a la vez; las etapas van una tras otra. */
export type Workflow = { id: string; name: string; on: boolean; trigger: Trigger; stages: Step[][]; runs: Run[]; next?: number; running?: string };
export type WorkflowsView = { tz: string; maxMin: number; events: EventKind[]; profiles: [string, string][]; workflows: Workflow[] };
export const allSteps = (w: { stages: Step[][] }) => w.stages.flat();

export const DAY_SHORT = ["D", "L", "M", "M", "J", "V", "S"];
const DAY_NAME = ["dom", "lun", "mar", "mié", "jue", "vie", "sáb"];

export const EVENT_LABEL: Record<EventKind, string> = {
  server_start: "Al iniciar el servidor",
  server_crash: "Si el servidor se cae",
  player_join: "Cuando entra un jugador",
  empty: "Cuando el servidor queda vacío",
  tps_low: "Cuando el TPS baja de",
};

const list = (a: string[]) => (a.length <= 1 ? a.join("") : `${a.slice(0, -1).join(", ")} y ${a[a.length - 1]}`);

export function triggerText(t: Trigger): string {
  switch (t.kind) {
    case "times": {
      const d = t.days.length === 0 || t.days.length === 7 ? "Todos los días" : t.days.length === 5 && [1, 2, 3, 4, 5].every((x) => t.days.includes(x)) ? "Entre semana" : list([...t.days].sort().map((x) => DAY_NAME[x]));
      return `${d} a las ${list([...t.times].sort())}`;
    }
    case "interval":
      return `Cada ${t.every} ${t.unit === "min" ? "min" : t.unit === "h" ? (t.every === 1 ? "hora" : "horas") : t.every === 1 ? "día" : "días"}${t.unit !== "min" ? ` desde las ${t.from}` : ""}`;
    case "once":
      return `Una vez, ${new Date(`${t.date}T12:00`).toLocaleDateString("es-MX", { day: "numeric", month: "short", year: "numeric" })} a las ${t.time}`;
    case "cron":
      return `Cron ${t.expr}`;
    case "event":
      if (t.event === "tps_low") return `${EVENT_LABEL.tps_low} ${t.value}`;
      return EVENT_LABEL[t.event];
    case "manual":
      return "Solo manual";
  }
}

// Cron mínimo: asterisco, paso (/n), rangos (a-b) y listas (a,b) en los 5 campos
function field(spec: string, v: number, lo: number, hi: number): boolean {
  return spec.split(",").some((part) => {
    const [range, stepS] = part.split("/");
    const step = stepS ? Number(stepS) : 1;
    if (!Number.isInteger(step) || step < 1) throw new Error("paso");
    let a = lo,
      b = hi;
    if (range !== "*") {
      const [x, y] = range.split("-").map(Number);
      if (!Number.isInteger(x) || x < lo || x > hi) throw new Error("rango");
      a = x;
      b = y === undefined ? (stepS ? hi : x) : y;
      if (!Number.isInteger(b) || b > hi) throw new Error("rango");
    }
    return v >= a && v <= b && (v - a) % step === 0;
  });
}
export function cronMatcher(expr: string): ((d: Date) => boolean) | null {
  const f = expr.trim().split(/\s+/);
  if (f.length !== 5) return null;
  try {
    const probe = new Date();
    field(f[0], 0, 0, 59), field(f[1], 0, 0, 23), field(f[2], 1, 1, 31), field(f[3], 1, 1, 12), field(f[4], probe.getDay(), 0, 6);
  } catch {
    return null;
  }
  return (d) => field(f[0], d.getMinutes(), 0, 59) && field(f[1], d.getHours(), 0, 23) && field(f[2], d.getDate(), 1, 31) && field(f[3], d.getMonth() + 1, 1, 12) && field(f[4], d.getDay(), 0, 6);
}

export function fmtNext(ms?: number): string {
  if (!ms) return "–";
  const mins = Math.max(1, Math.round((ms - Date.now()) / 60_000));
  if (mins < 60) return `en ${mins} min`;
  if (mins < 60 * 24) return `en ${Math.round(mins / 60)} h`;
  return `en ${Math.round(mins / 1440)} d`;
}

/** Zona válida para Intl; si el servidor da algo raro se usa la del navegador. */
const zone = (tz?: string) => {
  if (!tz) return undefined;
  try {
    new Intl.DateTimeFormat("es-MX", { timeZone: tz });
    return tz;
  } catch {
    return undefined;
  }
};

/** Fecha y hora en la zona del servidor, que es la que usa el programador. */
export function fmtWhen(ms: number, tz?: string): string {
  const timeZone = zone(tz);
  const day = (x: number) => new Date(x).toLocaleDateString("en-CA", { timeZone });
  const t = new Date(ms).toLocaleTimeString("es-MX", { hour: "2-digit", minute: "2-digit", hour12: false, timeZone });
  if (day(ms) === day(Date.now())) return `Hoy ${t}`;
  if (day(ms) === day(Date.now() + 86_400_000)) return `Mañana ${t}`;
  if (day(ms) === day(Date.now() - 86_400_000)) return `Ayer ${t}`;
  return `${new Date(ms).toLocaleDateString("es-MX", { weekday: "short", day: "numeric", month: "short", timeZone })} ${t}`;
}

export function durText(ms: number): string {
  const s = Math.max(0, Math.round(ms / 1000));
  if (s < 60) return `${s} s`;
  if (s < 3600) return `${Math.floor(s / 60)} min ${s % 60} s`;
  return `${Math.floor(s / 3600)} h ${Math.floor((s % 3600) / 60)} min`;
}

export const stepDur = (r?: StepRun) => (r?.start && r.end ? durText(r.end - r.start) : undefined);
export const runDur = (r: Run) => (r.end ? durText(r.end - r.at) : undefined);

/* ---- Pasos ---- */

export const STEP_META: Record<StepType, { label: string; color: string; defaults: Cfg }> = {
  message: { label: "Mensaje", color: "#f2b72c", defaults: { text: "" } },
  command: { label: "Comando", color: "#b48ef2", defaults: { cmd: "", expect: "", timeout: 60 } },
  wait: { label: "Esperar", color: "#7d7c76", defaults: { amount: 1, unit: "min" } },
  save: { label: "Guardar mundo", color: "#5fd1a8", defaults: {} },
  backup: { label: "Respaldo", color: "#199e70", defaults: { profile: "worlds" } },
  restart: { label: "Reiniciar", color: "#3987e5", defaults: { waitOnline: true } },
  stop: { label: "Detener", color: "#e5484d", defaults: {} },
  start: { label: "Iniciar", color: "#199e70", defaults: {} },
  condition: { label: "Condición", color: "#8eb8f2", defaults: { when: "players", otherwise: "skip" } },
  webhook: { label: "Webhook", color: "#d95926", defaults: { url: "", text: "" } },
};

export const PROFILE_LABEL: Record<string, string> = { worlds: "Solo mundos", config: "Solo configuración", all: "Todo el servidor", plan: "Como el respaldo automático" };

export const CONDITIONS: Record<string, string> = {
  players: "Si hay jugadores conectados",
  noplayers: "Si no hay nadie conectado",
  tps: "Si el TPS es menor a 18",
  online: "Si el servidor está en línea",
};

export function stepDetail(s: Step): string {
  const c = s.cfg;
  switch (s.type) {
    case "message":
      return c.text ? `say ${c.text}` : "";
    case "command":
      return c.expect ? `${String(c.cmd).split("\n")[0]} → “${c.expect}”` : String(c.cmd).split("\n")[0];
    case "wait":
      return `${c.amount} ${c.unit === "s" ? "s" : c.unit === "min" ? "min" : "h"}`;
    case "backup":
      return PROFILE_LABEL[String(c.profile)] ?? String(c.profile);
    case "condition":
      return CONDITIONS[String(c.when)];
    case "webhook":
      return String(c.text);
    case "restart":
      return c.waitOnline ? "Espera a que esté en línea" : "Sin esperar";
    case "save":
      return "save-all flush";
    case "stop":
      return "Espera a que se apague";
    case "start":
      return "Espera a que esté en línea";
    default:
      return "";
  }
}

let sid = 100;
export const newStep = (type: StepType): Step => ({ id: `s${sid++}`, type, name: STEP_META[type].label, cfg: { ...STEP_META[type].defaults } });

export const S = (type: StepType, name: string, cfg: Cfg = {}): Step => ({ id: `s${sid++}`, type, name, cfg: { ...STEP_META[type].defaults, ...cfg } });

export const TEMPLATES: { name: string; make: () => Omit<Workflow, "id" | "runs"> }[] = [
  {
    name: "Reinicio con avisos",
    make: () => ({ name: "Reinicio con avisos", on: true, trigger: { kind: "times", times: ["04:00"], days: [] }, stages: [[S("message", "Aviso", { text: "El servidor se reinicia en 5 minutos" })], [S("wait", "Esperar", { amount: 5, unit: "min" })], [S("save", "Guardar mundo")], [S("restart", "Reiniciar")]] }),
  },
  { name: "Respaldo", make: () => ({ name: "Respaldo", on: true, trigger: { kind: "interval", every: 6, unit: "h", from: "00:00" }, stages: [[S("backup", "Respaldo", { profile: "worlds" })]] }) },
  { name: "Mensaje periódico", make: () => ({ name: "Mensaje periódico", on: true, trigger: { kind: "interval", every: 30, unit: "min", from: "00:00" }, stages: [[S("message", "Mensaje", { text: "Únete a nuestro Discord" })]] }) },
  { name: "En blanco", make: () => ({ name: "Nuevo workflow", on: true, trigger: { kind: "manual" }, stages: [] }) },
];
