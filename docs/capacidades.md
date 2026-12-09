# UltraConsole · Qué puede hacer el panel

Este análisis cubre solo funciones de administración, para **un solo servidor**. El panel corre por encima del `.jar` del servidor: lo arranca como proceso propio y lo controla.

- **Plataformas:** Spigot, Paper, Purpur y Folia.
- **Fuera de alcance por ahora:** sistemas de permisos, sanciones, economía y chat de plugins de terceros. Cada servidor usa los suyos y no vamos a adaptarnos a cada uno.

Las notas marcadas con **verificar** todavía no están confirmadas en la documentación oficial y hay que probarlas en un servidor real.

---

## 0. Por dónde se conecta el panel al servidor

Son los canales que existen sin instalar nada en el servidor.

| Canal | Qué da | Desde |
|---|---|---|
| **Proceso propio** (el panel lanza `java -jar`) | Iniciar, detener, forzar cierre, reinicio automático si se cae, consola en vivo (stdout) y envío de comandos (stdin), uso de CPU y RAM del proceso | Todas |
| **Archivos del servidor** | `server.properties`, listas JSON (`whitelist.json`, `ops.json`, `banned-*.json`, `usercache.json`), mundos, `level.dat`, `playerdata/`, `stats/`, `advancements/`, `logs/`, `crash-reports/`, configs YAML, `plugins/` | Todas |
| **Protocolo de administración de Minecraft** | API oficial **JSON-RPC por WebSocket** con autenticación por token y TLS. Gestiona jugadores, lista blanca, operadores, bans, ajustes del servidor y gamerules, y permite guardar, detener o enviar mensajes. **Manda eventos en vivo**: jugador entró o salió, cambios en listas, servidor iniciando, guardando o deteniéndose | Java **1.21.9+**. Se activa con `management-server-enabled=true`. **Verificar** que Paper, Purpur y Folia lo mantengan |
| **RCON** | Ejecutar comandos y leer su respuesta por red | Todas, como respaldo en versiones viejas |
| **Server List Ping / Query** | Jugadores conectados, MOTD, versión, ícono. Query además da la lista completa de jugadores y de plugins | Todas (Query requiere `enable-query=true`) |
| **JVM** | Memoria heap y recolector de basura (con JMX), grabaciones de rendimiento (`/jfr`) | Todas |
| **APIs de descargas** (las usa el panel, no el servidor) | Versiones y builds de Paper, Folia y Purpur para instalar o actualizar | — |

**Decidido: se soportan también versiones anteriores a 1.21.9.** El panel usa "adaptadores" según la versión detectada al arrancar:
- **1.21.9 o superior**: protocolo de administración, con consola y archivos como complemento.
- **Anteriores**: lectura de consola y logs, RCON y archivos. Las mismas pantallas, con datos menos "en vivo" donde haga falta.

### Qué cambia según la versión

Las fechas marcadas con **verificar** se confirman al implementar.

| Función | Desde | Notas |
|---|---|---|
| Protocolo de administración | 1.21.9 | Antes: logs + RCON |
| `/tick query` (TPS vanilla) | 1.20.3 | Antes: `/tps` de Spigot, Paper o Purpur |
| `/jfr` | 1.18 | Antes: JFR por flags de Java |
| spark incluido en Paper | 1.21 | Antes: spark como plugin aparte, opcional |
| Datapacks | 1.13 | No existen en 1.12 y anteriores |
| Formato de `stats/*.json` | 1.13 cambió | Hay que leer dos formatos (antes y después de 1.13) |
| Nombres de bloques e ítems (comandos `give`, etc.) | 1.13 cambió | IDs numéricos antes de 1.13 |
| Gamerules disponibles | Varía | El panel debe pedir la lista al servidor, no tenerla fija |
| Folia | 1.19.4 (**verificar**) | No existe para versiones anteriores |
| Java requerido | 8 en versiones viejas → 17 → 21 en las recientes (**verificar** cada salto) | El panel elige o avisa qué Java usar |

**Decidido: se soporta desde 1.8**, igual que sofyCore. Esto implica:

- **Tres épocas que el panel debe distinguir**:
  - **1.8–1.11**: logros viejos (*achievements*) dentro de `stats/`.
  - **1.12**: llegan los *advancements*.
  - **1.13 en adelante**: formato nuevo de estadísticas, nombres de ítems y bloques con ID de texto, datapacks.
