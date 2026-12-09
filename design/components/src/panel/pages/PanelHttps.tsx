import { AlertDialog, Button, Input, Label, Spinner, TextField } from "@heroui/react";
import { IconExternalLink, IconLock, IconLockOpen } from "@tabler/icons-react";
import { useEffect, useRef, useState } from "react";
import { api, messageOf } from "../api";
import { hasTwofa, useMe } from "../auth";
import { Seg } from "../setup/ui";
import { CodeField } from "./Cuenta";

type Mode = "none" | "proxy" | "auto";
type Last = { state: "running" | "ok" | "failed"; mode: Mode; domain: string; url?: string; error?: string; at: number };
type View = { mode: Mode; domain: string; url: string; listen: string; helper: boolean; last?: Last; publicIP: string; ipSource: "interface" | "internet" | ""; localIP: string };
type Phase = { kind: "idle" } | { kind: "switching"; url: string; since: number } | { kind: "done"; url: string } | { kind: "failed"; error: string } | { kind: "unknown"; url: string };

const CGNAT = /^100\.(6[4-9]|[7-9]\d|1[01]\d|12[0-7])\./;

/** El registro A que hay que crear. La IP sale de la máquina: de su interfaz o de cómo la ve Internet. */
function DnsExample({ domain, ip, src, local }: { domain: string; ip: string; src: string; local: string }) {
  const labels = domain ? domain.split(".") : [];
  const name = labels.length > 2 ? labels.slice(0, -2).join(".") : "@";
  const root = labels.length >= 2 ? labels.slice(-2).join(".") : "tudominio.com";
  const cells: [string, string, string][] = [
    ["Tipo", "A", "Dirección IPv4"],
    ["Nombre", domain ? name : "panel", name === "@" && domain ? "El dominio sin prefijo" : "Lo que va antes del dominio"],
    ["Valor", ip || "IP pública de la VPS", ip ? (src === "interface" ? "La de esta máquina" : "Con la que sale a Internet") : "Está en el panel de tu proveedor"],
    ["TTL", "Automático", "o 300 segundos"],
  ];
  return (
    <div className="border-b border-line px-5 py-4 last:border-b-0">
      <p className="text-[13.5px]">Registro DNS</p>
      <p className="mt-0.5 text-xs text-subtle">
        En el panel de tu proveedor de dominio, dentro de la zona DNS de <span className="font-mono text-muted">{root}</span>, agrega este registro:
      </p>
      <div className="mt-3 grid grid-cols-4 overflow-hidden rounded-lg border border-line text-[13px]">
        {cells.map(([k, val, alt]) => (
          <div key={k} className="border-r border-line last:border-r-0">
            <p className="border-b border-line bg-[#141414] px-3 py-1.5 text-xs text-subtle">{k}</p>
            <p className={`px-3 pt-2 font-mono ${k === "Valor" && !ip ? "text-warning" : "text-foreground"}`}>{val}</p>
            <p className="px-3 pt-0.5 pb-2 text-[11px] text-[#6b6a66]">{alt}</p>
          </div>
        ))}
      </div>
      <ul className="mt-3 flex flex-col gap-1 text-xs text-subtle">
        {src === "internet" && local && !CGNAT.test(local) && <li>Esta máquina está en una red local ({local}): en el router, redirige los puertos 80 y 443 hacia {local}.</li>}
        {src === "internet" && CGNAT.test(local) && <li className="text-warning">Tu conexión comparte la IP pública con otros clientes del proveedor (CGNAT): desde Internet no se llega a esta máquina. Usa una VPS o la opción de proxy con un túnel.</li>}
        <li>Si el dominio usa Cloudflare, deja el registro en Solo DNS (nube gris): con la nube naranja el certificado no se puede emitir.</li>
        <li>El cambio puede tardar unos minutos en verse. Si al activar dice que no llega, espera y vuelve a intentarlo.</li>
      </ul>
    </div>
  );
}

const MODE_TEXT: Record<Mode, string> = { none: "Sin cifrar", proxy: "Detrás de tu proxy", auto: "Certificado automático" };

