import { useEffect, useState } from "react";
import { panelVersion } from "./api";

export function PanelVersion() {
  const [v, setV] = useState("");
  useEffect(() => {
    panelVersion().then(setV, () => {});
  }, []);
  return <span className="num">UltraConsole{v && ` ${v}`}</span>;
}
