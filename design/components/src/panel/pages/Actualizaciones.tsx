import { AlertDialog, Button, Input, Label, Spinner, TextField, toast } from "@heroui/react";
import { IconAlertTriangle, IconArrowBackUp, IconCheck, IconCopy, IconExternalLink, IconX } from "@tabler/icons-react";
import { AnimatePresence, motion } from "motion/react";
import { useCallback, useEffect, useRef, useState } from "react";
import { EASE } from "../../ui";
import { api, messageOf } from "../api";
import { hasTwofa, useMe } from "../auth";
import { Toggle } from "../common";
import { navigate } from "../router";
import { CodeField } from "./Cuenta";

type Info = { version: string; build: number; commit?: string; date?: string };
type Asset = { name: string; url: string; size: number; sha256: string };
type Change = { type: string; text: string; pr?: number };
type Check = { name: string; status: "ok" | "warn" | "fail" | "skipped"; summary: string; url?: string; report?: string };
type Manifest = Info & {
  channel: string;
  releaseUrl: string;
  runUrl?: string;
  attestation?: string;
  breaking?: string[];
  changes: Change[];
  notes?: string;
  assets: Record<string, Asset>;
  checks?: Check[];
};
type Step = { key: string; label: string; state: "pending" | "running" | "ok" | "failed" | "skipped"; detail?: string; frac?: number };
type Status = { id: string; kind: "update" | "rollback"; from: Info; to: Info; steps: Step[]; done: boolean; ok: boolean; error?: string; started: number; finished?: number };
type Entry = { id: string; kind: "update" | "rollback"; from: Info; to: Info; ok: boolean; error?: string; by?: string; at: number; backup?: string; canRollback: boolean; manifest?: Manifest };
type View = {
  current: Info;
  dev: boolean;
  auto: boolean;
  last?: { checked: number; manifest?: Manifest; available: boolean; error?: string };
  progress?: Status;
  running: boolean;
  history: Entry[];
  helper: boolean;
  repo: string;
};

const fmtInfo = (i: Info) => (i.build ? `${i.version} · compilación ${i.build}` : i.version);
const fmtDate = (ms: number) => new Date(ms).toLocaleString("es", { dateStyle: "medium", timeStyle: "short" });
const ago = (ms: number) => {
  const m = Math.round((Date.now() - ms) / 60000);
  if (m < 1) return "hace un momento";
  if (m < 60) return `hace ${m} min`;
  const h = Math.round(m / 60);
  return h < 24 ? `hace ${h} h` : fmtDate(ms);
};

const CHANGE: Record<string, string> = { breaking: "Incompatible", security: "Seguridad", feature: "Nuevo", fix: "Corrección", perf: "Rendimiento", other: "Otros" };
const ORDER = ["breaking", "security", "feature", "fix", "perf", "other"];

function Row({ title, desc, children }: { title: React.ReactNode; desc?: React.ReactNode; children?: React.ReactNode }) {
  return (
    <div className="flex min-h-[68px] items-center justify-between gap-8 border-b border-line px-5 py-3.5 last:border-b-0">
      <div className="min-w-0">
        <div className="text-[13.5px]">{title}</div>
        {desc && <div className="mt-0.5 text-xs text-subtle">{desc}</div>}
      </div>
      {children}
    </div>
  );
}

function arch(m: Manifest) {
  // El de esta máquina no se sabe desde el navegador: amd64 es el habitual; se muestran todos.
  return Object.entries(m.assets).sort(([a], [b]) => a.localeCompare(b));
}

function Sha({ a }: { a: Asset }) {
  return (
    <div className="flex items-center gap-2">
      <span className="w-[88px] shrink-0 text-xs text-subtle">{a.name.replace(/^ultraconsole-/, "")}</span>
      <code className="min-w-0 flex-1 truncate font-mono text-[11.5px] text-muted" title={a.sha256}>
        {a.sha256}
      </code>
      <button
        aria-label="Copiar SHA-256"
        onClick={() => (navigator.clipboard?.writeText(a.sha256), toast.success("SHA-256 copiado"))}
        className="rounded-md p-1 text-subtle transition-colors hover:bg-[#1c1c1c] hover:text-foreground"
      >
        <IconCopy className="size-3.5" />
      </button>
    </div>
  );
}

const CHECK_ICON = {
  ok: <IconCheck className="size-3.5 text-success" />,
  warn: <IconAlertTriangle className="size-3.5 text-warning" />,
  fail: <IconX className="size-3.5 text-danger" />,
  skipped: <span className="size-3.5 text-center text-subtle">–</span>,
};

