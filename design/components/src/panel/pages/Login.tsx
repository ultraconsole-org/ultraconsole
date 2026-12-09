import { PanelVersion } from "../version";
import { Button, FieldError, Input, InputOTP, Label, Spinner, TextField } from "@heroui/react";
import { Check } from "../setup/ui";
import { IconArrowLeft, IconDeviceMobile, IconEye, IconEyeOff, IconShieldLock } from "@tabler/icons-react";
import { AnimatePresence, motion, useAnimate } from "motion/react";
import { useEffect, useRef, useState } from "react";
import { EASE } from "../../ui";

import { TwofaSetup } from "../twofa";
import { ApiError, messageOf } from "../api";
import { enter, login, logout, verifyLogin, type LoginStep, type SecondFactor } from "../auth";

type Step = "password" | "code" | "suggest" | "enroll";

export function Login({ onDone }: { onDone: () => void }) {
  const [step, setStep] = useState<Step>("password");
  const [email, setEmail] = useState("");
  const [ticket, setTicket] = useState("");
  // La sesión ya existe en el servidor: se carga el perfil y se entra al panel.
  const finish = async () => {
    await enter();
    onDone();
  };

  useEffect(() => {
    document.title = "Iniciar sesión · UltraConsole";
  }, []);

  return (
    <div className="grid min-h-dvh grid-rows-[1fr_auto] bg-background">
      <main className="flex items-center justify-center px-6 py-16">
        <div className="w-full max-w-[340px]">
          <Mark />
          <AnimatePresence mode="wait" initial={false}>
            {step === "password" ? (
              <motion.div key="pw" initial={{ opacity: 0, x: -12 }} animate={{ opacity: 1, x: 0 }} exit={{ opacity: 0, x: -12 }} transition={{ duration: 0.2, ease: EASE }}>
                <PasswordStep
                  email={email}
                  setEmail={setEmail}
                  onNext={(r) => {
                    // Con 2FA se pide el código (salvo en un equipo recordado); sin él, se sugiere activarlo.
                    if (r.next === "code") return (setTicket(r.ticket), setStep("code"));
                    if (r.twofa) return finish();
                    setStep("suggest");
                  }}
                />
              </motion.div>
            ) : step === "suggest" ? (
              <motion.div key="suggest" initial={{ opacity: 0, x: 12 }} animate={{ opacity: 1, x: 0 }} exit={{ opacity: 0, x: -12 }} transition={{ duration: 0.2, ease: EASE }}>
                <SuggestStep
                  email={email}
                  // La sesión ya se abrió en el servidor: al volver atrás se cierra.
                  onBack={() => (void logout(), setStep("password"))}
                  onEnable={() => setStep("enroll")}
                  onSkip={finish}
                />
              </motion.div>
            ) : step === "enroll" ? (
              <motion.div key="enroll" initial={{ opacity: 0, x: 12 }} animate={{ opacity: 1, x: 0 }} exit={{ opacity: 0, x: 12 }} transition={{ duration: 0.2, ease: EASE }}>
                <TwofaSetup
                  email={email}
                  cancelLabel="Atrás"
                  onCancel={() => setStep("suggest")}
                  onDone={finish}
                />
              </motion.div>
            ) : (
              <motion.div key="code" initial={{ opacity: 0, x: 12 }} animate={{ opacity: 1, x: 0 }} exit={{ opacity: 0, x: 12 }} transition={{ duration: 0.2, ease: EASE }}>
                <CodeStep email={email} ticket={ticket} onBack={() => setStep("password")} onDone={finish} />
              </motion.div>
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

export function Mark() {
  return (
    <div className="mb-10 flex items-center gap-2.5">
      <svg viewBox="0 0 4 4" className="size-5" shapeRendering="crispEdges" aria-hidden="true">
        <rect x="0" y="0" width="1" height="3" fill="#3987E5" />
        <rect x="3" y="0" width="1" height="3" fill="#3987E5" />
        <rect x="0" y="3" width="4" height="1" fill="#8EB8F2" />
      </svg>
      <span className="text-[15px] font-semibold tracking-tight">UltraConsole</span>
    </div>
  );
}

function Heading({ title, sub }: { title: string; sub: React.ReactNode }) {
  return (
    <div className="mb-7">
      <h1 className="text-[22px] font-semibold tracking-tight">{title}</h1>
      <p className="mt-1.5 text-[13px] text-muted">{sub}</p>
    </div>
  );
}

function PasswordStep({ email, setEmail, onNext }: { email: string; setEmail: (v: string) => void; onNext: (r: LoginStep) => void }) {
  const [password, setPassword] = useState("");
  const [show, setShow] = useState(false);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [forgot, setForgot] = useState(false);
  const emailOk = /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email);
  const [touched, setTouched] = useState(false);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setTouched(true);
    if (!emailOk || !password || pending) return;
    setPending(true);
    setError(null);
    try {
      onNext(await login(email, password));
    } catch (err) {
      setError(messageOf(err));
      setPending(false);
    }
  };

  return (
    <form onSubmit={submit} noValidate>
      <Heading title="Iniciar sesión" sub="Entra al panel de tus servidores." />
      <div className="flex flex-col gap-4">
        <TextField value={email} onChange={setEmail} isInvalid={touched && !emailOk} autoFocus autoComplete="username" type="email" name="email">
          <Label>Email</Label>
          <Input placeholder="tu@correo.com" />
          <FieldError>{email ? "Ese email no es válido." : "Escribe tu email."}</FieldError>
        </TextField>
        <TextField value={password} onChange={(v) => (setPassword(v), setError(null))} isInvalid={touched && !password} type={show ? "text" : "password"} autoComplete="current-password" name="password">
          <span className="flex items-baseline justify-between">
            <Label>Contraseña</Label>
            <button type="button" onClick={() => setForgot((v) => !v)} className="text-xs text-subtle transition-colors hover:text-foreground">
              ¿La olvidaste?
            </button>
          </span>
          <span className="relative">
            <Input className="w-full pr-10" />
            <button
              type="button"
              aria-label={show ? "Ocultar contraseña" : "Mostrar contraseña"}
              onClick={() => setShow((v) => !v)}
              className="absolute top-1/2 right-1.5 grid size-7 -translate-y-1/2 place-items-center rounded-md text-subtle transition-colors hover:text-foreground"
            >
              {show ? <IconEyeOff className="size-4" /> : <IconEye className="size-4" />}
            </button>
          </span>
          <FieldError>Escribe tu contraseña.</FieldError>
        </TextField>

        <AnimatePresence initial={false}>
          {forgot && (
            <motion.div initial={{ height: 0, opacity: 0 }} animate={{ height: "auto", opacity: 1 }} exit={{ height: 0, opacity: 0 }} transition={{ duration: 0.2, ease: EASE }} className="overflow-hidden">
              <div className="rounded-md border border-line bg-surface px-3 py-2.5 text-xs leading-relaxed text-muted">
                Si no recuerdas tu contraseña, contacta al administrador del panel.
              </div>
            </motion.div>
          )}
        </AnimatePresence>

        {error && <p className="text-[13px] text-danger">{error}</p>}

        <Button type="submit" variant="primary" fullWidth isDisabled={pending} className="mt-1">
          {pending ? <Spinner size="sm" color="current" /> : "Continuar"}
        </Button>
      </div>
    </form>
  );
}

/** Sin 2FA: se sugiere activarlo cada vez que se inicia sesión, sin obligar. */
function SuggestStep({ email, onBack, onEnable, onSkip }: { email: string; onBack: () => void; onEnable: () => void; onSkip: () => void }) {
  return (
    <div>
      <button onClick={onBack} className="mb-6 flex max-w-full items-center gap-1.5 text-[13px] text-subtle transition-colors hover:text-foreground">
        <IconArrowLeft className="size-3.5 shrink-0" />
        <span className="truncate">{email}</span>
      </button>
      <span className="mb-5 grid size-10 place-items-center rounded-lg border border-[#f2b72c]/30 bg-[#f2b72c]/[0.06] text-warning">
        <IconShieldLock className="size-5" />
      </span>
      <Heading
        title="Protege tu cuenta"
        sub="Añade un segundo paso al iniciar sesión."
      />
      <div className="mb-7 flex gap-3 rounded-lg border border-line bg-surface px-4 py-3 text-[13px] text-muted">
        <IconDeviceMobile className="mt-0.5 size-4 shrink-0 text-subtle" />
        <span>Te pediremos un código de tu app de autenticación además de la contraseña.</span>
      </div>
      <div className="flex flex-col gap-2">
        <Button variant="primary" fullWidth onPress={onEnable}>
          Activar verificación en dos pasos
        </Button>
        <Button variant="ghost" fullWidth onPress={onSkip}>
          Ahora no
        </Button>
      </div>
    </div>
  );
}

function CodeStep({ email, ticket, onBack, onDone }: { email: string; ticket: string; onBack: () => void; onDone: () => void }) {
  const [mode, setMode] = useState<"totp" | "recovery">("totp");
  const [code, setCode] = useState("");
  const [recovery, setRecovery] = useState("");
  const [trust, setTrust] = useState(true);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [scope, animate] = useAnimate();
  const otpRef = useRef<HTMLInputElement>(null);

  const verify = async (factor: SecondFactor) => {
    if (pending) return;
    setPending(true);
    setError(null);
    try {
      await verifyLogin(ticket, factor, trust);
      return onDone();
    } catch (e) {
      // El paso caducó (5 min o demasiados intentos): se vuelve a pedir la contraseña.
      if (e instanceof ApiError && e.code === "ticket_expired") return onBack();
      setPending(false);
      setError(messageOf(e));
      setCode("");
      animate(scope.current, { x: [0, -8, 8, -5, 5, 0] }, { duration: 0.35 });
      otpRef.current?.focus();
    }
  };

  return (
    <div>
      <button onClick={onBack} className="mb-6 flex max-w-full items-center gap-1.5 text-[13px] text-subtle transition-colors hover:text-foreground">
        <IconArrowLeft className="size-3.5 shrink-0" />
        <span className="truncate">{email}</span>
      </button>

      {mode === "totp" ? (
        <>
          <Heading title="Verificación en dos pasos" sub="Código de 6 dígitos de Google Authenticator, Microsoft Authenticator u otra app TOTP." />
          <form
            onSubmit={(e) => {
              e.preventDefault();
              if (code.length === 6) verify({ code });
            }}
            className="flex flex-col gap-5"
          >
            <div ref={scope}>
              <InputOTP
                ref={otpRef}
                maxLength={6}
                value={code}
                onChange={(v) => (setCode(v.replace(/\D/g, "")), setError(null))}
                onComplete={(v) => verify({ code: v })}
                isInvalid={!!error}
                isDisabled={pending}
                autoFocus
                inputMode="numeric"
                autoComplete="one-time-code"
                aria-label="Código de verificación"
                className="w-full"
              >
                <InputOTP.Group className="flex-1">
                  <InputOTP.Slot index={0} className="h-12 flex-1 text-lg" />
                  <InputOTP.Slot index={1} className="h-12 flex-1 text-lg" />
                  <InputOTP.Slot index={2} className="h-12 flex-1 text-lg" />
                </InputOTP.Group>
                <InputOTP.Separator />
                <InputOTP.Group className="flex-1">
                  <InputOTP.Slot index={3} className="h-12 flex-1 text-lg" />
                  <InputOTP.Slot index={4} className="h-12 flex-1 text-lg" />
                  <InputOTP.Slot index={5} className="h-12 flex-1 text-lg" />
                </InputOTP.Group>
              </InputOTP>
              {error && <p className="mt-2.5 text-[13px] text-danger">{error}</p>}
            </div>
            <Trust trust={trust} setTrust={setTrust} />
            <Button type="submit" variant="primary" fullWidth isDisabled={pending || code.length < 6}>
              {pending ? <Spinner size="sm" color="current" /> : "Verificar"}
            </Button>
          </form>
        </>
      ) : (
        <>
          <Heading title="Código de recuperación" sub="Uno de los códigos que guardaste al activar la verificación. Cada uno sirve una sola vez." />
          <form
            onSubmit={(e) => {
              e.preventDefault();
              if (recovery.replace(/\W/g, "").length >= 8) verify({ recovery });
            }}
            className="flex flex-col gap-5"
          >
            <div ref={scope}>
              <TextField value={recovery} onChange={(v) => (setRecovery(v), setError(null))} isInvalid={!!error} autoFocus aria-label="Código de recuperación">
                <Input placeholder="xxxx-xxxx" className="font-mono tracking-widest" />
              </TextField>
              {error && <p className="mt-2.5 text-[13px] text-danger">{error}</p>}
            </div>
            <Trust trust={trust} setTrust={setTrust} />
            <Button type="submit" variant="primary" fullWidth isDisabled={pending || recovery.replace(/\W/g, "").length < 8}>
              {pending ? <Spinner size="sm" color="current" /> : "Verificar"}
            </Button>
          </form>
        </>
      )}

      <button
        onClick={() => {
          setMode((m) => (m === "totp" ? "recovery" : "totp"));
          setError(null);
        }}
        className="mt-6 text-[13px] text-subtle transition-colors hover:text-foreground"
      >
        {mode === "totp" ? "Usar un código de recuperación" : "Usar la app de autenticación"}
      </button>
    </div>
  );
}

function Trust({ trust, setTrust }: { trust: boolean; setTrust: (v: boolean) => void }) {
  return (
    <Check on={trust} onChange={setTrust}>
      <span className="flex flex-col gap-0.5">
        <span>Recordar en este equipo</span>
        <span className="text-xs text-subtle">No se pedirá el código durante 30 días desde este navegador y esta red.</span>
      </span>
    </Check>
  );
}
