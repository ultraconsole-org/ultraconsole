import { Button, FieldError, Input, InputOTP, Label, Modal, Spinner, TextField, toast } from "@heroui/react";
import { IconAlertTriangle, IconCircleCheck, IconCircleX, IconDeviceDesktop, IconDeviceMobile, IconShieldCheck, IconShieldLock } from "@tabler/icons-react";
import { AnimatePresence, motion } from "motion/react";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { EASE, PixelAvatar } from "../../ui";
import { Dot, Page, PageHeader, Panel, Toggle, stagger } from "../common";
import { useServer } from "../server";
import { ApiError, messageOf } from "../api";
import {
  changeEmail,
  changePassword,
  closeOtherSessions,
  closeSession,
  disableTwofa,
  hasTwofa,
  listSessions,
  recentLogins,
  regenerateCodes,
  rename,
  startTwofa,
  useMe,
  type SessionEntry,
  type TwofaKey,
} from "../auth";
import { getServers } from "../servers";
import { RecoveryCodes, TwofaSetup } from "../twofa";

function rel(t: number) {
  const m = Math.round((Date.now() - t) / 60000);
  if (m < 1) return "ahora";
  if (m < 60) return `hace ${m} min`;
  if (m < 1440) return `hace ${Math.round(m / 60)} h`;
  const d = Math.round(m / 1440);
  return d === 1 ? "ayer" : `hace ${d} días`;
}
const date = (t: number) => new Date(t).toLocaleDateString("es-MX", { day: "numeric", month: "short", year: "numeric" });

/** Datos que se leen del servidor al abrir la página, con su estado de carga y error. */
function useRemote<T>(load: () => Promise<T>) {
  const [state, setState] = useState<{ data: T | null; error: string | null }>({ data: null, error: null });
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    let live = true;
    load().then(
      (data) => live && setState({ data, error: null }),
      (e) => live && setState((s) => ({ ...s, error: messageOf(e) })),
    );
    return () => {
      live = false;
    };
  }, [load, attempt]);
  return {
    ...state,
    reload: () => (setState((s) => ({ ...s, error: null })), setAttempt((n) => n + 1)),
    setData: (data: T) => setState({ data, error: null }),
  };
}

/** Un código de 6 dígitos que el servidor rechazó se borra para escribirlo de nuevo; otros errores lo conservan. */
const isCodeError = (e: unknown) => e instanceof ApiError && e.code === "bad_code";

/** Fila de ajuste de cuenta: título y descripción a la izquierda, acción a la derecha. */
function Row({ title, desc, icon, children }: { title: ReactNode; desc?: ReactNode; icon?: ReactNode; children?: ReactNode }) {
  return (
    <div className="flex items-center gap-4 border-b border-line px-5 py-4 last:border-b-0">
      {icon && <span className="shrink-0 self-start pt-0.5">{icon}</span>}
      <div className="min-w-0 flex-1">
        <p className="text-[13.5px] font-medium">{title}</p>
        {desc && <p className="mt-0.5 text-[13px] text-muted">{desc}</p>}
      </div>
      {children && <div className="flex shrink-0 items-center gap-2">{children}</div>}
    </div>
  );
}

function Busy({ busy, children }: { busy: boolean; children: ReactNode }) {
  return busy ? (
    <>
      <Spinner color="current" size="sm" /> {children}
    </>
  ) : (
    <>{children}</>
  );
}

/** Código de 6 dígitos para confirmar una acción sensible. */
export function CodeField({ value, onChange, invalid, disabled, onComplete }: { value: string; onChange: (v: string) => void; invalid?: boolean; disabled?: boolean; onComplete?: (v: string) => void }) {
  return (
    <InputOTP maxLength={6} value={value} onChange={(v) => onChange(v.replace(/\D/g, ""))} onComplete={onComplete} isInvalid={invalid} isDisabled={disabled} autoFocus inputMode="numeric" autoComplete="one-time-code" aria-label="Código de la app" className="w-full">
      <InputOTP.Group className="flex-1">
        {[0, 1, 2].map((i) => (
          <InputOTP.Slot key={i} index={i} className="h-11 flex-1 text-base" />
        ))}
      </InputOTP.Group>
      <InputOTP.Separator />
      <InputOTP.Group className="flex-1">
        {[3, 4, 5].map((i) => (
          <InputOTP.Slot key={i} index={i} className="h-11 flex-1 text-base" />
        ))}
      </InputOTP.Group>
    </InputOTP>
  );
}

