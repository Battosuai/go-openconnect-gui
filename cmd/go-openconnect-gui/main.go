// openconnect-gui: a desktop front-end for openconnect. `--check` runs the
// system checks headless and exits 0 when all pass.
package main

import (
	"fmt"
	"os"
	"slices"

	"fyne.io/fyne/v2/app"

	"github.com/Battosuai/go-openconnect-gui/internal/config"
	"github.com/Battosuai/go-openconnect-gui/internal/preflight"
	"github.com/Battosuai/go-openconnect-gui/internal/ui"
)

func main() {
	if slices.Contains(os.Args[1:], "--check") {
		cfg := config.Load()
		ok := true
		for _, c := range preflight.Run(cfg) {
			mark := "✓"
			if !c.OK {
				mark, ok = "✗", false
			}
			fmt.Printf("%s %s — %s\n", mark, c.Name, c.Detail)
		}
		if !ok {
			fmt.Println("\nFix the failing checks (see Setup in the app or the README), then re-run.")
			os.Exit(1)
		}
		return
	}
	ui.New(app.NewWithID("io.github.battosuai.go_openconnect_gui")).ShowAndRun()
}
