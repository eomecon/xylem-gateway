package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/eomecon/xylem-gateway/internal/skillfile"
)

// RunToolkit implements `xylem toolkit [list|sync|import]`.
func RunToolkit(args []string) int {
	if len(args) == 0 {
		args = []string{"list"}
	}

	subcmd := args[0]
	subargs := args[1:]

	switch subcmd {
	case "list", "ls":
		return toolkitList()
	case "sync":
		return toolkitSync()
	case "import":
		if len(subargs) == 0 {
			fmt.Fprintln(os.Stderr, "Usage: xylem toolkit import <file>")
			return 2
		}
		return toolkitImport(subargs[0])
	case "show":
		if len(subargs) == 0 {
			fmt.Fprintln(os.Stderr, "Usage: xylem toolkit show <name>")
			return 2
		}
		return toolkitShow(subargs[0])
	case "convert", "migrate":
		return toolkitConvert(subargs)
	default:
		fmt.Fprintf(os.Stderr, "Unknown command: %s\n", subcmd)
		fmt.Fprintln(os.Stderr, "Available: list, sync, import, show, convert")
		return 2
	}
}

// toolkitConvert migrates a toolkit directory from catalog.json + <name>/SKILL.md
// to one <name>.xskill per skill. It works on the local filesystem, not through
// the gateway, because the target is the checkout the gateway reads from.
//
// Usage: xylem toolkit convert <dir> [--write] [--prune]
func toolkitConvert(args []string) int {
	var dir string
	var write, prune bool
	for _, a := range args {
		switch a {
		case "--write", "-w":
			write = true
		case "--prune", "-p":
			prune = true
		default:
			if strings.HasPrefix(a, "-") {
				fmt.Fprintf(os.Stderr, "Unknown flag: %s\n", a)
				return 2
			}
			dir = a
		}
	}
	if dir == "" {
		fmt.Fprintln(os.Stderr, "Usage: xylem toolkit convert <dir> [--write] [--prune]")
		fmt.Fprintln(os.Stderr, "  dry run by default; --write converts, --prune also removes the old shape")
		return 2
	}
	if prune && !write {
		fmt.Fprintln(os.Stderr, "--prune requires --write")
		return 2
	}

	rep, err := skillfile.MigrateDir(dir, skillfile.MigrateOptions{Write: write, Prune: prune})
	if err != nil {
		fmt.Fprintf(os.Stderr, "convert failed: %v\n", err)
		return 1
	}
	for _, name := range rep.Converted {
		fmt.Printf("  %-24s -> %s%s\n", name, name, skillfile.Ext)
	}
	for _, name := range rep.Unchanged {
		fmt.Printf("  %-24s unchanged\n", name)
	}
	for _, p := range rep.Pruned {
		fmt.Printf("  pruned %s\n", p)
	}
	fmt.Printf("%d converted, %d unchanged, %d B -> %d B (%+.0f%%)\n",
		len(rep.Converted), len(rep.Unchanged), rep.BytesBefore, rep.BytesAfter,
		100*(float64(rep.BytesAfter)-float64(rep.BytesBefore))/float64(max(rep.BytesBefore, 1)))
	if !write {
		fmt.Println("dry run — re-run with --write to apply")
	}
	return 0
}

func toolkitList() int {
	resp, err := http.Get(gatewayURL() + "/api/toolkit")
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to connect: %v\n", err)
		return 1
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		fmt.Fprintf(os.Stderr, "Error: HTTP %d\n", resp.StatusCode)
		return 1
	}

	var data struct {
		Version string `json:"version"`
		Skills  []struct {
			Name        string   `json:"name"`
			Description string   `json:"description"`
			Triggers    []string `json:"triggers"`
			Tier        string   `json:"tier"`
			Domain      string   `json:"domain"`
		} `json:"skills"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		fmt.Fprintf(os.Stderr, "Failed to parse response: %v\n", err)
		return 1
	}

	if len(data.Skills) == 0 {
		fmt.Println("No skills loaded.")
		fmt.Println("Run: xylem toolkit sync")
		return 0
	}

	fmt.Printf("Loaded %d skills (v%s):\n\n", len(data.Skills), data.Version)
	for _, skill := range data.Skills {
		fmt.Printf("  %-20s %s\n", skill.Name, skill.Description)
		fmt.Printf("  %-20s tier=%s domain=%s\n", "", skill.Tier, skill.Domain)
		if len(skill.Triggers) > 0 {
			triggers := strings.Join(skill.Triggers[:min(5, len(skill.Triggers))], ", ")
			if len(skill.Triggers) > 5 {
				triggers += fmt.Sprintf(", ... (+%d)", len(skill.Triggers)-5)
			}
			fmt.Printf("  %-20s triggers: %s\n", "", triggers)
		}
		fmt.Println()
	}

	return 0
}

func toolkitSync() int {
	resp, err := http.Post(gatewayURL()+"/api/toolkit/sync", "application/json", nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to connect: %v\n", err)
		return 1
	}
	defer resp.Body.Close()

	var result struct {
		Status  string `json:"status"`
		Message string `json:"message"`
		Error   string `json:"error"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		fmt.Fprintf(os.Stderr, "Failed to parse response: %v\n", err)
		return 1
	}

	if resp.StatusCode != 200 {
		fmt.Fprintf(os.Stderr, "Sync failed: %s\n", result.Error)
		return 1
	}

	fmt.Println(result.Message)
	return 0
}

func toolkitImport(filePath string) int {
	file, err := os.Open(filePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to open file: %v\n", err)
		return 1
	}
	defer file.Close()

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("file", filepath.Base(filePath))
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to create form: %v\n", err)
		return 1
	}
	if _, err := io.Copy(part, file); err != nil {
		fmt.Fprintf(os.Stderr, "Failed to read file: %v\n", err)
		return 1
	}
	writer.Close()

	resp, err := http.Post(gatewayURL()+"/api/toolkit/upload", writer.FormDataContentType(), body)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to connect: %v\n", err)
		return 1
	}
	defer resp.Body.Close()

	var result struct {
		Status  string `json:"status"`
		Message string `json:"message"`
		Error   string `json:"error"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		fmt.Fprintf(os.Stderr, "Failed to parse response: %v\n", err)
		return 1
	}

	if resp.StatusCode != 200 {
		fmt.Fprintf(os.Stderr, "Import failed: %s\n", result.Error)
		return 1
	}

	fmt.Println(result.Message)
	return 0
}

func toolkitShow(name string) int {
	resp, err := http.Get(gatewayURL() + "/api/toolkit/" + name)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to connect: %v\n", err)
		return 1
	}
	defer resp.Body.Close()

	if resp.StatusCode == 404 {
		fmt.Fprintf(os.Stderr, "Skill not found: %s\n", name)
		return 1
	}

	if resp.StatusCode != 200 {
		fmt.Fprintf(os.Stderr, "Error: HTTP %d\n", resp.StatusCode)
		return 1
	}

	content, err := io.ReadAll(resp.Body)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to read response: %v\n", err)
		return 1
	}

	fmt.Println(string(content))
	return 0
}

func gatewayURL() string {
	// TODO: read from config or env
	return "http://localhost:10178"
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
