package cli

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/eomecon/xylem-gateway/internal/i18n"
	"github.com/eomecon/xylem-gateway/internal/release"

	"github.com/charmbracelet/x/term"
)

// Update checking uses the public GitHub Releases API. XYLEM_UPDATE_API can
// point at another base URL (tests, mirrors); XYLEM_NO_UPDATE_CHECK disables it.

const updateRepo = "eomecon/xylem-gateway"

func updateAPIBase() string {
	if v := os.Getenv("XYLEM_UPDATE_API"); v != "" {
		return strings.TrimRight(v, "/")
	}
	return "https://api.github.com"
}

type releaseInfo struct {
	TagName string `json:"tag_name"`
	HTMLURL string `json:"html_url"`
	Assets  []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
	} `json:"assets"`
}

// latestRelease fetches the newest published release.
func latestRelease() (*releaseInfo, error) {
	req, err := http.NewRequest("GET", updateAPIBase()+"/repos/"+updateRepo+"/releases/latest", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "xylem-cli/"+Version())
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("releases API returned %s", resp.Status)
	}
	var rel releaseInfo
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rel); err != nil {
		return nil, err
	}
	return &rel, nil
}

// newerVersion reports whether remote is newer than local (dotted numeric compare).
func newerVersion(local, remote string) bool {
	return compareVersions(remote, local) > 0
}

func compareVersions(a, b string) int {
	pa, pb := versionParts(a), versionParts(b)
	for i := 0; i < len(pa) || i < len(pb); i++ {
		va, vb := 0, 0
		if i < len(pa) {
			va = pa[i]
		}
		if i < len(pb) {
			vb = pb[i]
		}
		if va != vb {
			if va > vb {
				return 1
			}
			return -1
		}
	}
	return 0
}

func versionParts(v string) []int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		n := 0
		for _, r := range p {
			if r < '0' || r > '9' {
				break
			}
			n = n*10 + int(r-'0')
		}
		out = append(out, n)
	}
	return out
}

// checkForUpdate returns the newest release when it is newer than this build.
// Network or API failures are silent: a version command must not fail offline.
func checkForUpdate() *releaseInfo {
	if os.Getenv("XYLEM_NO_UPDATE_CHECK") != "" {
		return nil
	}
	rel, err := latestRelease()
	if err != nil || rel == nil {
		return nil
	}
	if !newerVersion(Version(), rel.TagName) {
		return nil
	}
	return rel
}

// isInteractive reports whether both stdin and stdout are terminals (ioctl
// based: /dev/null is a character device but not a terminal). Requiring stdout
// too keeps scripts and CI from ever being prompted into an upgrade.
func isInteractive() bool {
	return term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd())
}

// RunVersion prints the version and offers an update when one exists.
// --check forces a check in non-interactive mode; --no-check skips it.
func RunVersion(args []string) int {
	fmt.Println("xylem " + Version())
	forceCheck, skipCheck := false, false
	for _, a := range args {
		switch a {
		case "--check":
			forceCheck = true
		case "--no-check":
			skipCheck = true
		}
	}
	if skipCheck {
		return 0
	}
	interactive := isInteractive()
	if !interactive && !forceCheck {
		return 0
	}
	rel := checkForUpdate()
	if rel == nil {
		if forceCheck {
			fmt.Println(i18n.T("update.up_to_date"))
		}
		return 0
	}
	fmt.Println(i18n.Tf("update.available", rel.TagName, Version()))
	if !interactive {
		fmt.Println(i18n.T("update.run_upgrade"))
		return 0
	}

	fmt.Print(i18n.T("update.prompt"))
	reader := bufio.NewReader(os.Stdin)
	line, err := reader.ReadString('\n')
	if err != nil && strings.TrimSpace(line) == "" {
		// EOF without input (piped stdin): never upgrade implicitly.
		fmt.Println(i18n.T("update.skipped"))
		return 0
	}
	if strings.TrimSpace(line) != "" {
		fmt.Println(i18n.T("update.skipped"))
		return 0
	}
	return runUpgrade(rel)
}

// RunUpgrade updates the running binary without prompting.
func RunUpgrade() int {
	rel, err := latestRelease()
	if err != nil {
		fmt.Fprintln(os.Stderr, i18n.Tf("update.check_failed", err))
		return 1
	}
	if !newerVersion(Version(), rel.TagName) {
		fmt.Println(i18n.T("update.up_to_date"))
		return 0
	}
	fmt.Println(i18n.Tf("update.upgrading", rel.TagName))
	return runUpgrade(rel)
}

