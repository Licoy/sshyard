package updater

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/netproxy"
)

// DebCheck reads the same release notes as the MyGo updater, without
// installing anything. Its download link opens in the user's browser.
type DebCheck func(context.Context) (DebRelease, error)

type DebRelease struct {
	Version, Notes string
	Download       string // empty when no newer package is available
}

var ErrDebManifest = errors.New("updater: invalid Debian release information")

// InstalledDebCheck is only for MyGo's Linux package layout. On Linux
// os.Executable reads /proc/self/exe, including when launched via /usr/bin.
// The package manager owns this tree even if this process can write to it.
func InstalledDebCheck() DebCheck {
	if runtime.GOOS != "linux" || mygo.IsDev() {
		return nil
	}
	exe, err := os.Executable()
	version := mygo.App.Version()
	if err != nil || !debEligible(exe, version, runtime.GOARCH) {
		return nil
	}
	routeRequests()
	return debCheck(version, runtime.GOARCH, netproxy.Transport())
}

func debEligible(exe, version, arch string) bool {
	return exe == "/opt/sshyard/sshyard" && stableVersion(version) && (arch == "amd64" || arch == "arm64")
}

func stableVersion(s string) bool {
	v, err := ParseVersion(s)
	return err == nil && !v.Prerelease() && v.String() == s
}

func debCheck(current, arch string, transport http.RoundTripper) DebCheck {
	client := &http.Client{
		Timeout:       20 * time.Second,
		Transport:     transport,
		CheckRedirect: debRedirect,
	}
	return func(ctx context.Context) (DebRelease, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, ManifestURL(Repo, "linux", arch), nil)
		if err != nil {
			return DebRelease{}, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return DebRelease{}, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return DebRelease{}, fmt.Errorf("updater: manifest: HTTP %d", resp.StatusCode)
		}
		m, err := ParseManifest(resp.Body)
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return DebRelease{}, err
		}
		if err != nil {
			return DebRelease{}, fmt.Errorf("%w: %w", ErrDebManifest, err)
		}
		return debRelease(m, current, arch)
	}
}

// GitHub redirects latest/download to a tagged asset, then to its asset
// store. Keep the manifest name and repository fixed on github.com.
func debRedirect(req *http.Request, via []*http.Request) error {
	u := req.URL
	if len(via) >= 5 || u.Scheme != "https" || u.User != nil {
		return ErrDebManifest
	}
	switch u.Host {
	case "github.com":
		tail, ok := strings.CutPrefix(u.EscapedPath(), "/"+Repo+"/releases/download/v")
		version, name, _ := strings.Cut(tail, "/")
		if ok && stableVersion(version) && name == path.Base(via[0].URL.Path) {
			return nil
		}
	case "release-assets.githubusercontent.com", "objects.githubusercontent.com":
		if strings.HasPrefix(u.EscapedPath(), "/github-production-release-asset/") && path.Clean(u.Path) == u.Path {
			return nil
		}
	}
	return ErrDebManifest
}

// The manifest's URL is the signed archive for MyGo, never the .deb.
// release-download-notes.sh requires both assets before publication.
func debRelease(m *Manifest, current, arch string) (DebRelease, error) {
	base := "https://github.com/" + Repo + "/releases/download/v" + m.Version + "/"
	archive := base + "sshyard-" + m.Version + "-linux-" + arch + ".tar.gz"
	if !stableVersion(m.Version) || m.URL != archive || strings.TrimSpace(m.Notes) == "" {
		return DebRelease{}, ErrDebManifest
	}
	r := DebRelease{Version: m.Version, Notes: m.Notes}
	if m.Newer(current) {
		r.Download = base + "sshyard_" + m.Version + "_" + arch + ".deb"
	}
	return r, nil
}
