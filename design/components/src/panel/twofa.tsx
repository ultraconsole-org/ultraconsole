import { Button, InputOTP, Spinner } from "@heroui/react";
import { IconCheck, IconCopy, IconDownload } from "@tabler/icons-react";
import { AnimatePresence, motion, useAnimate } from "motion/react";
import qrcode from "qrcode-generator";
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { EASE } from "../ui";
import { ApiError, messageOf } from "./api";
import { confirmTwofa, startTwofa, type TwofaKey } from "./auth";
import { Check } from "./setup/ui";

/* ======================= Código QR ======================= */

/** Margen blanco alrededor del QR, en módulos: el estándar pide 4 y los lectores estrictos (ZXing) lo exigen. */
const QUIET = 4;

/** Píxeles físicos por píxel CSS; cambia al mover la ventana a otra pantalla o al hacer zoom. */
function useDevicePixelRatio() {
  const [dpr, setDpr] = useState(() => window.devicePixelRatio || 1);
  useEffect(() => {
    const mq = matchMedia(`(resolution: ${dpr}dppx)`);
    const onChange = () => setDpr(window.devicePixelRatio || 1);
    mq.addEventListener("change", onChange);
    return () => mq.removeEventListener("change", onChange);
  }, [dpr]);
  return dpr;
}

/**
 * QR de la URI otpauth:// que lee la app del teléfono. Se dibuja en un canvas con cada módulo
 * de un número entero de píxeles físicos: con escalados de 125 % o 150 % no quedan módulos desiguales.
 */
export function QrCode({ value, size = 216 }: { value: string; size?: number }) {
  const ref = useRef<HTMLCanvasElement>(null);
  const dpr = useDevicePixelRatio();
  const qr = useMemo(() => {
    // Nivel L: menos módulos y más grandes para el mismo texto; en pantalla no hay daños que corregir.
    const q = qrcode(0, "L");
    q.addData(value);
    q.make();
    return q;
  }, [value]);

  useLayoutEffect(() => {
    const canvas = ref.current;
    const ctx = canvas?.getContext("2d");
    if (!canvas || !ctx) return;
    const n = qr.getModuleCount();
    const cells = n + QUIET * 2;
    const unit = Math.max(1, Math.floor((size * dpr) / cells));
    const px = cells * unit;
    canvas.width = canvas.height = px;
    canvas.style.width = canvas.style.height = `${px / dpr}px`;
    ctx.fillStyle = "#fff";
    ctx.fillRect(0, 0, px, px);
    ctx.fillStyle = "#000";
    for (let y = 0; y < n; y++) for (let x = 0; x < n; x++) if (qr.isDark(y, x)) ctx.fillRect((x + QUIET) * unit, (y + QUIET) * unit, unit, unit);
  }, [qr, size, dpr]);

  return <canvas ref={ref} role="img" aria-label="Código QR para la app de autenticación" className="shrink-0 rounded-md [forced-color-adjust:none] [image-rendering:pixelated]" />;
}

/** La clave en grupos de 4, para escribirla a mano sin perderse. */
const groupSecret = (s: string) => s.match(/.{1,4}/g) ?? [s];

function CopyButton({ text, label = "Copiar" }: { text: string; label?: string }) {
  const [done, setDone] = useState(false);
  return (
    <button
      type="button"
      onClick={() => {
        navigator.clipboard?.writeText(text);
        setDone(true);
        setTimeout(() => setDone(false), 1400);
      }}
      className="flex items-center gap-1.5 text-[13px] text-accent-text hover:underline"
    >
      {done ? <IconCheck className="size-3.5" /> : <IconCopy className="size-3.5" />}
      {done ? "Copiado" : label}
    </button>
  );
}

/* ======================= Códigos de recuperación ======================= */