/** Notas, integridad y revisiones de una versión. */
function Release({ m }: { m: Manifest }) {
  const groups = ORDER.map((t) => [t, m.changes.filter((c) => (ORDER.includes(c.type) ? c.type : "other") === t)] as const).filter(([, l]) => l.length);
  return (
    <div className="flex flex-col gap-5 border-b border-line px-5 py-4 text-[13px] last:border-b-0">
      {!!m.breaking?.length && (
        <div className="rounded-lg border border-warning/30 bg-warning/5 px-3.5 py-3">
          <p className="flex items-center gap-2 font-medium text-warning">
            <IconAlertTriangle className="size-4" />
            Cambios incompatibles
          </p>
          <ul className="mt-1.5 list-disc space-y-0.5 pl-5 text-muted">
            {m.breaking.map((b) => (
              <li key={b}>{b}</li>
            ))}
          </ul>
          <p className="mt-2 text-xs text-subtle">Esta versión no se instala sola aunque las actualizaciones automáticas estén activas.</p>
        </div>
      )}
      {m.notes && <p className="whitespace-pre-line text-muted">{m.notes}</p>}
      {groups.map(([t, list]) => (
        <div key={t}>
          <p className="mb-1 text-xs text-subtle">{CHANGE[t]}</p>
          <ul className="list-disc space-y-0.5 pl-5 text-muted">
            {list.map((c, i) => (
              <li key={i}>
                {c.text}
                {c.pr ? (
                  <a className="ml-1.5 text-subtle hover:text-foreground" href={`${m.releaseUrl.replace(/\/releases\/.*$/, "")}/pull/${c.pr}`} target="_blank" rel="noreferrer">
                    #{c.pr}
                  </a>
                ) : null}
              </li>
            ))}
          </ul>
        </div>
      ))}
      <div>
        <p className="mb-1.5 text-xs text-subtle">Integridad</p>
        <p className="mb-2 flex items-center gap-2 text-muted">
          <IconCheck className="size-3.5 text-success" />
          Manifiesto firmado con Ed25519 y verificado con la clave incluida en este panel
        </p>
        <div className="flex flex-col gap-1">
          {arch(m).map(([k, a]) => (
            <Sha key={k} a={a} />
          ))}
        </div>
        <p className="mt-2 text-xs text-subtle">El SHA-256 de cada binario se vuelve a comprobar antes de instalarlo, primero aquí y después como root.</p>
      </div>
      {!!m.checks?.length && (
        <div>
          <p className="mb-1.5 text-xs text-subtle">Revisiones del build</p>
          <ul className="flex flex-col gap-1.5">
            {m.checks.map((c) => (
              <li key={c.name} className="flex items-start gap-2">
                <span className="mt-0.5 grid size-3.5 shrink-0 place-items-center">{CHECK_ICON[c.status] ?? CHECK_ICON.skipped}</span>
                <span className="min-w-0 text-muted">
                  <span className="text-foreground">{c.name}</span> · {c.summary}
                  {c.url && (
                    <a className="ml-1.5 inline-flex items-center gap-0.5 text-subtle hover:text-foreground" href={c.url} target="_blank" rel="noreferrer">
                      informe <IconExternalLink className="size-3" />
                    </a>
                  )}
                </span>
              </li>
            ))}
          </ul>
        </div>
      )}
      <div className="flex flex-wrap gap-x-5 gap-y-1 text-xs">
        <a className="inline-flex items-center gap-1 text-muted hover:text-foreground" href={m.releaseUrl} target="_blank" rel="noreferrer">
          Release en GitHub <IconExternalLink className="size-3" />
        </a>
        {m.runUrl && (
          <a className="inline-flex items-center gap-1 text-muted hover:text-foreground" href={m.runUrl} target="_blank" rel="noreferrer">
            Build de GitHub Actions <IconExternalLink className="size-3" />
          </a>
        )}
        {m.attestation && (
          <a className="inline-flex items-center gap-1 text-muted hover:text-foreground" href={m.attestation} target="_blank" rel="noreferrer">
            Atestación de origen <IconExternalLink className="size-3" />
          </a>
        )}
        {m.commit && <span className="font-mono text-subtle">{m.commit.slice(0, 10)}</span>}
      </div>
    </div>
  );
}

