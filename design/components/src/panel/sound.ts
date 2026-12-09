/* Sonido de los avisos: dos notas cortas y suaves, generadas en el navegador (sin archivos de audio).
   Sube para lo bueno o informativo y baja para errores y advertencias. Dura menos de medio segundo. */

const KEY = "uc-notif-sound";
let ctx: AudioContext | null = null;

export const soundOn = () => localStorage.getItem(KEY) !== "0";
export const setSoundOn = (v: boolean) => localStorage.setItem(KEY, v ? "1" : "0");

function audio() {
  if (!ctx) {
    const AC = window.AudioContext ?? (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
    if (!AC) return null;
    ctx = new AC();
  }
  if (ctx.state === "suspended") void ctx.resume();
  return ctx;
}

// Los navegadores solo dejan sonar audio después de que la persona tocó la página: se prepara en el primer toque.
if (typeof window !== "undefined") {
  const wake = () => {
    audio();
    window.removeEventListener("pointerdown", wake);
    window.removeEventListener("keydown", wake);
  };
  window.addEventListener("pointerdown", wake);
  window.addEventListener("keydown", wake);
}

function note(c: AudioContext, freq: number, at: number, len: number, peak: number) {
  const o = c.createOscillator();
  const g = c.createGain();
  o.type = "sine";
  o.frequency.setValueAtTime(freq, at);
  g.gain.setValueAtTime(0.0001, at);
  g.gain.exponentialRampToValueAtTime(peak, at + 0.012);
  g.gain.exponentialRampToValueAtTime(0.0001, at + len);
  o.connect(g).connect(c.destination);
  o.start(at);
  o.stop(at + len + 0.02);
}

let last = 0;
/** Suena una vez aunque lleguen varios avisos juntos. `force` ignora el ajuste (para probarlo). */
export function chime(kind: "error" | "warn" | "ok" | "info" = "info", force = false) {
  if (!force && !soundOn()) return;
  const now = Date.now();
  if (now - last < 1500) return;
  last = now;
  const c = audio();
  if (!c || c.state !== "running") return;
  const t = c.currentTime + 0.01;
  const bad = kind === "error" || kind === "warn";
  const [a, b] = bad ? [659.25, 523.25] : [783.99, 1046.5];
  note(c, a, t, 0.22, 0.045);
  note(c, b, t + 0.09, 0.3, 0.04);
}
