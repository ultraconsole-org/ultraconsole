import { AlertDialog, Button, Dropdown, FieldError, Input, Label, ListBox, Modal, Select, Spinner, TextField, toast } from "@heroui/react";
import { IconCheck, IconCopy, IconDots, IconKey, IconLink, IconPlus, IconShieldOff, IconTrash, IconUserCog, IconUserOff, IconUserCheck, IconX } from "@tabler/icons-react";
import { AnimatePresence, motion } from "motion/react";
import { useRef, useState, type ReactNode } from "react";
import { EASE, PixelAvatar } from "../../ui";
import { Panel } from "../common";
import { ApiError, messageOf } from "../api";
import { hasTwofa, useMe } from "../auth";
import {
  addGrant,
  clearTwofa,
  getTeam,
  invite,
  inviteLink,
  liveGrants,
  meId,
  removeGrant,
  removeMember,
  requestReset,
  resendInvite,
  roleOf,
  setSuspended,
  useTeam,
  type Grant,
  type Member,
  type NewLink,
  type Proof,
} from "../team";
import { CodeField } from "./Cuenta";

const H = 3_600_000;
const D = 24 * H;

export function ago(t: number | null) {
  if (!t) return "Nunca";
  const m = Math.round((Date.now() - t) / 60000);
  if (m < 2) return "Ahora";
  if (m < 60) return `Hace ${m} min`;
  if (m < 1440) return `Hace ${Math.round(m / 60)} h`;
  const d = Math.round(m / 1440);
  return d === 1 ? "Ayer" : `Hace ${d} días`;
}
export function until(t: number) {
  const ms = t - Date.now();
  if (ms <= 0) return "vencido";
  const h = Math.round(ms / H);
  if (h < 24) return `vence en ${Math.max(1, h)} h`;
  const d = Math.round(ms / D);
  return `vence en ${d} ${d === 1 ? "día" : "días"}`;
}
const fmtDate = (t: number) => new Date(t).toLocaleDateString("es-MX", { day: "numeric", month: "short" });

/* ======================= Piezas ======================= */

export type Duration = { kind: "perm" | "1d" | "7d" | "30d" | "date"; date: string };
export const PERMANENT: Duration = { kind: "perm", date: "" };
export const untilOf = (d: Duration): number | null =>
  d.kind === "perm" ? null : d.kind === "date" ? (d.date ? new Date(`${d.date}T23:59`).getTime() : null) : Date.now() + { "1d": 1, "7d": 7, "30d": 30 }[d.kind] * D;
export const durationError = (d: Duration) => (d.kind === "date" && (!d.date || new Date(`${d.date}T23:59`).getTime() <= Date.now()) ? "Elige una fecha futura" : null);

export function DurationPick({ value, onChange, disabled }: { value: Duration; onChange: (d: Duration) => void; disabled?: boolean }) {
  const opts: [Duration["kind"], string][] = [
    ["perm", "Permanente"],
    ["1d", "1 día"],
    ["7d", "7 días"],
    ["30d", "30 días"],
    ["date", "Hasta…"],
  ];
  const err = durationError(value);
  return (
    <div className="flex flex-col gap-1.5">
      <div className="flex flex-wrap items-center gap-1.5" role="radiogroup" aria-label="Duración">
        {opts.map(([k, l]) => (
          <button
            key={k}
            type="button"
            role="radio"
            aria-checked={value.kind === k}
            disabled={disabled}
            onClick={() => onChange({ ...value, kind: k })}
            className={`h-8 rounded-md border px-2.5 text-[13px] transition-colors ${value.kind === k ? "border-accent/60 bg-[#0d1520] text-foreground" : "border-line text-muted hover:border-line-strong hover:text-foreground"}`}
          >
            {l}
          </button>
        ))}
        {value.kind === "date" && (
          <input
            type="date"
            aria-label="Fecha de vencimiento"
            value={value.date}
            min={new Date(Date.now() + D).toISOString().slice(0, 10)}
            onChange={(e) => onChange({ ...value, date: e.target.value })}
            disabled={disabled}
            className="h-8 rounded-md border border-line bg-surface px-2 text-[13px] [color-scheme:dark]"
          />
        )}
      </div>
      {err && value.kind === "date" && value.date && <p className="text-xs text-danger">{err}</p>}
    </div>
  );
}