- **Funciones que no existen en versiones viejas**: el panel las oculta o las marca como "no disponible en esta versión", en lugar de fallar.
  - `/mspt`, spark incluido, `/tick`, `/jfr`, datapacks, protocolo de administración.
  - Varios subcomandos de `/paper`.
- **Sí existen desde 1.8**: consola, RCON, Query, `whitelist.json`, `ops.json`, `usercache.json`, `/tps` (Spigot/Paper), `/tellraw`, `/title`, gamerules básicas, respaldos con `save-off`/`save-all`/`save-on`.
- **Java**: el panel debe poder usar varias versiones de Java a la vez (Java 8 para 1.8–1.16, y versiones más nuevas después). Lo ideal es detectar o descargar la correcta según la versión de Minecraft.
- **Plataformas por versión** (**verificar**): Paper (antes PaperSpigot) tiene 1.8.8. Purpur empieza en versiones más recientes. Folia solo en versiones modernas.
- **Plugin propio** (fase 3): si se quiere en 1.8, hay que compilarlo contra la API de 1.8 y adaptar por versión. Ver punto 2.

---

## 1. Nativo: sin plugins

### 1.1 Control del servidor
- Iniciar, detener (guardando antes), reiniciar y forzar cierre si se cuelga.
- **Reinicio automático** si el proceso muere o hay un crash, con límite de intentos.
- Estado en vivo: detenido, iniciando, en línea, deteniéndose, caído. Sale del proceso y del protocolo (`server/started`, `stopping`…) o de las líneas `Done (…)!` del log.
- Memoria asignada (`-Xms`/`-Xmx`), flags de Java (preset tipo Aikar), versión de Java a usar.
- Aceptar el EULA desde el panel.
- Tiempo encendido y número de reinicios o caídas.

### 1.2 Consola
- Salida en vivo con colores por nivel (INFO, WARN, ERROR), búsqueda y filtros.
- Enviar comandos, con historial.
- Respuestas de comandos dentro del panel, vía consola o RCON.
- Detección de patrones: `Can't keep up!`, excepciones, plugins que no cargaron, ciclos de guardado.
- *Sin autocompletado real*: el servidor no lo expone. Ver plugin, punto 2.

### 1.3 Rendimiento y salud
| Dato | Cómo | Dónde |
|---|---|---|
| CPU y RAM del proceso, disco por carpeta | Sistema operativo | Todas |
| Heap de Java y pausas del GC | JMX | Todas |
| TPS | `/tps` | Spigot, Paper, Purpur. Folia: **verificar**, el tick es por región |
| MSPT | `/mspt` | Paper, Purpur. Folia: **verificar** |
| TPS y MSPT en vanilla | `/tick query` | Vanilla 1.20.3+ (**deshabilitado en Folia**) |
| Perfil de rendimiento | **spark** viene incluido en Paper desde 1.21 (`/spark profiler`, `/spark health`) | Paper (y forks: **verificar** Purpur y Folia) |
| Entidades y chunks por zona, mob caps, cargas síncronas | `/paper entity`, `/paper chunkinfo`, `/paper mobcaps`, `/paper syncloadinfo` | Paper, Purpur, Folia (**verificar** en Folia) |
| Volcado de memoria | `/paper heap` | Paper y forks |
| Grabación JFR | `/jfr start/stop` | Vanilla 1.18+ |

Con esto el panel puede mostrar gráficas en el tiempo, guardando las lecturas periódicas, y alertas como "TPS bajo durante 5 min" o "RAM al 90 %".

### 1.4 Jugadores
- **Conectados ahora**: por el protocolo (lista y eventos de entrada y salida) o por `list` y el log.
- **Historial de sesiones**: entradas y salidas desde el protocolo o los logs, guardadas por el panel. Incluye la IP que muestra el log al entrar.
- **Todos los que han entrado**: `usercache.json` y los archivos de `playerdata/`.
- **Ficha de jugador**, desde archivos:
  - Estadísticas de `stats/<uuid>.json`: tiempo jugado, muertes, bloques y distancia.
  - Logros de `advancements/<uuid>.json`.
  - Última posición, dimensión, modo de juego, vida y XP, desde `playerdata/<uuid>.dat` (NBT).
  - Inventario de solo lectura. Para jugadores conectados, solo es exacto después de un guardado.
- **Acciones**: expulsar, mensaje privado, cambiar modo de juego, teletransportar, dar objetos, efectos, limpiar inventario. Son comandos vanilla.
- *Sin ping por jugador*, salvo en Purpur con `/ping`.

