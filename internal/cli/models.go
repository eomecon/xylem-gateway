package cli

import (
	"fmt"
	"os"

	"github.com/eomecon/xylem-gateway/internal/i18n"
	"github.com/eomecon/xylem-gateway/internal/modelspec"
)

// RunModels lists the local model table, or syncs it from models.dev.
// Nothing is kept in this repo: the numbers come from the public catalog, so a
// new model needs no code change and no rebuild — just `xylem models sync`.
func RunModels(args []string) int {
	sync := false
	from := ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch a {
		case "sync", "update":
			sync = true
		case "--from", "-f":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, i18n.T("models.usage"))
				return 2
			}
			from = args[i+1]
			i++
		case "list", "ls":
		case "-h", "--help", "help":
			fmt.Println(i18n.T("models.usage"))
			return 0
		default:
			fmt.Fprintf(os.Stderr, i18n.Tf("models.unknown_arg"), a)
			fmt.Fprintln(os.Stderr, i18n.T("models.usage"))
			return 2
		}
	}

	if sync {
		p, n, err := modelspec.Sync(from)
		if err != nil {
			fmt.Fprintf(os.Stderr, i18n.Tf("models.sync_failed"), err)
			return 1
		}
		fmt.Printf(i18n.Tf("models.sync_ok"), n, p)
		fmt.Printf(i18n.Tf("models.sync_source"), modelspec.Info().Source)
		return 0
	}

	if modelspec.NeedsSync() {
		fmt.Fprint(os.Stderr, i18n.T("models.sync_auto"))
		if _, err := modelspec.EnsureLocal(); err != nil {
			fmt.Fprintf(os.Stderr, i18n.Tf("models.sync_failed"), err)
			return 1
		}
	}

	specs := modelspec.All()
	fmt.Printf(i18n.Tf("models.header"), len(specs))
	if len(specs) == 0 {
		fmt.Fprintln(os.Stderr, i18n.T("models.empty"))
		return 1
	}
	for _, s := range specs {
		fmt.Printf("  %-24s  %-32s %9d %8d  %s\n", s.ID, displayLabel(s.Display), s.Input, s.Output, imageLabel(s.Image))
	}
	if m := modelspec.Info(); m.Source != "" {
		fmt.Printf(i18n.Tf("models.meta"), m.Source, m.FetchedAt, modelspec.LocalPath())
	} else {
		fmt.Printf(i18n.Tf("models.local"), modelspec.LocalPath())
	}
	return 0
}

func imageLabel(ok bool) string {
	if ok {
		return i18n.T("models.image_yes")
	}
	return i18n.T("models.image_no")
}

// displayLabel shows the table's human name, or "-" when the family has none.
func displayLabel(display string) string {
	if display == "" {
		return "-"
	}
	return display
}
