package install

import (
	"errors"
	"fmt"
	"os"

	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/lipgloss"
	"golang.org/x/term"

	"ultraconsole/internal/updater"
)

var warn = lipgloss.NewStyle().Foreground(lipgloss.Color("#D29922"))

var changeLabel = map[string]string{"breaking": "Incompatible", "security": "Seguridad", "feature": "Nuevo", "fix": "Corrección", "perf": "Rendimiento", "other": "Otros"}

func confirm(q, yes string) (bool, error) {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return false, errors.New("sin terminal interactiva: agrega --yes para confirmar")
	}
	ok := true
	err := huh.NewConfirm().Title(q).Affirmative(yes).Negative("Cancelar").Value(&ok).WithTheme(theme()).WithKeyMap(keys()).Run()
	if errors.Is(err, huh.ErrUserAborted) {
		return false, nil
	}
	return ok, err
}

// AskUpgrade muestra qué se instala y pide confirmación.
func AskUpgrade(from, to updater.Info, m *updater.Manifest, agent bool) (bool, error) {
	what := "el panel"
	if agent {
		what = "el agente"
	}
	fmt.Println()
	fmt.Println("  " + title.Render("Actualizar UltraConsole"))
	fmt.Println()
	fmt.Printf("  %s %s\n", muted.Render(fmt.Sprintf("%-11s", "Instalada")), from)
	fmt.Printf("  %s %s\n", muted.Render(fmt.Sprintf("%-11s", "Nueva")), bold.Render(to.String()))
	if m != nil {
		if len(m.Breaking) > 0 {
			fmt.Println()
			fmt.Println("  " + warn.Render("Cambios incompatibles:"))
			for _, b := range m.Breaking {
				fmt.Println("    - " + b)
			}
		}
		if len(m.Changes) > 0 {
			fmt.Println()
			for i, c := range m.Changes {
				if i == 12 {
					fmt.Printf("    %s\n", muted.Render(fmt.Sprintf("y %d cambios más en %s", len(m.Changes)-12, m.ReleaseURL)))
					break
				}
				fmt.Printf("    %s %s\n", muted.Render(fmt.Sprintf("%-12s", changeLabel[c.Type])), c.Text)
			}
		}
	}
	fmt.Println()
	if agent {
		fmt.Println("  " + muted.Render("Se reemplaza el binario y se reinicia el agente. Los servidores siguen encendidos."))
	} else {
		fmt.Println("  " + muted.Render("Antes se respaldan el binario, la configuración y la base de datos. Si el panel no"))
		fmt.Println("  " + muted.Render("arranca con la versión nueva, vuelve solo a la anterior. Los servidores siguen encendidos."))
	}
	fmt.Println()
	return confirm(fmt.Sprintf("¿Actualizar %s a %s?", what, to), "Actualizar")
}

// AskRollback advierte antes de volver a una versión anterior.
func AskRollback(cur, target updater.Info) (bool, error) {
	fmt.Println()
	fmt.Println("  " + title.Render("Volver a una versión anterior"))
	fmt.Println()
	fmt.Printf("  %s %s\n", muted.Render(fmt.Sprintf("%-11s", "Instalada")), cur)
	fmt.Printf("  %s %s\n", muted.Render(fmt.Sprintf("%-11s", "Vuelve a")), bold.Render(target.String()))
	fmt.Println()
	fmt.Println("  " + warn.Render("No es lo recomendado y corre por tu cuenta: las versiones anteriores pueden tener fallos"))
	fmt.Println("  " + warn.Render("de seguridad ya corregidos."))
	fmt.Println("  " + muted.Render("Se restauran binario, configuración y base de datos tal como estaban en el respaldo: lo que"))
	fmt.Println("  " + muted.Render("cambió en el panel desde entonces (cuentas, roles, ajustes) se pierde. Antes se respalda el"))
	fmt.Println("  " + muted.Render("estado actual, así que se puede deshacer. Los servidores y sus archivos no se tocan."))
	fmt.Println()
	return confirm(fmt.Sprintf("¿Volver a %s?", target), "Volver")
}