/** HTTPS del panel: ver cómo se entra ahora y cambiarlo (lo aplica el ayudante root, con vuelta atrás si falla). */
export function PanelHttps() {
  const me = useMe();
  const twofa = hasTwofa(me);
  const [v, setV] = useState<View | null>(null);
  const [loadErr, setLoadErr] = useState("");
  const [mode, setMode] = useState<"auto" | "proxy">("auto");
  const [domain, setDomain] = useState("");
  const [confirm, setConfirm] = useState(false);
  const [pw, setPw] = useState("");
  const [code, setCode] = useState("");
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const [phase, setPhase] = useState<Phase>({ kind: "idle" });
  const live = useRef(true);
  useEffect(() => () => void (live.current = false), []);

  useEffect(() => {
    api
      .get<View>("/api/panel/https")
      .then((x) => {
        setV(x);
        if (x.mode !== "none") setMode(x.mode);
        setDomain(x.domain);
        if (x.last?.state === "running") setPhase({ kind: "switching", url: x.last.url ?? "", since: x.last.at - 1 });
      })
      .catch((e) => setLoadErr(messageOf(e)));
  }, []);

  // Mientras cambia: el panel se reinicia. Se espera a que responda la dirección nueva (con certificado válido)
  // o a que vuelva la anterior con el resultado (si falló, el ayudante deshace el cambio).
  useEffect(() => {
    if (phase.kind !== "switching") return;
    const { url, since } = phase;
    let stop = false;
    const tick = async () => {
      if (stop) return;
      if (Date.now() - since > 170_000) return setPhase({ kind: "unknown", url });
      try {
        await fetch(`${url}/api/health`, { mode: "no-cors", cache: "no-store" });
        if (location.origin !== url) return setPhase({ kind: "done", url });
      } catch {
        /* todavía no */
      }
      try {
        const x = await api.get<View>("/api/panel/https");
        if (x.last && x.last.at >= since && x.last.state !== "running") {
          setV(x);
          return setPhase(x.last.state === "ok" ? { kind: "done", url: x.last.url ?? url } : { kind: "failed", error: x.last.error ?? "No se pudo activar." });
        }
      } catch {
        /* el panel se está reiniciando */
      }
      setTimeout(tick, 3000);
    };
    const t = setTimeout(tick, 4000);
    return () => {
      stop = true;
      clearTimeout(t);
    };
  }, [phase]);

  useEffect(() => {
    if (phase.kind !== "done" || location.origin === phase.url) return;
    const t = setTimeout(() => location.assign(phase.url), 2500);
    return () => clearTimeout(t);
  }, [phase]);

  if (loadErr) return <p className="px-5 py-5 text-[13px] text-danger">{loadErr}</p>;
  if (!v)
    return (
      <div className="grid h-24 place-items-center">
        <Spinner size="sm" />
      </div>
    );

  const owner = !!me?.owner;
  const port = v.listen.split(":").pop();
  const cleanDomain = domain.trim().toLowerCase().replace(/^https?:\/\//, "").replace(/\/+$/, "");
  const validDomain = /^(?=.{4,253}$)([a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/.test(cleanDomain);
  const same = v.mode === mode && v.domain === cleanDomain;
  const target = `https://${cleanDomain}`;
  const disabledWhy = !owner ? "Solo el propietario cambia el acceso al panel." : !v.helper ? "Necesita el ayudante root: se instala con sudo ultraconsole update." : "";

  const apply = async () => {
    setBusy(true);
    setErr("");
    try {
      const since = Date.now();
      const r = await api.post<{ url: string }>("/api/panel/https", { mode, domain: cleanDomain, ...(twofa ? { code } : { password: pw }) });
      if (!live.current) return;
      setConfirm(false);
      setPw("");
      setCode("");
      setPhase({ kind: "switching", url: r.url, since });
    } catch (e) {
      setErr(messageOf(e));
    } finally {
      setBusy(false);
    }
  };

  const row = "flex min-h-[68px] items-center justify-between gap-8 border-b border-line px-5 py-3.5 last:border-b-0";
  return (
    <>
      <div className={row}>
        <div className="min-w-0">
          <p className="text-[13.5px]">Ahora</p>
          <p className="mt-0.5 truncate font-mono text-xs text-subtle">{v.url}</p>
        </div>
        <span className={`flex shrink-0 items-center gap-1.5 text-[13px] ${v.mode === "none" ? "text-danger" : "text-foreground"}`}>
          {v.mode === "none" ? <IconLockOpen className="size-4" /> : <IconLock className="size-4 text-[#199e70]" />}
          {MODE_TEXT[v.mode]}
        </span>
      </div>

      {phase.kind === "switching" && (
        <div className={row}>
          <div className="min-w-0">
            <p className="text-[13.5px]">Aplicando el cambio</p>
            <p className="mt-0.5 text-xs text-subtle">El panel se reinicia. Si {phase.url} no responde con un certificado válido en 2 minutos, vuelve solo a como estaba.</p>
          </div>
          <Spinner size="sm" />
        </div>
      )}
      {phase.kind === "done" && (
        <div className={row}>
          <div className="min-w-0">
            <p className="text-[13.5px] text-[#4fc79a]">HTTPS activo</p>
            <p className="mt-0.5 text-xs text-subtle">Te llevamos a {phase.url}. Ahí tendrás que iniciar sesión de nuevo.</p>
          </div>
          <Button size="sm" variant="secondary" onPress={() => location.assign(phase.url)}>
            <IconExternalLink /> Abrir
          </Button>
        </div>
      )}
      {phase.kind === "failed" && (
        <div className={row}>
          <div className="min-w-0">
            <p className="text-[13.5px] text-danger">No se activó; el panel sigue como estaba</p>
            <p className="mt-0.5 text-xs text-subtle">{phase.error}</p>
          </div>
          <Button size="sm" variant="ghost" onPress={() => setPhase({ kind: "idle" })}>
            Entendido
          </Button>
        </div>
      )}
      {phase.kind === "unknown" && (
        <div className={row}>
          <div className="min-w-0">
            <p className="text-[13.5px] text-warning">No se pudo confirmar desde aquí</p>
            <p className="mt-0.5 text-xs text-subtle">Prueba abrir {phase.url}. Si no carga, el panel volvió a la dirección anterior: recarga esta página.</p>
          </div>
          <Button size="sm" variant="secondary" onPress={() => location.assign(phase.url)}>
            <IconExternalLink /> Abrir
          </Button>
        </div>
      )}

      {(phase.kind === "idle" || phase.kind === "failed") && (
        <>
          <div className={row}>
            <div className="min-w-0">
              <p className="text-[13.5px]">Cómo llega el certificado</p>
              <p className="mt-0.5 text-xs text-subtle">
                {mode === "auto"
                  ? "El panel pide el certificado a Let's Encrypt y lo renueva solo. Necesita los puertos 80 y 443 libres."
                  : `Caddy, Nginx o Cloudflare ponen el certificado y envían el tráfico a 127.0.0.1:${port}. El panel deja de responder por IP.`}
              </p>
            </div>
            <Seg
              id="https-mode"
              value={mode}
              onChange={setMode}
              options={[
                ["auto", "Automático"],
                ["proxy", "Mi proxy"],
              ]}
            />
          </div>
          <div className={row}>
            <div className="min-w-0">
              <p className="text-[13.5px]">Dominio</p>
              <p className={`mt-0.5 text-xs ${cleanDomain && !validDomain ? "text-danger" : "text-subtle"}`}>
                {cleanDomain && !validDomain ? "Escribe solo el dominio, por ejemplo panel.midominio.com." : mode === "auto" ? "Con un registro A hacia la IP pública de esta máquina." : "El que ya sirve tu proxy."}
              </p>
            </div>
            <TextField aria-label="Dominio" value={domain} onChange={setDomain} isDisabled={!!disabledWhy} className="w-64">
              <Input className="font-mono" placeholder="panel.midominio.com" autoComplete="off" spellCheck={false} />
            </TextField>
          </div>
          {mode === "auto" && <DnsExample domain={validDomain ? cleanDomain : ""} ip={v.publicIP} src={v.ipSource} local={v.localIP} />}
          <div className={row}>
            <p className="text-xs text-subtle">{disabledWhy}</p>
            <Button size="sm" variant="primary" isDisabled={!!disabledWhy || !validDomain || same} onPress={() => (setErr(""), setConfirm(true))}>
              <IconLock /> {v.mode === "none" ? "Activar HTTPS" : "Cambiar"}
            </Button>
          </div>
        </>
      )}

      <AlertDialog.Backdrop isOpen={confirm} onOpenChange={(o) => !o && !busy && setConfirm(false)}>
        <AlertDialog.Container>
          <AlertDialog.Dialog className="sm:max-w-[460px]">
            <AlertDialog.Header>
              <AlertDialog.Icon status="warning" />
              <AlertDialog.Heading>Pasar el panel a {target}</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="flex flex-col gap-3 text-sm text-muted">
              <ul className="flex list-disc flex-col gap-1.5 ps-4 text-[13px]">
                <li>El panel se reinicia; los servidores de Minecraft siguen funcionando.</li>
                <li>Desde ahora se entra por {target}{v.mode === "none" ? `, ya no por ${v.url}` : ""}, con una sesión nueva.</li>
                <li>Si en 2 minutos no responde con un certificado válido, vuelve solo a la configuración actual.</li>
              </ul>
              {twofa ? (
                <div className="flex flex-col gap-2">
                  <span className="text-[13px] text-foreground">Tu código de la app</span>
                  <CodeField value={code} onChange={(x) => (setCode(x), setErr(""))} invalid={!!err} disabled={busy} />
                </div>
              ) : (
                <TextField value={pw} onChange={(x) => (setPw(x), setErr(""))} type="password" isDisabled={busy} autoFocus>
                  <Label>Tu contraseña</Label>
                  <Input />
                </TextField>
              )}
              {err && <p className="text-[13px] text-danger">{err}</p>}
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button variant="secondary" isDisabled={busy} onPress={() => setConfirm(false)}>
                Cancelar
              </Button>
              <Button variant="primary" isPending={busy} isDisabled={twofa ? code.length < 6 : !pw} onPress={() => void apply()}>
                {({ isPending }) => (
                  <>
                    {isPending && <Spinner color="current" size="sm" />}
                    {isPending ? "Comprobando el dominio" : "Cambiar"}
                  </>
                )}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </>
  );
}