// runUpgrade downloads the release archive for this platform and replaces the
// running executable (keeping a .bak copy next to it).
//
// The archive is verified against the release's checksums.txt before it is
// unpacked: this path overwrites the running binary, so a tampered or truncated
// download must fail before it can replace anything.
func runUpgrade(rel *releaseInfo) int {
	asset := fmt.Sprintf("xylem_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	var url string
	for _, a := range rel.Assets {
		if a.Name == asset {
			url = a.URL
			break
		}
	}
	if url == "" {
		fmt.Fprintln(os.Stderr, i18n.Tf("update.asset_missing", asset))
		return 1
	}

	archive, err := downloadAsset(url)
	if err != nil {
		fmt.Fprintln(os.Stderr, i18n.Tf("update.download_failed", err))
		return 1
	}

	// Verify against the published checksums before touching the executable.
	sums, err := downloadChecksums(rel)
	if err != nil {
		fmt.Fprintln(os.Stderr, i18n.Tf("update.checksum_failed", err))
		return 1
	}
	if err := verifyAssetBytes(sums, asset, archive); err != nil {
		fmt.Fprintln(os.Stderr, i18n.Tf("update.checksum_failed", err))
		return 1
	}

	binary, err := extractXylem(bytes.NewReader(archive))
	if err != nil {
		fmt.Fprintln(os.Stderr, i18n.Tf("update.extract_failed", err))
		return 1
	}

	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, i18n.Tf("update.install_failed", err))
		return 1
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	backup := exe + ".bak-" + time.Now().Format("20060102150405")
	tmp := exe + ".new"
	if err := os.WriteFile(tmp, binary, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, i18n.Tf("update.install_failed", err))
		return 1
	}
	// Windows cannot rename over an existing executable: move the running binary
	// aside first (a running image may be renamed) and keep it as the backup.
	if runtime.GOOS == "windows" {
		if err := os.Rename(exe, backup); err != nil {
			_ = os.Remove(tmp)
			fmt.Fprintln(os.Stderr, i18n.Tf("update.install_failed", err))
			return 1
		}
		if err := os.Rename(tmp, exe); err != nil {
			_ = os.Rename(backup, exe)
			_ = os.Remove(tmp)
			fmt.Fprintln(os.Stderr, i18n.Tf("update.install_failed", err))
			return 1
		}
	} else {
		if data, err := os.ReadFile(exe); err == nil {
			if err := os.WriteFile(backup, data, 0o755); err != nil {
				fmt.Fprintln(os.Stderr, i18n.Tf("update.install_failed", err))
				return 1
			}
		}
		if err := os.Rename(tmp, exe); err != nil {
			_ = os.Remove(tmp)
			fmt.Fprintln(os.Stderr, i18n.Tf("update.install_failed", err))
			return 1
		}
	}
	fmt.Println(i18n.Tf("update.done", rel.TagName, exe))
	return 0
}

// extractXylem reads a tar.gz stream and returns the xylem binary bytes.
func extractXylem(r io.Reader) ([]byte, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil, fmt.Errorf("xylem binary not found in archive")
		}
		if err != nil {
			return nil, err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		name := filepath.Base(hdr.Name)
		if name != "xylem" && name != "xylem.exe" {
			continue
		}
		return io.ReadAll(io.LimitReader(tr, 64<<20))
	}
}

// downloadAsset fetches a release asset and returns its bytes. The download is
// capped so a wrong or hostile URL cannot exhaust memory.
func downloadAsset(url string) ([]byte, error) {
	client := &http.Client{Timeout: 120 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("%s", resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 128<<20))
}

// verifyAssetBytes checks a downloaded archive against the published checksums.
func verifyAssetBytes(sums map[string]string, name string, data []byte) error {
	return release.VerifyBytes(sums, name, data)
}

// downloadChecksums fetches the release's checksums.txt and parses it. The
// file is looked up among the release assets; a release without one is an error
// (the verification cannot be skipped silently).
func downloadChecksums(rel *releaseInfo) (map[string]string, error) {
	var url string
	for _, a := range rel.Assets {
		if a.Name == "checksums.txt" {
			url = a.URL
			break
		}
	}
	if url == "" {
		return nil, fmt.Errorf("release %s has no checksums.txt", rel.TagName)
	}
	data, err := downloadAsset(url)
	if err != nil {
		return nil, err
	}
	sums := release.ParseChecksums(data)
	if len(sums) == 0 {
		return nil, fmt.Errorf("checksums.txt of %s is empty", rel.TagName)
	}
	return sums, nil
}