/* ======================= Mi cuenta ======================= */

function EmailDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const me = useMe();
  const twofa = hasTwofa(me);
  const [email, setEmail] = useState("");
  const [pw, setPw] = useState("");
  const [code, setCode] = useState("");
  const [touched, setTouched] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const emailOk = /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email);
  const reset = () => (setEmail(""), setPw(""), setCode(""), setTouched(false), setErr(null));
  const save = async () => {
    setTouched(true);
    setErr(null);
    if (!emailOk || !pw || (twofa && code.length < 6)) return;
    if (email.trim().toLowerCase() === me?.email) return setErr("Es el mismo email que ya tienes.");
    setBusy(true);
    try {
      await changeEmail(email, pw, code);
      toast.success("Email actualizado", { description: `Desde ahora inicias sesión con ${email.trim().toLowerCase()}` });
      reset();
      onClose();
    } catch (e) {
      setErr(messageOf(e));
      if (isCodeError(e)) setCode("");
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal.Backdrop isOpen={open} onOpenChange={(v) => !v && !busy && (reset(), onClose())}>
      <Modal.Container>
        <Modal.Dialog className="sm:max-w-[420px]">
          <Modal.Header>
            <Modal.Heading>Cambiar email</Modal.Heading>
          </Modal.Header>
          <Modal.Body className="flex flex-col gap-4">
            <TextField value={email} onChange={(v) => (setEmail(v), setErr(null))} isInvalid={touched && !emailOk} type="email" autoFocus isDisabled={busy}>
              <Label>Email nuevo</Label>
              <Input placeholder="tu@correo.com" />
              <FieldError>{email ? "Ese email no es válido." : "Escribe el email nuevo."}</FieldError>
            </TextField>
            <TextField value={pw} onChange={(v) => (setPw(v), setErr(null))} isInvalid={touched && !pw} type="password" isDisabled={busy}>
              <Label>Contraseña actual</Label>
              <Input />
              <FieldError>Escribe tu contraseña.</FieldError>
            </TextField>
            {twofa && (
              <div className="flex flex-col gap-2">
                <span className="text-[13px] font-medium">Código de tu app</span>
                <CodeField value={code} onChange={(v) => (setCode(v), setErr(null))} invalid={touched && code.length < 6} disabled={busy} />
              </div>
            )}
            {err && <p className="text-[13px] text-danger">{err}</p>}
          </Modal.Body>
          <Modal.Footer>
            <Button variant="secondary" isDisabled={busy} onPress={() => (reset(), onClose())}>
              Cancelar
            </Button>
            <Button variant="primary" isPending={busy} onPress={save}>
              <Busy busy={busy}>{busy ? "Guardando" : "Cambiar email"}</Busy>
            </Button>
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}

function PasswordDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const [cur, setCur] = useState("");
  const [next, setNext] = useState("");
  const [again, setAgain] = useState("");
  const [touched, setTouched] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const weak = next.length > 0 && next.length < 10;
  const mismatch = again.length > 0 && again !== next;
  const reset = () => (setCur(""), setNext(""), setAgain(""), setTouched(false), setErr(null));
  const save = async () => {
    setTouched(true);
    setErr(null);
    if (!cur || next.length < 10 || again !== next) return;
    if (next === cur) return setErr("La nueva tiene que ser distinta a la actual.");
    setBusy(true);
    try {
      const others = await changePassword(cur, next);
      toast.success("Contraseña cambiada", { description: others ? `Se cerraron ${others === 1 ? "la otra sesión" : `las otras ${others} sesiones`}` : undefined });
      reset();
      onClose();
    } catch (e) {
      setErr(messageOf(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal.Backdrop isOpen={open} onOpenChange={(v) => !v && !busy && (reset(), onClose())}>
      <Modal.Container>
        <Modal.Dialog className="sm:max-w-[420px]">
          <Modal.Header>
            <Modal.Heading>Cambiar contraseña</Modal.Heading>
          </Modal.Header>
          <Modal.Body className="flex flex-col gap-4">
            <TextField value={cur} onChange={(v) => (setCur(v), setErr(null))} isInvalid={touched && !cur} type="password" autoFocus isDisabled={busy} autoComplete="current-password">
              <Label>Contraseña actual</Label>
              <Input />
              <FieldError>Escribe tu contraseña actual.</FieldError>
            </TextField>
            <TextField value={next} onChange={(v) => (setNext(v), setErr(null))} isInvalid={(touched && next.length < 10) || weak} type="password" isDisabled={busy} autoComplete="new-password">
              <Label>Nueva</Label>
              <Input />
              <FieldError>Al menos 10 caracteres.</FieldError>
            </TextField>
            <TextField value={again} onChange={(v) => (setAgain(v), setErr(null))} isInvalid={(touched && again !== next) || mismatch} type="password" isDisabled={busy} autoComplete="new-password">
              <Label>Repite la nueva</Label>
              <Input />
              <FieldError>No coincide.</FieldError>
            </TextField>
            <p className="text-xs text-subtle">Las demás sesiones abiertas se cierran al cambiarla.</p>
            {err && <p className="text-[13px] text-danger">{err}</p>}
          </Modal.Body>
          <Modal.Footer>
            <Button variant="secondary" isDisabled={busy} onPress={() => (reset(), onClose())}>
              Cancelar
            </Button>
            <Button variant="primary" isPending={busy} onPress={save}>
              <Busy busy={busy}>{busy ? "Guardando" : "Cambiar contraseña"}</Busy>
            </Button>
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}

export function MiCuenta() {
  const me = useMe();
  const current = me?.name ?? "";
  const [name, setName] = useState(current);
  const [saving, setSaving] = useState(false);
  const [emailOpen, setEmailOpen] = useState(false);
  const [pwOpen, setPwOpen] = useState(false);
  const dirty = name.trim() !== current;
  const nameErr = !name.trim() ? "Escribe un nombre." : name.trim().length > 80 ? "Hasta 80 caracteres." : null;
  const saveName = async () => {
    if (nameErr) return;
    setSaving(true);
    try {
      await rename(name.trim());
      setName(name.trim());
      toast.success("Nombre guardado");
    } catch (e) {
      toast.danger("No se guardó el nombre", { description: messageOf(e) });
    } finally {
      setSaving(false);
    }
  };
  return (
    <Page>
      <div className="flex w-full max-w-[760px] flex-col gap-5">
        <PageHeader
          title="Mi cuenta"
          meta={
            <>
              <span>{me?.role}</span>
              <Dot />
              <span>
                {getServers().length} {getServers().length === 1 ? "servidor" : "servidores"}
              </span>
            </>
          }
        />
        <motion.div variants={stagger.item}>
          <Panel title="Perfil" bodyClass="p-0">
            <div className="flex items-center gap-4 border-b border-line px-5 py-4">
              <PixelAvatar seed="propietario" size={44} />
              <form
                onSubmit={(e) => {
                  e.preventDefault();
                  if (dirty) saveName();
                }}
                className="flex flex-1 items-start gap-2"
              >
                <TextField aria-label="Nombre" value={name} onChange={setName} isInvalid={!!nameErr} isDisabled={saving} className="max-w-72 flex-1">
                  <Input />
                  <FieldError>{nameErr}</FieldError>
                </TextField>
                <AnimatePresence initial={false}>
                  {dirty && (
                    <motion.span initial={{ opacity: 0, x: -4 }} animate={{ opacity: 1, x: 0 }} exit={{ opacity: 0 }} transition={{ duration: 0.15, ease: EASE }} className="flex gap-2">
                      <Button type="submit" variant="primary" isPending={saving}>
                        <Busy busy={saving}>Guardar</Busy>
                      </Button>
                      <Button variant="ghost" isDisabled={saving} onPress={() => setName(current)}>
                        Descartar
                      </Button>
                    </motion.span>
                  )}
                </AnimatePresence>
              </form>
            </div>
            <Row title="Email" desc={me?.email}>
              <Button size="sm" variant="secondary" onPress={() => setEmailOpen(true)}>
                Cambiar
              </Button>
            </Row>
            <Row title="Rol" desc={me?.owner ? "Propietario · puede administrar servidores, usuarios y el panel" : me?.role} />
          </Panel>
        </motion.div>
        <motion.div variants={stagger.item}>
          <Panel title="Contraseña" bodyClass="p-0">
            <Row title="Contraseña" desc={me?.passwordAt ? `Cambiada ${rel(me.passwordAt)}` : undefined}>
              <Button size="sm" variant="secondary" onPress={() => setPwOpen(true)}>
                Cambiar
              </Button>
            </Row>
          </Panel>
        </motion.div>
        <motion.div variants={stagger.item}>
          <Panel title="Preferencias" bodyClass="p-0">
            <DesktopNotif />
          </Panel>
        </motion.div>
      </div>
      <EmailDialog open={emailOpen} onClose={() => setEmailOpen(false)} />
      <PasswordDialog open={pwOpen} onClose={() => setPwOpen(false)} />
    </Page>
  );
}

type Perm = NotificationPermission | "unsupported";
const notifPerm = (): Perm => ("Notification" in window ? Notification.permission : "unsupported");

/** Avisos de escritorio de este navegador, con la pestaña en segundo plano. */
function DesktopNotif() {
  const { browserNotif, setBrowserNotif } = useServer();
  const [p, setP] = useState<Perm>(notifPerm);
  const on = browserNotif && p === "granted";
  const turn = async (v: boolean) => {
    if (!v) return setBrowserNotif(false);
    if (p === "default") {
      const r = await Notification.requestPermission();
      setP(r);
      setBrowserNotif(r === "granted");
    } else setBrowserNotif(p === "granted");
  };
  return (
    <Row
      title="Avisos de escritorio"
      desc={p === "unsupported" ? "Este navegador no los admite." : p === "denied" ? "Bloqueados en los permisos del sitio." : "Caídas, respaldos y workflows, cuando la pestaña no está a la vista. Con sonido."}
    >
      <Toggle label="Avisos de escritorio" on={on} onChange={(v) => void turn(v)} />
    </Row>
  );
}

/* ======================= Seguridad ======================= */

type Flow = null | "enable" | "phone" | "codes" | "disable";
const FLOW_TITLE: Record<Exclude<Flow, null>, string> = {
  enable: "Activar verificación en dos pasos",
  phone: "Cambiar de teléfono",
  codes: "Códigos de recuperación nuevos",
  disable: "Desactivar verificación en dos pasos",
};

/** Cada acción sobre el 2FA, en un diálogo. Las que lo cambian piden antes un código vigente, que valida el servidor. */
function TwofaFlow({ flow, onClose }: { flow: Flow; onClose: () => void }) {
  const me = useMe();
  const last = useRef<Exclude<Flow, null>>("enable");
  if (flow) last.current = flow;
  const f = last.current;
  const [stage, setStage] = useState<"gate" | "go">("gate");
  const [code, setCode] = useState("");
  const [err, setErr] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [codes, setCodes] = useState<string[]>([]);
  const [key, setKey] = useState<TwofaKey | undefined>();
  const needsGate = f !== "enable";
  const close = () => {
    onClose();
    setTimeout(() => (setStage("gate"), setCode(""), setErr(null), setCodes([]), setKey(undefined)), 250);
  };
  // Lo que hace el código de la puerta en cada caso: el servidor lo comprueba y ejecuta en la misma llamada.
  const gate = async (v: string) => {
    if (f === "disable") {
      await disableTwofa(v);
      toast.warning("Verificación en dos pasos desactivada", { description: "Para iniciar sesión solo se pedirá tu contraseña" });
      return close();
    }
    if (f === "codes") setCodes(await regenerateCodes(v));
    if (f === "phone") setKey(await startTwofa(v));
    setStage("go");
  };
  const verify = async (v = code) => {
    if (v.length < 6) return setErr("Escribe los 6 dígitos.");
    setBusy(true);
    setErr(null);
    try {
      await gate(v);
    } catch (e) {
      setErr(isCodeError(e) ? "Código incorrecto." : messageOf(e));
      setCode("");
    } finally {
      setBusy(false);
    }
  };
  const dismissable = !busy && !(stage === "go" && (f === "codes" || f === "phone"));
  return (
    <Modal.Backdrop isOpen={!!flow} onOpenChange={(v) => !v && dismissable && close()} isDismissable={dismissable}>
      <Modal.Container>
        <Modal.Dialog className="sm:max-w-[440px]">
          {needsGate && stage === "gate" ? (
            <>
              <Modal.Header>
                <Modal.Heading>{FLOW_TITLE[f]}</Modal.Heading>
              </Modal.Header>
              <Modal.Body className="flex flex-col gap-4">
                <p className="text-[13px] text-muted">
                  {f === "disable"
                    ? "Para confirmar, escribe el código de tu app. A partir de ese momento, para iniciar sesión solo se pedirá tu contraseña."
                    : f === "phone"
                      ? "Escribe el código del teléfono que tienes enlazado ahora. Al terminar, ese deja de servir."
                      : "Escribe el código de tu app. Los códigos que guardaste antes dejan de servir."}
                </p>
                <CodeField value={code} onChange={(v) => (setCode(v), setErr(null))} invalid={!!err} disabled={busy} onComplete={(v) => verify(v)} />
                {err && <p className="text-[13px] text-danger">{err}</p>}
              </Modal.Body>
              <Modal.Footer>
                <Button variant="secondary" isDisabled={busy} onPress={close}>
                  Cancelar
                </Button>
                <Button variant={f === "disable" ? "danger" : "primary"} isPending={busy} onPress={() => verify()}>
                  <Busy busy={busy}>{f === "disable" ? "Desactivar" : f === "codes" ? "Generar códigos" : "Continuar"}</Busy>
                </Button>
              </Modal.Footer>
            </>
          ) : f === "codes" ? (
            <>
              <Modal.Header>
                <Modal.Heading>{FLOW_TITLE.codes}</Modal.Heading>
              </Modal.Header>
              <Modal.Body className="flex flex-col gap-4">
                <p className="text-[13px] text-muted">Los anteriores ya no sirven. Estos no se vuelven a mostrar.</p>
                <RecoveryCodes codes={codes} onDone={() => (toast.success("Códigos de recuperación nuevos guardados"), close())} />
              </Modal.Body>
            </>
          ) : (
            <Modal.Body className="py-6">
              <TwofaSetup
                email={me?.email ?? ""}
                initialKey={key}
                onCancel={close}
                onDone={() => {
                  toast.success(f === "phone" ? "Teléfono nuevo enlazado" : "Verificación en dos pasos activada", { description: "Se pedirá el código cada vez que inicies sesión" });
                  close();
                }}
              />
            </Modal.Body>
          )}
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}

function SessionRow({ s, onClose }: { s: SessionEntry; onClose: () => Promise<void> }) {
  const [busy, setBusy] = useState(false);
  const Icon = /iphone|android/i.test(s.device) ? IconDeviceMobile : IconDeviceDesktop;
  return (
    <motion.li layout initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0, height: 0 }} transition={{ duration: 0.2, ease: EASE }} className="flex items-center gap-4 border-b border-line px-5 py-3.5 last:border-b-0">
      <Icon className="size-5 shrink-0 text-subtle" />
      <div className="min-w-0 flex-1">
        <p className="text-[13.5px]">
          {s.device}
          {s.current && <span className="text-xs text-success"> · esta sesión</span>}
        </p>
        <p className="font-mono text-xs text-subtle">
          {s.ip} <span className="font-sans">· {s.current ? "activa ahora" : `última actividad ${rel(s.at)}`}</span>
        </p>
      </div>
      {!s.current && (
        <Button
          size="sm"
          variant="secondary"
          isPending={busy}
          onPress={async () => {
            setBusy(true);
            await onClose();
            setBusy(false);
          }}
        >
          <Busy busy={busy}>Cerrar</Busy>
        </Button>
      )}
    </motion.li>
  );
}

/** Fila de estado mientras una lista se carga o si falló. */
function ListState({ error, onRetry }: { error: string | null; onRetry: () => void }) {
  return (
    <div className="flex items-center gap-3 px-5 py-4 text-[13px] text-muted">
      {error ? (
        <>
          <span className="flex-1 text-danger">{error}</span>
          <Button size="sm" variant="secondary" onPress={onRetry}>
            Reintentar
          </Button>
        </>
      ) : (
        <>
          <Spinner size="sm" /> Cargando
        </>
      )}
    </div>
  );
}

export function Seguridad() {
  const me = useMe();
  const twofa = hasTwofa(me);
  const [flow, setFlow] = useState<Flow>(null);
  const [closingAll, setClosingAll] = useState(false);
  const sessions = useRemote(listSessions);
  const logins = useRemote(recentLogins);
  const list = sessions.data ?? [];
  const others = list.filter((s) => !s.current);
  const codesLeft = me?.codesLeft ?? 0;

  const closeOne = async (s: SessionEntry) => {
    try {
      await closeSession(s.id);
      sessions.setData(list.filter((x) => x.id !== s.id));
      toast.success("Sesión cerrada", { description: `${s.device} · ${s.ip}` });
    } catch (e) {
      toast.danger("No se cerró la sesión", { description: messageOf(e) });
      sessions.reload();
    }
  };
  const closeAll = async () => {
    setClosingAll(true);
    try {
      const closed = await closeOtherSessions();
      sessions.setData(list.filter((s) => s.current));
      toast.success(closed === 1 ? "Se cerró la otra sesión" : `Se cerraron ${closed} sesiones`);
    } catch (e) {
      toast.danger("No se cerraron las sesiones", { description: messageOf(e) });
    } finally {
      setClosingAll(false);
    }
  };

  return (
    <Page>
      <div className="flex w-full max-w-[760px] flex-col gap-5">
        <PageHeader
          title="Seguridad"
          meta={
            <>
              <span className={twofa ? "" : "text-warning"}>{twofa ? "Verificación en dos pasos activa" : "Sin verificación en dos pasos"}</span>
              {sessions.data && (
                <>
                  <Dot />
                  <span>
                    {list.length} {list.length === 1 ? "sesión abierta" : "sesiones abiertas"}
                  </span>
                </>
              )}
            </>
          }
        />

        <motion.div variants={stagger.item}>
          <Panel title="Verificación en dos pasos" bodyClass="p-0">
            {me && twofa ? (
              <>
                <Row icon={<IconShieldCheck className="size-5 text-success" />} title="App de autenticación" desc={<>Activa desde el {date(me.twofaSince)} · se pide al iniciar sesión</>}>
                  <Button size="sm" variant="secondary" onPress={() => setFlow("phone")}>
                    Cambiar de teléfono
                  </Button>
                </Row>
                <Row
                  title="Códigos de recuperación"
                  desc={
                    <span className={codesLeft <= 3 ? "text-warning" : ""}>
                      Quedan {codesLeft} de 10{codesLeft <= 3 ? " · genera nuevos antes de quedarte sin ninguno" : ""}
                    </span>
                  }
                >
                  <Button size="sm" variant="secondary" onPress={() => setFlow("codes")}>
                    Generar nuevos
                  </Button>
                </Row>
                <Row title="Desactivar" desc="Al desactivarla, para iniciar sesión solo se pedirá tu contraseña.">
                  <Button size="sm" variant="ghost" className="text-danger" onPress={() => setFlow("disable")}>
                    Desactivar
                  </Button>
                </Row>
              </>
            ) : (
              <div className="flex items-start gap-4 px-5 py-5">
                <span className="grid size-10 shrink-0 place-items-center rounded-lg border border-[#f2b72c]/30 bg-[#f2b72c]/[0.06] text-warning">
                  <IconShieldLock className="size-5" />
                </span>
                <div className="min-w-0 flex-1">
                  <p className="text-[13.5px] font-medium">
                    Desactivada
                  </p>
                  <p className="mt-1 text-[13px] text-muted">
                    Te pediremos un código de tu app de autenticación además de la contraseña.
                  </p>
                  <Button variant="primary" className="mt-4" onPress={() => setFlow("enable")}>
                    Activar verificación en dos pasos
                  </Button>
                </div>
              </div>
            )}
          </Panel>
        </motion.div>

        <motion.div variants={stagger.item}>
          <Panel
            title="Sesiones abiertas"
            bodyClass="p-0"
            action={
              others.length > 0 && (
                <Button
                  size="sm"
                  variant="ghost"
                  isPending={closingAll}
                  onPress={closeAll}
                >
                  <Busy busy={closingAll}>Cerrar las demás</Busy>
                </Button>
              )
            }
          >
            {sessions.data ? (
              <ul>
                <AnimatePresence initial={false}>
                  {list.map((s) => (
                    <SessionRow key={s.id} s={s} onClose={() => closeOne(s)} />
                  ))}
                </AnimatePresence>
              </ul>
            ) : (
              <ListState error={sessions.error} onRetry={sessions.reload} />
            )}
          </Panel>
        </motion.div>

        <motion.div variants={stagger.item}>
          <Panel title="Accesos recientes" bodyClass="p-0">
            {logins.data ? (
              <ul>
              {logins.data.map((l, i) => (
                <li key={`${l.at}-${i}`} className="flex items-center gap-4 border-b border-line px-5 py-3 text-[13px] last:border-b-0">
                  {l.ok ? <IconCircleCheck className="size-4 shrink-0 text-success" /> : <IconCircleX className="size-4 shrink-0 text-danger" />}
                  <span className={`w-60 shrink-0 truncate ${l.ok ? "" : "text-danger"}`}>{l.how}</span>
                  <span className="min-w-0 flex-1 truncate text-muted">
                    {l.where} · <span className="font-mono text-xs">{l.ip}</span>
                  </span>
                  <span className="shrink-0 text-xs text-subtle">{rel(l.at)}</span>
                </li>
              ))}
              </ul>
            ) : (
              <ListState error={logins.error} onRetry={logins.reload} />
            )}
          </Panel>
        </motion.div>
      </div>
      <TwofaFlow flow={flow} onClose={() => setFlow(null)} />
    </Page>
  );
}

/** Aviso en el Resumen mientras la cuenta no tenga 2FA. No se puede cerrar: desaparece al activarlo. */
export function TwofaNudge() {
  const me = useMe();
  const [open, setOpen] = useState(false);
  return (
    <>
      <AnimatePresence initial={false}>
        {me && !hasTwofa(me) && (
          <motion.div variants={stagger.item} exit={{ opacity: 0, height: 0 }} transition={{ duration: 0.25, ease: EASE }} className="shrink-0 overflow-hidden">
            <div className="flex items-center gap-3 rounded-lg border border-[#f2b72c]/25 bg-[#f2b72c]/[0.05] px-4 py-2.5 text-[13px]">
              <IconAlertTriangle className="size-4 shrink-0 text-warning" />
              <span className="min-w-0 flex-1 truncate">
                <span className="font-medium">Tu cuenta no tiene verificación en dos pasos</span>
                <span className="text-muted"> · actualmente solo está protegida por tu contraseña</span>
              </span>
              <button onClick={() => setOpen(true)} className="shrink-0 text-xs text-accent-text hover:underline">
                Activar
              </button>
            </div>
          </motion.div>
        )}
      </AnimatePresence>
      <TwofaFlow flow={open ? "enable" : null} onClose={() => setOpen(false)} />
    </>
  );
}