export function RecoveryCodes({ codes, onDone, doneLabel = "Terminar" }: { codes: string[]; onDone: () => void; doneLabel?: string }) {
  const [saved, setSaved] = useState(false);
  const [err, setErr] = useState(false);
  const [downloaded, setDownloaded] = useState(false);
  const download = () => {
    const txt = `UltraConsole\nCódigos de recuperación. Cada uno sirve una sola vez.\n\n${codes.join("\n")}\n`;
    const a = document.createElement("a");
    a.href = URL.createObjectURL(new Blob([txt], { type: "text/plain" }));
    a.download = "ultraconsole-codigos.txt";
    a.click();
    URL.revokeObjectURL(a.href);
    setDownloaded(true);
  };
  return (
    <div className="flex flex-col gap-4">
      <div className="grid grid-cols-2 gap-x-6 gap-y-2 rounded-lg border border-line bg-[#0c0c0c] px-5 py-4 font-mono text-[14px] tracking-wide">
        {codes.map((c) => (
          <span key={c}>{c}</span>
        ))}
      </div>
      <div className="flex items-center gap-5">
        <button type="button" onClick={download} className="flex items-center gap-1.5 text-[13px] text-accent-text hover:underline">
          {downloaded ? <IconCheck className="size-3.5" /> : <IconDownload className="size-3.5" />}
          {downloaded ? "Descargado" : "Descargar .txt"}
        </button>
        <CopyButton text={codes.join("\n")} label="Copiar todos" />
      </div>
      <div>
        <Check on={saved} onChange={(v) => (setSaved(v), setErr(false))}>
          Los guardé en un lugar seguro
        </Check>
        {err && <p className="mt-1.5 pl-6 text-[13px] text-danger">Márcalo cuando los tengas guardados: no se vuelven a mostrar.</p>}
      </div>
      <Button variant="primary" fullWidth onPress={() => (saved ? onDone() : setErr(true))}>
        {doneLabel}
      </Button>
    </div>
  );
}

/* ======================= Enlace de la app de autenticación ======================= */

type Step = "scan" | "confirm" | "codes";
const STEP_N: Record<Step, number> = { scan: 1, confirm: 2, codes: 3 };

/** Pide al servidor una clave nueva al abrirse. `initialKey` se usa cuando ya se obtuvo antes (cambio de teléfono). */
function useTwofaKey(initialKey?: TwofaKey) {
  const [key, setKey] = useState<TwofaKey | null>(initialKey ?? null);
  const [error, setError] = useState<string | null>(null);
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    if (initialKey && attempt === 0) return;
    // Solo cuenta la última petición: la clave pendiente en el servidor es la de la última llamada.
    let live = true;
    startTwofa().then(
      (k) => live && setKey(k),
      (e) => live && setError(messageOf(e)),
    );
    return () => {
      live = false;
    };
  }, [attempt]); // eslint-disable-line react-hooks/exhaustive-deps
  const reload = () => (setKey(null), setError(null), setAttempt((n) => n + 1));
  return { key, error, reload };
}

/**
 * Enlaza una app TOTP en tres pasos. La verificación queda activa al confirmar el código;
 * los códigos de recuperación los genera el servidor y se muestran una sola vez.
 */