function StepIcon({ s }: { s: Step["state"] }) {
  if (s === "running") return <Spinner size="sm" />;
  if (s === "ok") return <IconCheck className="size-4 text-success" />;
  if (s === "failed") return <IconX className="size-4 text-danger" />;
  return <span className="size-1.5 rounded-full bg-[#3a3a3a]" />;
}

function Progress({ p, current }: { p: Status; current: Info }) {
  const title = p.kind === "rollback" ? `Volviendo a ${fmtInfo(p.to)}` : `Instalando ${fmtInfo(p.to)}`;
  const done = p.done && p.ok;
  return (
    <div className="border-b border-line px-5 py-4 last:border-b-0">
      <p className="text-[13.5px]">{p.done ? (p.ok ? (p.kind === "rollback" ? `Se volvió a ${fmtInfo(p.to)}` : `${fmtInfo(p.to)} instalada`) : "La actualización no se completó") : title}</p>
      {p.done && p.error && <p className="mt-0.5 text-xs text-danger">{p.error}</p>}
      {done && p.to.version === current.version && p.to.build === current.build && <p className="mt-0.5 text-xs text-subtle">El panel ya corre con esta versión.</p>}
      <ul className="mt-3 flex flex-col gap-2">
        {p.steps.map((s) => (
          <li key={s.key} className="flex items-center gap-3 text-[13px]">
            <span className="grid size-4 place-items-center">
              <StepIcon s={s.state} />
            </span>
            <span className={s.state === "pending" ? "text-subtle" : "text-muted"}>{s.label}</span>
            {s.detail && <span className="truncate text-xs text-subtle">{s.detail}</span>}
            {s.key === "download" && s.state === "running" && !!s.frac && (
              <span className="ml-auto h-1 w-28 overflow-hidden rounded-full bg-[#222]">
                <motion.span className="block h-full bg-accent" animate={{ width: `${Math.round(s.frac * 100)}%` }} transition={{ duration: 0.3 }} />
              </span>
            )}
          </li>
        ))}
      </ul>
    </div>
  );
}

function RollbackDialog({ entry, onClose, onStarted }: { entry: Entry | null; onClose: () => void; onStarted: () => void }) {
  const [pw, setPw] = useState("");
  const [code, setCode] = useState("");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const close = () => {
    if (busy) return;
    setPw("");
    setCode("");
    setErr("");
    onClose();
  };
  const go = async () => {
    if (!entry) return;
    setBusy(true);
    setErr("");
    try {
      await api.post("/api/panel/updates/rollback", { id: entry.backup, password: pw, code });
      setBusy(false);
      setPw("");
      setCode("");
      onClose();
      onStarted();
    } catch (e) {
      setErr(messageOf(e));
      setBusy(false);
    }
  };
  return (
    <AlertDialog.Backdrop isOpen={!!entry} onOpenChange={(v) => !v && close()}>
      <AlertDialog.Container>
        <AlertDialog.Dialog className="sm:max-w-[500px]">
          <AlertDialog.Header>
            <AlertDialog.Icon status="warning" />
            <AlertDialog.Heading>Volver a {entry && fmtInfo(entry.from)}</AlertDialog.Heading>
          </AlertDialog.Header>
          <AlertDialog.Body className="flex flex-col gap-4">
            <div className="text-[13px] text-muted">
              <p>No es lo recomendado y corre por tu cuenta. Las versiones anteriores pueden tener fallos de seguridad ya corregidos.</p>
              <p className="mt-2">
                Se restauran el binario, la configuración y la base de datos tal como estaban el {entry && fmtDate(entry.at)}. Lo que cambió en el panel desde entonces (cuentas, roles, ajustes) se pierde. Los servidores
                de Minecraft y sus archivos no se tocan.
              </p>
              <p className="mt-2">Antes se respalda el estado actual, así que también se puede deshacer. Con las actualizaciones automáticas activas, la versión nueva se volverá a instalar.</p>
            </div>
            <TextField value={pw} onChange={(v) => (setPw(v), setErr(""))} type="password" isDisabled={busy}>
              <Label>Tu contraseña</Label>
              <Input autoComplete="current-password" />
            </TextField>
            <div className="flex flex-col gap-1.5">
              <p className="text-[13px] text-muted">Código de tu app de autenticación</p>
              <CodeField value={code} onChange={(v) => (setCode(v), setErr(""))} invalid={!!err} disabled={busy} />
            </div>
            {err && <p className="text-[13px] text-danger">{err}</p>}
          </AlertDialog.Body>
          <AlertDialog.Footer>
            <Button variant="secondary" isDisabled={busy} onPress={close}>
              Cancelar
            </Button>
            <Button variant="danger" isPending={busy} isDisabled={!pw || code.length !== 6} onPress={() => void go()}>
              {({ isPending }) => (
                <>
                  {isPending && <Spinner color="current" size="sm" />}
                  {isPending ? "Volviendo…" : "Volver a esta versión"}
                </>
              )}
            </Button>
          </AlertDialog.Footer>
        </AlertDialog.Dialog>
      </AlertDialog.Container>
    </AlertDialog.Backdrop>
  );
}

