import { toast } from "@heroui/react";
import { api, messageOf } from "./api";

export const sizeOf = (n: number) => (n >= 1 << 30 ? `${(n / (1 << 30)).toFixed(1)} GB` : `${Math.max(1, Math.round(n / (1 << 20)))} MB`);
const zipping = new Set<string>();
/** Comprime la carpeta entera como un respaldo, en segundo plano: sigue aunque se cambie de página. */
export async function zipServer(id: string, name: string) {
  if (zipping.has(id)) return void toast("Ya se está comprimiendo", { description: name });
  const srv = `/api/servers/${encodeURIComponent(id)}`;
  let job: string;
  try {
    ({ job } = await api.post<{ job: string }>(`${srv}/archive`, {}));
  } catch (e) {
    return void toast.danger("No se pudo comprimir", { description: messageOf(e) });
  }
  zipping.add(id);
  const key = toast(`Comprimiendo ${name}`, { description: "Puede tardar un rato. Sigue en segundo plano; te aviso al terminar.", isLoading: true, timeout: 0 });
  try {
    for (;;) {
      await new Promise((r) => setTimeout(r, 2000));
      const j = await api.get<{ done: boolean; error?: string; result?: { backup?: string; size?: number } }>(`/api/jobs/${encodeURIComponent(job)}`);
      if (!j.done) continue;
      toast.close(key);
      if (j.error) throw new Error(j.error);
      const bid = j.result?.backup;
      toast.success(`${name}.zip listo`, {
        description: `${sizeOf(j.result?.size ?? 0)} · también queda en Respaldos`,
        timeout: 0,
        actionProps: bid
          ? {
              children: "Descargar",
              onPress: () => {
                const a = document.createElement("a");
                a.href = `${srv}/backups/${encodeURIComponent(bid)}/download`;
                a.download = "";
                document.body.appendChild(a);
                a.click();
                a.remove();
              },
            }
          : undefined,
      });
      return;
    }
  } catch (e) {
    toast.close(key);
    toast.danger("No se pudo comprimir", { description: messageOf(e) });
  } finally {
    zipping.delete(id);
  }
}