function RoleSelect({ value, onChange, exclude = [], disabled }: { value: string; onChange: (id: string) => void; exclude?: string[]; disabled?: boolean }) {
  const team = useTeam();
  const roles = team.roles.filter((r) => !r.owner && !exclude.includes(r.id));
  return (
    <Select aria-label="Rol" placeholder="Elige un rol" value={value || null} onChange={(v) => onChange(String(v))} className="w-56" isDisabled={disabled} disabledKeys={roles.filter((r) => !r.grantable).map((r) => r.id)}>
      <Select.Trigger>
        <Select.Value />
        <Select.Indicator />
      </Select.Trigger>
      <Select.Popover>
        <ListBox>
          {roles.map((r) => (
            <ListBox.Item key={r.id} id={r.id} textValue={r.name}>
              {r.name}
              {!r.grantable && <span className="ms-auto text-xs text-subtle">más permisos que tú</span>}
              <ListBox.ItemIndicator />
            </ListBox.Item>
          ))}
        </ListBox>
      </Select.Popover>
    </Select>
  );
}

function Status({ m }: { m: Member }) {
  if (m.status === "suspended") return <span className="text-danger">Suspendido</span>;
  if (m.status === "invited")
    return m.invite && m.invite.expires > Date.now() ? (
      <span className="text-warning">Invitación sin usar</span>
    ) : (
      <span className="text-danger">Enlace vencido</span>
    );
  return <span className="text-muted">Activo</span>;
}

function GrantList({ m }: { m: Member }) {
  const g = liveGrants(m);
  if (!g.length) return <span className="text-subtle">Sin rol · no ve nada</span>;
  return (
    <span className="flex min-w-0 flex-wrap gap-x-2 gap-y-0.5">
      {g.map((x, i) => (
        <span key={x.roleId} className="truncate">
          {roleOf(x.roleId)?.name ?? "Rol borrado"}
          {x.until && <span className="text-xs text-warning"> · {until(x.until)}</span>}
          {i < g.length - 1 && <span className="text-subtle">,</span>}
        </span>
      ))}
    </span>
  );
}

/* ======================= Confirmación con verificación ======================= */

type Confirm = { title: string; body: ReactNode; cta: string; danger?: boolean; stepUp?: boolean; run: (proof?: Proof) => Promise<unknown>; done: string; doneDesc?: string };

/** Acciones sensibles sobre otra cuenta: piden el código (o la contraseña) de quien las hace. */
function ConfirmDialog({ c, onClose }: { c: Confirm | null; onClose: () => void }) {
  const twofa = hasTwofa(useMe());
  const last = useRef(c);
  if (c) last.current = c;
  const x = last.current;
  const [code, setCode] = useState("");
  const [pw, setPw] = useState("");
  const [err, setErr] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const close = () => (onClose(), setTimeout(() => (setCode(""), setPw(""), setErr(null)), 200));
  const go = async () => {
    if (!x) return;
    if (x.stepUp) {
      if (twofa && code.length < 6) return setErr("Escribe los 6 dígitos.");
      if (!twofa && !pw) return setErr("Escribe tu contraseña.");
    }
    setBusy(true);
    setErr(null);
    // La verificación va con la acción: el servidor la comprueba antes de hacer nada.
    try {
      await x.run(x.stepUp ? (twofa ? { code } : { password: pw }) : undefined);
    } catch (e) {
      setBusy(false);
      setCode("");
      const wrong = e instanceof ApiError && (e.code === "bad_code" || e.code === "bad_password");
      return setErr(wrong ? (twofa ? "Código incorrecto." : "Contraseña incorrecta.") : messageOf(e));
    }
    setBusy(false);
    toast.success(x.done, { description: x.doneDesc });
    close();
  };
  return (
    <AlertDialog.Backdrop isOpen={!!c} onOpenChange={(v) => !v && !busy && close()}>
      <AlertDialog.Container>
        <AlertDialog.Dialog className="sm:max-w-[440px]">
          <AlertDialog.Header>
            <AlertDialog.Icon status={x?.danger ? "danger" : "warning"} />
            <AlertDialog.Heading>{x?.title}</AlertDialog.Heading>
          </AlertDialog.Header>
          <AlertDialog.Body className="flex flex-col gap-3 text-sm text-muted">
            {x?.body}
            {x?.stepUp &&
              (twofa ? (
                <div className="flex flex-col gap-2">
                  <span className="text-[13px] text-foreground">Tu código de la app</span>
                  <CodeField value={code} onChange={(v) => (setCode(v), setErr(null))} invalid={!!err} disabled={busy} />
                </div>
              ) : (
                <TextField value={pw} onChange={(v) => (setPw(v), setErr(null))} type="password" isDisabled={busy} autoFocus>
                  <Label>Tu contraseña</Label>
                  <Input />
                </TextField>
              ))}
            {err && <p className="text-[13px] text-danger">{err}</p>}
          </AlertDialog.Body>
          <AlertDialog.Footer>
            <Button variant="secondary" isDisabled={busy} onPress={close}>
              Cancelar
            </Button>
            <Button variant={x?.danger ? "danger" : "primary"} isPending={busy} onPress={go}>
              {({ isPending }) => (
                <>
                  {isPending && <Spinner color="current" size="sm" />}
                  {x?.cta}
                </>
              )}
            </Button>
          </AlertDialog.Footer>
        </AlertDialog.Dialog>
      </AlertDialog.Container>
    </AlertDialog.Backdrop>
  );
}

