import { PanelVersion } from "../version";
import { Button, FieldError, Input, Label, Spinner, TextField } from "@heroui/react";
import { IconCheck, IconEye, IconEyeOff } from "@tabler/icons-react";
import { AnimatePresence, motion } from "motion/react";
import { useEffect, useState } from "react";
import { EASE } from "../../ui";
import { logout } from "../auth";
import { navigate } from "../router";
import { ApiError, messageOf } from "../api";
import { fetchLink, redeemLink, type PublicLink } from "../team";
import { Mark } from "./Login";

function strength(pw: string) {
  let s = 0;
  if (pw.length >= 10) s++;
  if (pw.length >= 14) s++;
  if (/[a-z]/.test(pw) && /[A-Z]/.test(pw)) s++;
  if (/\d/.test(pw)) s++;
  if (/[^A-Za-z0-9]/.test(pw)) s++;
  return pw.length < 10 ? 0 : Math.min(3, Math.ceil(s / 1.7));
}
const LABEL = ["Muy corta", "Aceptable", "Buena", "Fuerte"];
const COLOR = ["bg-danger", "bg-warning", "bg-accent", "bg-success"];

/** Pantalla pública: se abre desde el enlace que pasó un administrador, sin sesión. El enlace es de un solo uso y está ligado a un email. */
export function Invitacion() {
  const [tok] = useState(() => new URLSearchParams(location.search).get("t") ?? "");
  const [m, setM] = useState<PublicLink | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const [pw, setPw] = useState("");
  const [pw2, setPw2] = useState("");
  const [show, setShow] = useState(false);
  const [touched, setTouched] = useState(false);
  const [busy, setBusy] = useState(false);
  const [state, setState] = useState<"loading" | "form" | "done" | "gone">(tok ? "loading" : "gone");
  const [expired, setExpired] = useState(false);
  const isReset = m?.kind === "reset";

  useEffect(() => {
    if (!tok) return;
    // El token no se queda en la barra de direcciones ni en el historial.
    history.replaceState(null, "", "/invitacion");
    fetchLink(tok)
      .then((l) => (setM(l), setExpired(l.expired), setState("form")))
      .catch(() => setState("gone"));
  }, [tok]);

  useEffect(() => {
    document.title = `${isReset ? "Nueva contraseña" : "Invitación"} · UltraConsole`;
  }, [isReset]);

  const pwErr = pw.length < 10 ? "Al menos 10 caracteres." : m && pw.toLowerCase().includes(m.email.split("@")[0].toLowerCase()) ? "No uses tu email en la contraseña." : null;
  const pw2Err = pw2 !== pw ? "No coinciden." : null;
  const s = strength(pw);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setTouched(true);
    if (pwErr || pw2Err) return;
    setBusy(true);
    setErr(null);
    // El servidor lo vuelve a comprobar al guardar: el enlace pudo cancelarse o usarse en otra pestaña.
    try {
      await redeemLink(tok, pw);
      setState("done");
    } catch (x) {
      if (x instanceof ApiError && x.code === "link_expired") setExpired(true);
      else if (x instanceof ApiError && (x.code === "link_gone" || x.code === "not_found")) setState("gone");
      else setErr(messageOf(x));
    }
    setBusy(false);
  };
  const toLogin = () => {
    void logout();
    navigate("/login", { replace: true });
  };

  const roles = m?.roles ?? [];
  const by = m?.by || undefined;

  return (
    <div className="grid min-h-dvh grid-rows-[1fr_auto] bg-background">
      <main className="flex items-center justify-center px-6 py-16">
        <div className="w-full max-w-[360px]">
          <Mark />
          <AnimatePresence mode="wait" initial={false}>
            {state === "loading" ? (
              <motion.div key="loading" className="flex items-center gap-2 text-[13px] text-muted">
                <Spinner size="sm" color="current" /> Abriendo el enlace
              </motion.div>
            ) : state === "gone" || expired ? (
              <motion.div key="gone" initial={{ opacity: 0, y: 6 }} animate={{ opacity: 1, y: 0 }} transition={{ duration: 0.2, ease: EASE }}>
                <h1 className="text-[22px] font-semibold tracking-tight">{expired ? "Este enlace venció" : "Este enlace ya no sirve"}</h1>
                <p className="mt-2 text-[13px] text-muted">
                  {expired
                    ? isReset
                      ? "Los enlaces para cambiar la contraseña duran 2 horas. Pide otro a un administrador del panel."
                      : `Las invitaciones duran ${48} horas. Pide a ${by ?? "quien te invitó"} que te pase un enlace nuevo.`
                    : "Ya se usó, se canceló o se generó uno más nuevo. Pide a un administrador del panel que te pase otro."}
                </p>
                <Button variant="secondary" className="mt-8" fullWidth onPress={toLogin}>
                  Ir a iniciar sesión
                </Button>
              </motion.div>
            ) : state === "done" ? (
              <motion.div key="done" initial={{ opacity: 0, y: 6 }} animate={{ opacity: 1, y: 0 }} transition={{ duration: 0.2, ease: EASE }}>
                <span className="mb-5 grid size-10 place-items-center rounded-full bg-success/15 text-success">
                  <IconCheck className="size-5" />
                </span>
                <h1 className="text-[22px] font-semibold tracking-tight">{isReset ? "Contraseña cambiada" : "Tu cuenta está lista"}</h1>
                <p className="mt-2 text-[13px] text-muted">
                  Entra con <span className="text-foreground">{m!.email}</span> y la contraseña que acabas de elegir. {isReset ? "Las sesiones anteriores se cerraron." : "Al entrar te sugeriremos activar la verificación en dos pasos."}
                </p>
                <Button variant="primary" className="mt-8" fullWidth onPress={toLogin}>
                  Iniciar sesión
                </Button>
              </motion.div>
            ) : (
              <motion.form key="form" onSubmit={submit} noValidate exit={{ opacity: 0, y: -6 }} transition={{ duration: 0.15 }} className="flex flex-col">
                <h1 className="text-[22px] font-semibold tracking-tight">{isReset ? "Elige una contraseña nueva" : `Hola, ${m!.name.split(" ")[0]}`}</h1>
                <p className="mt-2 text-[13px] text-muted">
                  {isReset ? (
                    "Un administrador pidió restablecer tu acceso. Este enlace sirve una vez."
                  ) : (
                    <>
                      {by ?? "Un administrador"} te dio acceso al panel
                      {roles.length ? <> como {roles.join(" y ")}</> : null}. Elige tu contraseña para entrar.
                    </>
                  )}
                </p>
                <div className="mt-7 flex flex-col gap-4">
                  <TextField value={m!.email} isReadOnly>
                    <Label>Email</Label>
                    <Input className="text-muted" />
                  </TextField>
                  <TextField value={pw} onChange={(v) => (setPw(v), setErr(null))} isInvalid={touched && !!pwErr} isDisabled={busy} type={show ? "text" : "password"} autoFocus autoComplete="new-password">
                    <Label>Contraseña</Label>
                    <div className="relative w-full">
                      <Input className="w-full pr-9" />
                      <button type="button" aria-label={show ? "Ocultar" : "Mostrar"} onClick={() => setShow(!show)} className="absolute top-1/2 right-2 grid size-6 -translate-y-1/2 place-items-center text-subtle hover:text-foreground">
                        {show ? <IconEyeOff className="size-4" /> : <IconEye className="size-4" />}
                      </button>
                    </div>
                    <FieldError>{pwErr}</FieldError>
                  </TextField>
                  {pw && (
                    <div className="-mt-1 flex items-center gap-2.5">
                      <div className="flex flex-1 gap-1">
                        {[0, 1, 2].map((i) => (
                          <span key={i} className={`h-1 flex-1 rounded-full transition-colors ${i < Math.max(1, s) ? COLOR[s] : "bg-line"}`} />
                        ))}
                      </div>
                      <span className="w-20 text-right text-xs text-subtle">{LABEL[s]}</span>
                    </div>
                  )}
                  <TextField value={pw2} onChange={(v) => (setPw2(v), setErr(null))} isInvalid={touched && !!pw2Err} isDisabled={busy} type={show ? "text" : "password"} autoComplete="new-password">
                    <Label>Repítela</Label>
                    <Input />
                    <FieldError>{pw2Err}</FieldError>
                  </TextField>
                  {err && <p className="text-[13px] text-danger">{err}</p>}
                </div>
                <Button type="submit" variant="primary" fullWidth className="mt-7" isPending={busy}>
                  {({ isPending }) => (
                    <>
                      {isPending && <Spinner color="current" size="sm" />}
                      {isPending ? "Guardando" : isReset ? "Cambiar contraseña" : "Crear mi cuenta"}
                    </>
                  )}
                </Button>
              </motion.form>
            )}
          </AnimatePresence>
        </div>
      </main>
      <footer className="flex items-center justify-end px-8 py-5 text-xs text-subtle">
        <PanelVersion />
      </footer>
    </div>
  );
}