### 1.5 Acceso al servidor
- **Lista blanca**: activar o desactivar, agregar y quitar, y forzarla. Vía protocolo, comando o `whitelist.json`.
- **Operadores**: agregar, quitar y nivel de permiso (`ops.json`, protocolo).
- **Bans nativos de vanilla** (`banned-players.json`, `banned-ips.json`): solo lo básico que trae el juego. No se integra con plugins de sanciones.
- **Modo mantenimiento simple**: activar la lista blanca y cambiar el MOTD.

### 1.6 Ajustes
- **Editor de `server.properties`** con campos explicados y validados: dificultad, modo de juego, PvP, jugadores máximos, distancia de vista y simulación, MOTD, semilla, spawn protection, resource pack, RCON y Query…
  - Desde 1.21.9, varios se cambian **en caliente** sin reiniciar por el protocolo (`serversettings`).
  - Los demás requieren reinicio, y el panel lo avisa.
- **Gamerules**: ver y cambiar todas (protocolo o `/gamerule`). En Folia se manejan en la región global.
- **Configs de cada plataforma** (YAML), con editor y descripciones:
  - Spigot: `spigot.yml`, `bukkit.yml`, `commands.yml`.
  - Paper: `config/paper-global.yml`, `paper-world-defaults.yml` y los de cada mundo.
  - Purpur: `purpur.yml`.
  - Folia: los de Paper, más `threaded-regions.threads`.
- **Ícono del servidor**: subir una imagen y que el panel la convierta a `server-icon.png` de 64×64.

### 1.7 Mundos
- Listar mundos y dimensiones con su tamaño en disco.
- Leer `level.dat`: semilla, spawn, versión, hora, clima, gamerules guardadas.
- Subir un mundo (zip), descargarlo, reemplazarlo.
- Regenerar un mundo o solo una dimensión, por ejemplo resetear el End o el Nether. Requiere detener el servidor.
- Borde del mundo (`/worldborder`), spawn (`/setworldspawn`), hora y clima.
- *Sin pregeneración nativa*. Ver plugin, punto 2.

### 1.8 Respaldos
- Respaldo en caliente: `save-off` → `save-all flush` → comprimir → `save-on`. Desde 1.21.9 se puede guardar con `server/save` del protocolo.
  - **Folia deshabilita `save-all`**. Ahí el respaldo debe ser en frío (deteniendo el servidor) o por el protocolo (**verificar**).
- Respaldo completo o por mundo, con retención: guardar los últimos N o por días.
- Restaurar: detener, reemplazar e iniciar.
- Descargar respaldos y ver su tamaño, duración y si fallaron.

### 1.9 Datapacks y resource pack
- Subir o quitar datapacks en `world/datapacks`, y activarlos o desactivarlos (`/datapack`, **deshabilitado en Folia**).
- Resource pack del servidor: URL, SHA-1 (el panel lo puede calcular), si es obligatorio y el mensaje.

### 1.10 Plugins (como archivos)
Sin plugin propio, el panel maneja los plugins como archivos `.jar`:
- Listar los `.jar` de `plugins/` leyendo su `plugin.yml` o `paper-plugin.yml`: nombre, versión, autor, dependencias, y si soporta Folia (`folia-supported`).
- Subir, quitar, desactivar (sacarlo de la carpeta) y actualizar. Los cambios aplican al reiniciar.
- Buscar actualizaciones en Hangar, Modrinth o SpigotMC por nombre o ID.
- Detectar en el log qué plugins cargaron y cuáles fallaron.
- Carpetas de configuración de cada plugin, en el editor de archivos.
- *No se adapta a la lógica de ningún plugin*. Solo los administra como archivos.

### 1.11 Versiones
- Ver la versión y el build actuales (`/version` o el nombre del jar).
- Instalar o actualizar Paper, Purpur o Folia desde sus APIs, con aviso de build nuevo.
- Cambiar de plataforma, por ejemplo Paper → Purpur, con respaldo previo automático.
- Avisos de compatibilidad: versión de Java requerida, y plugins sin `folia-supported` al pasar a Folia (no cargarán).

### 1.12 Tareas programadas
Las ejecuta el panel, no el servidor:
- Reinicio diario con avisos previos en el chat (`say` o `tellraw` a los 5 min, 1 min y 10 s).
- Respaldos programados.
- Comandos y mensajes programados.
- Historial de ejecuciones: correcta o fallida, y cuánto tardó.