/** Acciones de un usuario, compartidas por el menú de la fila y el panel de gestión. */
function useActions(setConfirm: (c: Confirm) => void, setLink: (l: LinkShow) => void) {
  return {
    reset: (m: Member) =>
      setConfirm({
        title: `¿Restablecer la contraseña de ${m.name}?`,
        body: (
          <>
            <p>Se genera un enlace para que elija una contraseña nueva, válido 2 h. Tú se lo pasas; la contraseña no la ves nunca.</p>
            <p>Sus sesiones abiertas se cierran ahora y la contraseña actual deja de servir.</p>
          </>
        ),
        cta: "Generar enlace",
        stepUp: true,
        run: async (p) => {
          const l = await requestReset(m.id, p!);
          // Se abre cuando la confirmación ya se cerró, para no encimar los dos diálogos.
          setTimeout(() => setLink({ ...l, kind: "reset", name: m.name, email: m.email }), 220);
        },
        done: `Sesiones de ${m.name.split(" ")[0]} cerradas`,
      }),
    twofa: (m: Member) =>
      setConfirm({
        title: `¿Quitar la verificación en dos pasos de ${m.name}?`,
        body: (
          <>
            <p>Para cuando perdió el teléfono y no tiene códigos de recuperación. Hasta que vuelva a enlazarla, su cuenta queda protegida solo por la contraseña.</p>
            <p>Asegúrate de que de verdad sea esa persona quien lo pide.</p>
          </>
        ),
        cta: "Quitar 2FA",
        danger: true,
        stepUp: true,
        run: (p) => clearTwofa(m.id, p!),
        done: `2FA quitada a ${m.name}`,
        doneDesc: "Se le sugerirá enlazarla al entrar",
      }),
    suspend: (m: Member) =>
      m.status === "suspended"
        ? setConfirm({
            title: `¿Reactivar a ${m.name}?`,
            body: <p>Vuelve a entrar con sus roles de antes.</p>,
            cta: "Reactivar",
            run: () => setSuspended(m.id, false),
            done: `${m.name} reactivado`,
          })
        : setConfirm({
            title: `¿Suspender a ${m.name}?`,
            body: <p>Se cierran sus sesiones y no puede entrar. Conserva sus roles: al reactivarlo, vuelve igual.</p>,
            cta: "Suspender",
            danger: true,
            stepUp: true,
            run: (p) => setSuspended(m.id, true, p),
            done: `${m.name} suspendido`,
          }),
    remove: (m: Member) =>
      setConfirm({
        title: m.status === "invited" ? `¿Cancelar la invitación de ${m.name}?` : `¿Eliminar a ${m.name}?`,
        body:
          m.status === "invited" ? (
            <p>El enlace que le pasaste deja de servir.</p>
          ) : (
            <p>Se borra la cuenta y se cierran sus sesiones. Lo que hizo sigue en Registros con su nombre. No se puede deshacer: para volver, hay que invitarlo de nuevo.</p>
          ),
        cta: m.status === "invited" ? "Cancelar invitación" : "Eliminar",
        danger: true,
        stepUp: m.status !== "invited",
        run: (p) => removeMember(m.id, p),
        done: m.status === "invited" ? "Invitación cancelada" : `${m.name} eliminado`,
      }),
    resend: async (m: Member) => {
      try {
        setLink({ ...(await resendInvite(m.id)), kind: "invite", name: m.name, email: m.email });
      } catch (e) {
        toast.danger("No se pudo generar el enlace", { description: messageOf(e) });
      }
    },
  };
}