export function TwofaSetup({ email, initialKey, onDone, onCancel, cancelLabel = "Cancelar" }: { email: string; initialKey?: TwofaKey; onDone: () => void; onCancel: () => void; cancelLabel?: string }) {
  const [step, setStep] = useState<Step>("scan");
  const { key, error: keyError, reload } = useTwofaKey(initialKey);
  const [codes, setCodes] = useState<string[]>([]);
  const [code, setCode] = useState("");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [fails, setFails] = useState(0);
  const [scope, animate] = useAnimate();
  const otpRef = useRef<HTMLInputElement>(null);

  const verify = async (value: string) => {
    if (pending) return;
    setPending(true);
    setError(null);
    try {
      setCodes(await confirmTwofa(value));
      setStep("codes");
    } catch (e) {
      // La clave caducó sin confirmarse: hay que escanear una nueva.
      if (e instanceof ApiError && e.code === "no_setup") {
        reload();
        setStep("scan");
      }
      const n = fails + 1;
      setFails(n);
      const badCode = e instanceof ApiError && e.code === "bad_code";
      setError(badCode ? (n >= 2 ? "Código incorrecto. Si sigue fallando, revisa que la hora de tu teléfono esté en automático." : "Código incorrecto.") : messageOf(e));
      setCode("");
      animate(scope.current, { x: [0, -8, 8, -5, 5, 0] }, { duration: 0.35 });
      otpRef.current?.focus();
    } finally {
      setPending(false);
    }
  };

  const head = {
    scan: { title: "Escanea el código", sub: "Con Google Authenticator, Microsoft Authenticator, 1Password u otra app TOTP." },
    confirm: { title: "Escribe el código", sub: "Los 6 dígitos que muestra la app ahora. Cambian cada 30 s." },
    codes: { title: "Guarda tus códigos de recuperación", sub: "Si pierdes el teléfono, cada uno te deja entrar una vez. No se vuelven a mostrar." },
  }[step];

  return (
    <div>
      <p className="num mb-2 text-xs text-subtle">Paso {STEP_N[step]} de 3</p>
      <h2 className="text-[20px] font-semibold tracking-tight">{head.title}</h2>
      <p className="mt-1.5 mb-6 text-[13px] text-muted">{head.sub}</p>
      <AnimatePresence mode="wait" initial={false}>
        <motion.div key={step} initial={{ opacity: 0, x: 10 }} animate={{ opacity: 1, x: 0 }} exit={{ opacity: 0, x: -10 }} transition={{ duration: 0.18, ease: EASE }}>
          {step === "scan" && (
            <div className="flex flex-col gap-5">
              <div className="flex min-h-[322px] flex-col items-center justify-center gap-4 rounded-lg border border-line bg-surface px-5 py-5">
                {key ? (
                  <>
                    <QrCode value={key.uri} />
                    <div className="w-full text-center">
                      <p className="text-xs text-subtle">¿No puedes escanear? Escribe esta clave</p>
                      <p className="mx-auto mt-1.5 grid w-fit grid-cols-4 gap-x-2.5 font-mono text-[14px] tracking-wider">
                        {groupSecret(key.secret).map((g, i) => (
                          <span key={i}>{g}</span>
                        ))}
                      </p>
                      <div className="mt-2 flex justify-center">
                        <CopyButton text={key.secret} label="Copiar clave" />
                      </div>
                    </div>
                  </>
                ) : keyError ? (
                  <div className="flex flex-col items-center gap-3 text-center">
                    <p className="text-[13px] text-danger">{keyError}</p>
                    <Button size="sm" variant="secondary" onPress={reload}>
                      Reintentar
                    </Button>
                  </div>
                ) : (
                  <Spinner size="md" />
                )}
              </div>
              {error && <p className="text-center text-[13px] text-danger">{error}</p>}
              <p className="text-center text-xs text-subtle">
                Aparecerá como <span className="text-muted">UltraConsole ({email})</span>
              </p>
              <div className="flex gap-2">
                <Button variant="secondary" onPress={onCancel}>
                  {cancelLabel}
                </Button>
                <Button variant="primary" className="flex-1" isDisabled={!key} onPress={() => (setStep("confirm"), setError(null))}>
                  Ya lo escaneé
                </Button>
              </div>
            </div>
          )}
          {step === "confirm" && (
            <form
              onSubmit={(e) => {
                e.preventDefault();
                if (code.length === 6) verify(code);
                else setError("Escribe los 6 dígitos.");
              }}
              className="flex flex-col gap-5"
            >
              <div ref={scope}>
                <InputOTP
                  ref={otpRef}
                  maxLength={6}
                  value={code}
                  onChange={(v) => (setCode(v.replace(/\D/g, "")), setError(null))}
                  onComplete={verify}
                  isInvalid={!!error}
                  isDisabled={pending}
                  autoFocus
                  inputMode="numeric"
                  autoComplete="one-time-code"
                  aria-label="Código de la app"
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
              <div className="flex gap-2">
                <Button variant="secondary" isDisabled={pending} onPress={() => (setStep("scan"), setError(null), setCode(""))}>
                  Atrás
                </Button>
                <Button type="submit" variant="primary" className="flex-1" isDisabled={pending}>
                  {pending ? <Spinner size="sm" color="current" /> : "Activar"}
                </Button>
              </div>
            </form>
          )}
          {step === "codes" && <RecoveryCodes codes={codes} onDone={onDone} />}
        </motion.div>
      </AnimatePresence>
    </div>
  );
}