/** Ajustes del panel → Actualizaciones. */
export function Updates() {
  const me = useMe();
  const twofa = hasTwofa(me);
  const [v, setV] = useState<View | null>(null);
  const [checking, setChecking] = useState(false);
  const [starting, setStarting] = useState(false);
  const [notes, setNotes] = useState(false);
  const [back, setBack] = useState<Entry | null>(null);
  const [showHistory, setShowHistory] = useState(false);
  const [watch, setWatch] = useState(false);
  const fails = useRef(0);

  const load = useCallback(async () => {
    try {
      const r = await api.get<View>("/api/panel/updates");
      fails.current = 0;
      setV(r);
      return r;
    } catch {
      // Durante el reinicio el panel no responde unos segundos.
      fails.current++;
      return null;
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  // Mientras se instala, se sigue el progreso (también a través del reinicio del panel).
  const live = watch || !!v?.running || (!!v?.progress && !v.progress.done);
  useEffect(() => {
    if (!live) return;
    const t = setInterval(async () => {
      const r = await load();
      if (r && r.progress?.done && !r.running) {
        setWatch(false);
        if (r.progress.ok) toast.success(r.progress.kind === "rollback" ? `Se volvió a ${fmtInfo(r.progress.to)}` : `UltraConsole ${fmtInfo(r.progress.to)} instalada`);
        else toast.danger("La actualización no se completó", { description: r.progress.error, timeout: 0 });
      }
      if (fails.current > 90) setWatch(false);
    }, 1500);
    return () => clearInterval(t);
  }, [live, load]);

  if (!v) {
    return (
      <div className="grid h-[68px] place-items-center">
        <Spinner size="sm" />
      </div>
    );
  }

  const check = async () => {
    setChecking(true);
    try {
      await api.post("/api/panel/updates/check");
      await load();
    } catch (e) {
      toast.danger("No se pudo buscar", { description: messageOf(e) });
    }
    setChecking(false);
  };

  const install = async () => {
    setStarting(true);
    try {
      await api.post("/api/panel/updates/install");
      setWatch(true);
      await load();
    } catch (e) {
      toast.danger("No se pudo iniciar la actualización", { description: messageOf(e) });
    }
    setStarting(false);
  };

  const setAuto = async (on: boolean) => {
    setV({ ...v, auto: on });
    try {
      await api.post("/api/panel/updates/auto", { on });
      toast.success(on ? "Actualizaciones automáticas activadas" : "Solo se avisará de las versiones nuevas");
    } catch (e) {
      setV({ ...v, auto: !on });
      toast.danger("No se pudo guardar", { description: messageOf(e) });
    }
  };

  const last = v.last;
  const m = last?.manifest;
  const busy = live || starting;
  const recent = v.progress && (!v.progress.done || Date.now() - (v.progress.finished ?? 0) < 10 * 60_000);
  const history = showHistory ? v.history : v.history.slice(0, 5);

  let status: React.ReactNode;
  if (last?.available && m) {
    status = (
      <Row
        title={
          <span className="flex items-center gap-2">
            UltraConsole {fmtInfo(m)} disponible
            {!!m.breaking?.length && (
              <span className="inline-flex items-center gap-1 text-xs text-warning">
                <IconAlertTriangle className="size-3.5" />
                cambios incompatibles
              </span>
            )}
          </span>
        }
        desc={`Publicada el ${m.date ? fmtDate(Date.parse(m.date)) : "—"} · tienes ${fmtInfo(v.current)}`}
      >
        <div className="flex shrink-0 gap-2">
          <Button size="sm" variant="secondary" onPress={() => setNotes((x) => !x)}>
            {notes ? "Ocultar notas" : "Ver notas"}
          </Button>
          <Button size="sm" isPending={starting} isDisabled={busy || !v.helper} onPress={() => void install()}>
            {({ isPending }) => (
              <>
                {isPending && <Spinner color="current" size="sm" />}
                Instalar
              </>
            )}
          </Button>
        </div>
      </Row>
    );
  } else if (last?.error && !m) {
    status = <Row title="No se pudo comprobar" desc={`${last.error} · ${ago(last.checked)}`} />;
  } else {
    status = (
      <Row
        title={last ? "Tienes la última versión estable" : "Todavía no se buscaron versiones"}
        desc={last ? `Última comprobación ${ago(last.checked)}${last.error ? ` · la última falló: ${last.error}` : ""}` : "El panel revisa cada 6 horas."}
      >
        {m && (
          <Button size="sm" variant="secondary" onPress={() => setNotes((x) => !x)}>
            {notes ? "Ocultar notas" : "Notas de esta versión"}
          </Button>
        )}
      </Row>
    );
  }

  return (
    <>
      <Row
        title={`Versión ${fmtInfo(v.current)}`}
        desc={
          v.dev
            ? "Compilación de desarrollo: no se actualiza sola. Instalar una versión publicada la reemplaza."
            : [v.current.commit && `commit ${v.current.commit.slice(0, 10)}`, v.current.date && `compilada el ${fmtDate(Date.parse(v.current.date))}`].filter(Boolean).join(" · ") || undefined
        }
      >
        <Button size="sm" variant="secondary" isPending={checking} isDisabled={busy} onPress={() => void check()}>
          {({ isPending }) => (
            <>
              {isPending && <Spinner color="current" size="sm" />}
              Buscar ahora
            </>
          )}
        </Button>
      </Row>
      {status}
      <AnimatePresence initial={false}>
        {notes && m && (
          <motion.div initial={{ height: 0, opacity: 0 }} animate={{ height: "auto", opacity: 1 }} exit={{ height: 0, opacity: 0 }} transition={{ duration: 0.22, ease: EASE }} className="overflow-hidden">
            <Release m={m} />
          </motion.div>
        )}
      </AnimatePresence>
      {!v.helper && (
        <Row
          title={<span className="text-warning">Falta el ayudante root</span>}
          desc={
            <>
              Instalar versiones desde aquí lo necesita. En la máquina del panel: <code className="font-mono">sudo ultraconsole update</code>
            </>
          }
        />
      )}
      {recent && v.progress && <Progress p={v.progress} current={v.current} />}
      <Row title="Instalar versiones nuevas automáticamente" desc="Se verifican la firma y el SHA-256 y se respalda el panel antes de instalar. Si no arranca, vuelve solo a la versión anterior. Las que traen cambios incompatibles siempre esperan a que las instales tú.">
        <Toggle on={v.auto} onChange={(on) => void setAuto(on)} label="Actualizaciones automáticas" disabled={busy} />
      </Row>
      {v.history.length > 0 && (
        <div className="px-5 py-4">
          <p className="mb-2 text-xs text-subtle">Historial</p>
          <ul className="flex flex-col">
            {history.map((e) => (
              <li key={e.id} className="flex items-center justify-between gap-6 border-b border-line py-2.5 text-[13px] last:border-b-0">
                <div className="min-w-0">
                  <p className={e.ok ? "" : "text-danger"}>
                    {e.kind === "rollback" ? "Vuelta atrás" : "Actualización"}: {fmtInfo(e.from)} → {fmtInfo(e.to)}
                    {!e.ok && " · falló"}
                  </p>
                  <p className="mt-0.5 truncate text-xs text-subtle">
                    {fmtDate(e.at)}
                    {e.by && ` · ${e.by}`}
                    {e.error && ` · ${e.error}`}
                  </p>
                </div>
                {e.canRollback && (
                  <Button size="sm" variant="ghost" isDisabled={busy || !v.helper} onPress={() => (twofa ? setBack(e) : navigate("/cuenta/seguridad"))}>
                    <IconArrowBackUp className="size-3.5" />
                    {twofa ? `Volver a ${e.from.version}${e.from.build ? `+${e.from.build}` : ""}` : "Activa 2FA para volver"}
                  </Button>
                )}
              </li>
            ))}
          </ul>
          {v.history.length > 5 && (
            <button className="mt-2 text-xs text-subtle hover:text-foreground" onClick={() => setShowHistory((x) => !x)}>
              {showHistory ? "Ver menos" : `Ver las ${v.history.length}`}
            </button>
          )}
        </div>
      )}
      <RollbackDialog entry={back} onClose={() => setBack(null)} onStarted={() => (setWatch(true), void load())} />
    </>
  );
}