### 1.13 Registros e incidentes
- Historial de logs (`logs/*.log.gz`) con búsqueda por fecha y texto.
- **Crash reports** (`crash-reports/`) con resumen: causa, hilo y plugin probable.
- Línea de tiempo de eventos: inicios, caídas, reinicios, respaldos, cambios de ajustes hechos desde el panel.

### 1.14 Archivos
- Explorador de archivos del servidor: ver, editar (YAML, JSON, properties, con validación), subir, descargar, comprimir y descomprimir, papelera.
- Protección de archivos sensibles: no mostrar contraseñas de RCON ni el token del protocolo.

### 1.15 Limitaciones de lo nativo
- Sin protocolo (antes de 1.21.9), los eventos dependen de leer el log. Funciona, pero es más frágil si un plugin cambia el formato.
- Sin datos vivos de jugadores: posición, vida o inventario en tiempo real. Solo lo que se guarda en disco.
- Sin ping por jugador (salvo Purpur), sin autocompletado de comandos, sin estado real de los plugins (activo o con error), solo lo que dice el log.
- En Folia hay comandos deshabilitados: `datapack`, `tick`, `perf`, `save-all`, `scoreboard`, `function`, `reload`, entre otros.

---

## 2. Expansiones con un plugin propio (opcional)

Sería un plugin ligero de UltraConsole que se conecta al panel. El panel debe funcionar completo sin él y solo ganar funciones si está instalado.

- **Compatibilidad**: el mismo jar para Spigot, Paper, Purpur y Folia. En Folia se declara `folia-supported: true` y se usan sus planificadores por región. Ojo: declararlo no basta, hay que programarlo así.
- **No toca permisos ni sanciones** de otros plugins.

### 2.1 Eventos y datos en vivo
- Eventos estructurados en cualquier versión: entrada y salida (con IP, versión y marca del cliente), chat, muertes con causa, logros, comandos ejecutados por jugadores, expulsiones.
- **Jugadores en vivo**: ping, mundo y coordenadas, vida y hambre, modo de juego, tiempo AFK, tiempo de sesión exacto.
- **Inventario y ender chest** en vivo: ver y editar desde el panel.
- Teletransporte desde el panel (a jugador, a coordenadas, al spawn).

### 2.2 Rendimiento a fondo
- TPS y MSPT **por mundo**, y en Folia **por región**.
- Entidades, chunks y tile entities por mundo. **Top de chunks más pesados**, con botón para teletransportarse ahí.
- Integración con spark: generar un perfil desde el panel y ver el resumen sin salir.
- Alertas precisas, por ejemplo "este chunk tiene 1 200 entidades".

### 2.3 Consola mejorada
- **Autocompletado real**, con el árbol de comandos del servidor (vanilla y de plugins).
- Validar el comando antes de enviarlo.
- Paleta de comandos del servidor (Ctrl K) con sugerencias.

### 2.4 Mundos
- Cargar y descargar mundos extra, y crear mundos nuevos (normal, plano, vacío) sin reiniciar.
- **Pregeneración de chunks** con progreso en el panel, muy recomendada en Folia.
- Mapa simple en 2D: posiciones de jugadores, borde del mundo, zonas cargadas.

### 2.5 Plugins (estado real)
- Estado real de cada plugin: activo, desactivado o con error al cargar, con el error.
- Comandos que registra cada plugin y sus dependencias.
- Recargar un plugin. **Riesgoso**: se marcaría como avanzado.

### 2.6 Comunicación
- Mensajes con formato (MiniMessage): chat, título, action bar y bossbar, con vista previa en el panel.
- Anuncios programados con rotación.
- **Modo mantenimiento real**: bloquea entradas con mensaje propio, y deja pasar a quienes estén en una lista del panel.

---

## 3. Propuesta de orden

1. **Base nativa**:
   - Control del proceso, consola y métricas.
   - Jugadores (protocolo o logs), lista blanca y operadores.
   - Ajustes (`server.properties`, gamerules, YAML).
   - Mundos, respaldos, archivos, versiones y tareas programadas.
2. **Protocolo de administración** (1.21.9+): eventos en vivo y cambios en caliente, con logs y RCON como respaldo.
3. **Plugin de UltraConsole**: datos vivos de jugadores, rendimiento por mundo o región, autocompletado, pregeneración y mantenimiento.

### Por verificar en un servidor de prueba
- Que Paper, Purpur y Folia mantengan el protocolo de administración.
- Qué devuelven `/tps` y `/mspt` en Folia.
- Si spark viene incluido en Purpur y Folia.
- Cómo hacer respaldos en caliente en Folia sin `save-all`.
