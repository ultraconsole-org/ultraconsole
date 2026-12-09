import { Component, type ErrorInfo, type ReactNode } from "react";

/* Si una página falla al dibujarse, se muestra esto en vez de dejar la pantalla en negro.
   Al cambiar de ruta (atrás, un enlace) se vuelve a intentar. */
export class Crash extends Component<{ children: ReactNode }, { error: Error | null }> {
  state = { error: null as Error | null };

  static getDerivedStateFromError(error: Error) {
    return { error };
  }

  componentDidCatch(error: Error, info: ErrorInfo) {
    console.error("UltraConsole: la página falló", error, info.componentStack);
  }

  componentDidMount() {
    window.addEventListener("popstate", this.reset);
  }

  componentWillUnmount() {
    window.removeEventListener("popstate", this.reset);
  }

  reset = () => {
    if (this.state.error) this.setState({ error: null });
  };

  go = (to: string) => {
    history.pushState({}, "", to);
    window.dispatchEvent(new PopStateEvent("popstate"));
  };

  render() {
    const e = this.state.error;
    if (!e) return this.props.children;
    return (
      <div className="flex min-h-dvh flex-col items-center justify-center gap-3 bg-background px-6 text-center">
        <p className="text-[15px] font-medium">Esta página falló al cargar</p>
        <p className="max-w-md text-[13px] text-muted">Lo demás del panel sigue funcionando. Tus servidores no se vieron afectados.</p>
        <p className="max-w-md truncate font-mono text-xs text-subtle">{e.message}</p>
        <div className="mt-2 flex gap-2">
          <button onClick={() => history.back()} className="h-8 rounded-md border border-line px-3 text-[13px] text-muted transition-colors hover:text-foreground">
            Volver
          </button>
          <button onClick={() => this.go("/servidores")} className="h-8 rounded-md border border-line px-3 text-[13px] text-muted transition-colors hover:text-foreground">
            Ir a Servidores
          </button>
          <button onClick={() => location.reload()} className="h-8 rounded-md bg-accent px-3 text-[13px] font-medium text-white transition-opacity hover:opacity-90">
            Recargar
          </button>
        </div>
      </div>
    );
  }
}