/* ======================= Enlace para compartir ======================= */

export type LinkShow = NewLink & { kind: "invite" | "reset"; name: string; email: string };

/**
 * El panel no envía correos: genera el enlace y quien administra se lo pasa a la persona.
 * Se muestra una sola vez (el servidor guarda solo su huella); si se pierde, se genera otro.
 */
function LinkBox({ show }: { show: LinkShow }) {
  const [copied, setCopied] = useState(false);
  const m = show;
  const t = show;
  const link = inviteLink(t.token);
  return (
    <div className="flex flex-col gap-4">
      <div className="rounded-lg border border-line bg-[#0c0c0c] px-4 py-3">
        <div className="flex items-center gap-3">
          <span className="min-w-0 flex-1 truncate font-mono text-[12.5px]">{link}</span>
          <button
            type="button"
            onClick={() => {
              navigator.clipboard?.writeText(link);
              setCopied(true);
            }}
            className="flex shrink-0 items-center gap-1.5 text-[13px] text-accent-text hover:underline"
          >
            {copied ? <IconCheck className="size-3.5" /> : <IconCopy className="size-3.5" />}
            {copied ? "Copiado" : "Copiar"}
          </button>
        </div>
        <p className="mt-2 text-xs text-subtle">
          Un solo uso · {until(t.expires)} · solo sirve para {m.email}
        </p>
      </div>
      <ul className="flex flex-col gap-1.5 text-[13px] text-muted">
        <li>Quien lo abra elige la contraseña. Compártelo solo con {m.name.split(" ")[0]}.</li>
        <li>No se vuelve a mostrar. Si se pierde, genera otro.</li>
      </ul>
    </div>
  );
}

function LinkModal({ show, onClose }: { show: LinkShow | null; onClose: () => void }) {
  const last = useRef(show);
  if (show) last.current = show;
  const x = last.current;
  const m = x;
  return (
    <Modal.Backdrop isOpen={!!show} onOpenChange={(v) => !v && onClose()}>
      <Modal.Container>
        <Modal.Dialog className="sm:max-w-[520px]">
          <Modal.Header>
            <Modal.Heading>{x?.kind === "reset" ? `Enlace para que ${m?.name.split(" ")[0]} elija otra contraseña` : `Enlace de invitación para ${m?.name.split(" ")[0]}`}</Modal.Heading>
          </Modal.Header>
          <Modal.Body>{x && <LinkBox show={x} />}</Modal.Body>
          <Modal.Footer>
            <Button variant="primary" onPress={onClose}>
              Listo
            </Button>
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}

/* ======================= Invitar ======================= */

function InviteModal({ open, onClose }: { open: boolean; onClose: () => void }) {
  const [name, setName] = useState("");
  const [email, setEmail] = useState("");
  const [role, setRole] = useState("");
  const [dur, setDur] = useState<Duration>(PERMANENT);
  const [touched, setTouched] = useState(false);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const [sent, setSent] = useState<LinkShow | null>(null);
  const e = email.trim().toLowerCase();
  const emailErr = !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(e) ? (e ? "Ese email no es válido." : "Escribe su email.") : !busy && !sent && getTeam().members.some((m) => m.email.toLowerCase() === e) ? "Ya hay una cuenta con ese email." : null;
  const nameErr = name.trim() ? null : "Escribe su nombre.";
  const roleErr = role ? null : "Elige un rol.";
  const reset = () => (setName(""), setEmail(""), setRole(""), setDur(PERMANENT), setTouched(false), setSent(null), setErr(null));
  const close = () => (onClose(), setTimeout(reset, 250));
  const submit = async () => {
    setTouched(true);
    if (nameErr || emailErr || roleErr || durationError(dur)) return;
    setBusy(true);
    setErr(null);
    try {
      const l = await invite(e, name.trim(), role, untilOf(dur));
      setSent({ ...l, kind: "invite", name: name.trim(), email: e });
    } catch (x) {
      setErr(messageOf(x));
    }
    setBusy(false);
  };
  return (
    <Modal.Backdrop isOpen={open} onOpenChange={(v) => !v && !busy && close()}>
      <Modal.Container>
        <Modal.Dialog className="sm:max-w-[520px]">
          <AnimatePresence mode="wait" initial={false}>
            {sent ? (
              <motion.div key="sent" initial={{ opacity: 0, y: 6 }} animate={{ opacity: 1, y: 0 }} transition={{ duration: 0.2, ease: EASE }}>
                <Modal.Header>
                  <Modal.Heading>Enlace de invitación para {sent.name.split(" ")[0]}</Modal.Heading>
                </Modal.Header>
                <Modal.Body>
                  <LinkBox show={sent} />
                </Modal.Body>
                <Modal.Footer>
                  <Button variant="primary" onPress={close}>
                    Listo
                  </Button>
                </Modal.Footer>
              </motion.div>
            ) : (
              <motion.div key="form" exit={{ opacity: 0 }} transition={{ duration: 0.15 }}>
                <Modal.Header>
                  <Modal.Heading>Invitar usuario</Modal.Heading>
                </Modal.Header>
                <Modal.Body className="flex flex-col gap-4">
                  <div className="grid grid-cols-2 gap-3">
                    <TextField value={name} onChange={setName} isInvalid={touched && !!nameErr} isDisabled={busy} autoFocus>
                      <Label>Nombre</Label>
                      <Input placeholder="Lucía Paredes" />
                      <FieldError>{nameErr}</FieldError>
                    </TextField>
                    <TextField value={email} onChange={setEmail} isInvalid={touched && !!emailErr} isDisabled={busy} type="email">
                      <Label>Email</Label>
                      <Input placeholder="lucia@ejemplo.com" />
                      <FieldError>{emailErr}</FieldError>
                    </TextField>
                  </div>
                  <div className="flex flex-col gap-1.5">
                    <span className="text-[13px] font-medium">Rol</span>
                    <RoleSelect value={role} onChange={setRole} disabled={busy} />
                    {touched && roleErr && <p className="text-xs text-danger">{roleErr}</p>}
                  </div>
                  <div className="flex flex-col gap-1.5">
                    <span className="text-[13px] font-medium">Duración del rol</span>
                    <DurationPick value={dur} onChange={setDur} disabled={busy} />
                    {touched && durationError(dur) && <p className="text-xs text-danger">{durationError(dur)}</p>}
                  </div>
                  {err && <p className="text-[13px] text-danger">{err}</p>}
                </Modal.Body>
                <Modal.Footer>
                  <Button variant="secondary" isDisabled={busy} onPress={close}>
                    Cancelar
                  </Button>
                  <Button variant="primary" isPending={busy} onPress={submit}>
                    {({ isPending }) => (
                      <>
                        {isPending ? <Spinner color="current" size="sm" /> : <IconLink className="size-4" />}
                        {isPending ? "Generando" : "Crear enlace de invitación"}
                      </>
                    )}
                  </Button>
                </Modal.Footer>
              </motion.div>
            )}
          </AnimatePresence>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}

/* ======================= Gestionar un usuario ======================= */

function ManageModal({ id, onClose, setConfirm, setLink }: { id: string | null; onClose: () => void; setConfirm: (c: Confirm) => void; setLink: (l: LinkShow) => void }) {
  const team = useTeam();
  const last = useRef(id);
  if (id) last.current = id;
  const m = team.members.find((x) => x.id === last.current);
  const actions = useActions(setConfirm, setLink);
  const [role, setRole] = useState("");
  const [dur, setDur] = useState<Duration>(PERMANENT);
  const [adding, setAdding] = useState(false);
  if (!m) return null;
  const grants = m.grants;
  const add = async () => {
    if (!role || durationError(dur)) return;
    setAdding(true);
    const until = untilOf(dur);
    try {
      await addGrant(m.id, role, until);
      toast.success(`${roleOf(role)?.name} para ${m.name}`, { description: until ? `Hasta el ${fmtDate(until)}` : "Permanente" });
      setRole("");
      setDur(PERMANENT);
    } catch (e) {
      toast.danger("No se pudo dar el rol", { description: messageOf(e) });
    }
    setAdding(false);
  };
  const drop = async (g: Grant) => {
    const name = roleOf(g.roleId)?.name ?? "ese rol";
    try {
      await removeGrant(m.id, g.roleId);
    } catch (e) {
      return toast.danger(`No se pudo quitar ${name}`, { description: messageOf(e) });
    }
    const vigente = g.until === null || g.until > Date.now();
    toast(`${m.name} ya no tiene ${name}`, {
      actionProps: vigente
        ? {
            children: "Deshacer",
            onPress: () => void addGrant(m.id, g.roleId, g.until).catch((e) => toast.danger("No se pudo devolver el rol", { description: messageOf(e) })),
          }
        : undefined,
    });
  };
  return (
    <Modal.Backdrop isOpen={!!id} onOpenChange={(v) => !v && onClose()}>
      <Modal.Container>
        <Modal.Dialog className="sm:max-w-[600px]">
          <Modal.Header>
            <div className="flex items-center gap-3">
              <PixelAvatar seed={m.name} size={36} />
              <span className="min-w-0">
                <Modal.Heading>{m.name}</Modal.Heading>
                <span className="block text-[13px] text-muted">
                  {m.email} · <Status m={m} />
                </span>
              </span>
            </div>
          </Modal.Header>
          <Modal.Body className="flex flex-col gap-5">
            <section>
              <p className="mb-2 text-xs text-subtle">Roles</p>
              <ul className="overflow-hidden rounded-lg border border-line">
                <AnimatePresence initial={false}>
                  {grants.map((g) => {
                    const r = roleOf(g.roleId);
                    const expired = g.until !== null && g.until <= Date.now();
                    return (
                      <motion.li key={g.roleId} layout initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0, height: 0 }} transition={{ duration: 0.2, ease: EASE }} className="flex items-center gap-3 border-b border-line px-4 py-3 text-[13px] last:border-b-0">
                        <span className="min-w-0 flex-1">
                          <span className={expired ? "text-subtle line-through" : ""}>{r?.name ?? "Rol borrado"}</span>
                          <span className="block text-xs text-subtle">
                            {g.until ? (expired ? `Venció el ${fmtDate(g.until)}` : `Temporal · ${until(g.until)} (${fmtDate(g.until)})`) : "Permanente"} · lo dio {g.by}
                          </span>
                        </span>
                        <button aria-label={`Quitar ${r?.name}`} onClick={() => void drop(g)} className="grid size-7 place-items-center rounded text-subtle hover:bg-white/5 hover:text-foreground">
                          <IconX className="size-4" />
                        </button>
                      </motion.li>
                    );
                  })}
                </AnimatePresence>
                {grants.length === 0 && <li className="px-4 py-3 text-[13px] text-subtle">Sin roles: puede entrar pero no ve ningún servidor.</li>}
              </ul>
              <div className="mt-3 flex flex-col gap-2.5 rounded-lg border border-dashed border-line px-4 py-3">
                <div className="flex items-center gap-2">
                  <RoleSelect value={role} onChange={setRole} exclude={liveGrants(m).map((g) => g.roleId)} disabled={adding} />
                  <Button variant="secondary" isPending={adding} onPress={add} isDisabled={!role}>
                    {({ isPending }) => (
                      <>
                        {isPending ? <Spinner color="current" size="sm" /> : <IconPlus className="size-4" />} Agregar rol
                      </>
                    )}
                  </Button>
                </div>
                {role && <DurationPick value={dur} onChange={setDur} disabled={adding} />}
              </div>
            </section>
            <section>
              <p className="mb-2 text-xs text-subtle">Acceso</p>
              <div className="flex flex-wrap gap-2">
                {m.status === "invited" ? (
                  <Button size="sm" variant="secondary" onPress={() => void actions.resend(m)}>
                    <IconLink className="size-4" /> Generar enlace nuevo
                  </Button>
                ) : (
                  <>
                    <Button size="sm" variant="secondary" onPress={() => actions.reset(m)}>
                      <IconKey className="size-4" /> Restablecer contraseña
                    </Button>
                    {m.twofa && (
                      <Button size="sm" variant="secondary" onPress={() => actions.twofa(m)}>
                        <IconShieldOff className="size-4" /> Quitar 2FA
                      </Button>
                    )}
                    <Button size="sm" variant="secondary" onPress={() => actions.suspend(m)}>
                      {m.status === "suspended" ? <IconUserCheck className="size-4" /> : <IconUserOff className="size-4" />}
                      {m.status === "suspended" ? "Reactivar" : "Suspender"}
                    </Button>
                  </>
                )}
                <Button size="sm" variant="ghost" className="text-danger" onPress={() => actions.remove(m)}>
                  <IconTrash className="size-4" /> {m.status === "invited" ? "Cancelar invitación" : "Eliminar"}
                </Button>
              </div>
              <p className="mt-3 text-xs text-subtle">
                {m.status === "invited" && m.invite
                  ? `Enlace creado ${ago(m.invite.sentAt).toLowerCase()} · ${m.invite.expires > Date.now() ? `sin usar, ${until(m.invite.expires)}` : "venció sin usarse"}`
                  : `${m.twofa ? "Con verificación en dos pasos" : "Sin verificación en dos pasos"} · última actividad: ${ago(m.lastSeen).toLowerCase()}${m.reset && m.reset.expires > Date.now() ? ` · enlace de contraseña sin usar, ${until(m.reset.expires)}` : ""}`}
              </p>
            </section>
          </Modal.Body>
          <Modal.Footer>
            <Button variant="secondary" onPress={onClose}>
              Cerrar
            </Button>
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}

/* ======================= Página ======================= */


/** Tabla de usuarios. La cabecera, la búsqueda y las pestañas las pone Equipo. */
export function UsersView({ q, inviting, setInviting }: { q: string; inviting: boolean; setInviting: (v: boolean) => void }) {
  const team = useTeam();
  const myId = meId();
  const [managing, setManaging] = useState<string | null>(null);
  const [confirm, setConfirm] = useState<Confirm | null>(null);
  const [link, setLink] = useState<LinkShow | null>(null);
  const actions = useActions(setConfirm, setLink);
  const list = team.members.filter((m) => `${m.name} ${m.email}`.toLowerCase().includes(q.toLowerCase()));
  return (
    <>
      <div>
        <Panel bodyClass="p-0">
          <div className="grid grid-cols-[minmax(0,1.4fr)_minmax(0,1.2fr)_110px_150px_120px_40px] gap-4 border-b border-line px-5 py-2.5 text-xs text-subtle">
            <span>Usuario</span>
            <span>Roles</span>
            <span>2FA</span>
            <span>Estado</span>
            <span>Actividad</span>
            <span />
          </div>
          <ul>
            <AnimatePresence initial={false}>
              {list.map((m) => {
                const manageable = m.manageable;
                return (
                  <motion.li
                    key={m.id}
                    layout="position"
                    initial={{ opacity: 0 }}
                    animate={{ opacity: 1 }}
                    exit={{ opacity: 0, height: 0 }}
                    transition={{ duration: 0.2, ease: EASE }}
                    className={`grid grid-cols-[minmax(0,1.4fr)_minmax(0,1.2fr)_110px_150px_120px_40px] items-center gap-4 border-b border-line px-5 py-3 text-[13px] last:border-b-0 ${m.status === "suspended" ? "opacity-60" : ""}`}
                  >
                    <button disabled={!manageable} onClick={() => setManaging(m.id)} className="flex min-w-0 items-center gap-3 text-left enabled:hover:[&_.n]:text-accent-text">
                      <PixelAvatar seed={m.owner ? "propietario" : m.name} size={28} />
                      <span className="min-w-0">
                        <span className="n block truncate text-[13.5px] transition-colors">
                          {m.name}
                          {m.id === myId && <span className="text-xs text-subtle"> · tú</span>}
                        </span>
                        <span className="block truncate text-xs text-subtle">{m.email}</span>
                      </span>
                    </button>
                    <span className="min-w-0 text-muted">{m.owner ? <span className="text-foreground">Propietario</span> : <GrantList m={m} />}</span>
                    <span className={m.twofa ? "text-success" : m.status === "invited" ? "text-subtle" : "text-warning"}>{m.twofa ? "Activa" : m.status === "invited" ? "–" : "Sin 2FA"}</span>
                    <span className="text-[13px]">
                      <Status m={m} />
                      {m.status === "invited" && m.invite && m.invite.expires > Date.now() && <span className="block text-xs text-subtle">{until(m.invite.expires)}</span>}
                    </span>
                    <span className="text-subtle">{ago(m.lastSeen)}</span>
                    {manageable ? (
                      <Dropdown>
                        <Dropdown.Trigger aria-label={`Acciones de ${m.name}`} className="grid size-8 place-items-center rounded-md text-muted transition-colors hover:bg-[#161616] hover:text-foreground">
                          <IconDots className="size-4" />
                        </Dropdown.Trigger>
                        <Dropdown.Popover placement="bottom end" className="min-w-56">
                          <Dropdown.Menu
                            onAction={(k) => {
                              if (k === "manage") setManaging(m.id);
                              if (k === "reset") actions.reset(m);
                              if (k === "twofa") actions.twofa(m);
                              if (k === "suspend") actions.suspend(m);
                              if (k === "resend") void actions.resend(m);
                              if (k === "remove") actions.remove(m);
                            }}
                          >
                            <Dropdown.Item id="manage" textValue="Roles y acceso">
                              <IconUserCog className="size-4 text-muted" />
                              <Label>Roles y acceso</Label>
                            </Dropdown.Item>
                            {m.status === "invited" ? (
                              <Dropdown.Item id="resend" textValue="Generar enlace nuevo">
                                <IconLink className="size-4 text-muted" />
                                <Label>Generar enlace nuevo</Label>
                              </Dropdown.Item>
                            ) : (
                              <Dropdown.Item id="reset" textValue="Restablecer contraseña">
                                <IconKey className="size-4 text-muted" />
                                <Label>Restablecer contraseña</Label>
                              </Dropdown.Item>
                            )}
                            {m.twofa ? (
                              <Dropdown.Item id="twofa" textValue="Quitar 2FA">
                                <IconShieldOff className="size-4 text-muted" />
                                <Label>Quitar 2FA</Label>
                              </Dropdown.Item>
                            ) : null}
                            {m.status !== "invited" ? (
                              <Dropdown.Item id="suspend" textValue={m.status === "suspended" ? "Reactivar" : "Suspender"}>
                                {m.status === "suspended" ? <IconUserCheck className="size-4 text-muted" /> : <IconUserOff className="size-4 text-muted" />}
                                <Label>{m.status === "suspended" ? "Reactivar" : "Suspender"}</Label>
                              </Dropdown.Item>
                            ) : null}
                            <Dropdown.Item id="remove" textValue="Eliminar" variant="danger">
                              <IconTrash className="size-4 text-danger" />
                              <Label>{m.status === "invited" ? "Cancelar invitación" : "Eliminar"}</Label>
                            </Dropdown.Item>
                          </Dropdown.Menu>
                        </Dropdown.Popover>
                      </Dropdown>
                    ) : (
                      <span />
                    )}
                  </motion.li>
                );
              })}
            </AnimatePresence>
          </ul>
          {!team.loaded ? (
            <p className="flex items-center justify-center gap-2 py-12 text-[13px] text-subtle">
              <Spinner size="sm" color="current" /> Cargando
            </p>
          ) : team.error && team.members.length === 0 ? (
            <p className="py-12 text-center text-[13px] text-danger">{team.error}</p>
          ) : (
            list.length === 0 && <p className="py-12 text-center text-[13px] text-subtle">Nadie coincide con “{q}”.</p>
          )}
        </Panel>
      </div>
      <InviteModal open={inviting} onClose={() => setInviting(false)} />
      <ManageModal id={managing} onClose={() => setManaging(null)} setConfirm={setConfirm} setLink={setLink} />
      <LinkModal show={link} onClose={() => setLink(null)} />
      <ConfirmDialog c={confirm} onClose={() => setConfirm(null)} />
    </>
  );
}
