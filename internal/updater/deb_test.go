package updater

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestDebEligibility(t *testing.T) {
	const exe = "/opt/sshyard/sshyard"
	if !debEligible(exe, "1.20.1", "amd64") || !debEligible(exe, "1.20.1", "arm64") {
		t.Fatal("supported Debian release rejected")
	}
	for _, version := range []string{"", "dev", "1.2", "1.20.1-beta-20261201000000", "1.2.3+test"} {
		if debEligible(exe, version, "amd64") {
			t.Errorf("enabled for %q", version)
		}
	}
	if debEligible("/home/me/.local/sshyard/sshyard", "1.2.3", "amd64") || debEligible(exe, "1.2.3", "386") {
		t.Fatal("enabled for an archive or unsupported architecture")
	}
}

type debTransport func(*http.Request) (*http.Response, error)

func (f debTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

const debDocument = `{"version":"1.20.1","notes":"### Fixes","signature":"s","url":"https://github.com/Licoy/sshyard/releases/download/v1.20.1/sshyard-1.20.1-linux-amd64.tar.gz"}`

func TestDebCheck(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		for _, current := range []string{"1.9.0", "1.20.1", "2.0.0"} {
			calls := 0
			check := debCheck(current, arch, debTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Method != http.MethodGet || r.URL.String() != "https://github.com/Licoy/sshyard/releases/latest/download/update-linux-"+arch+".json" {
					t.Fatalf("unexpected request: %s %s", r.Method, r.URL)
				}
				if deadline, ok := r.Context().Deadline(); !ok || time.Until(deadline) > 20*time.Second {
					t.Fatal("no bounded request timeout")
				}
				body := strings.ReplaceAll(debDocument, "amd64", arch)
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			}))
			got, err := check(t.Context())
			if err != nil || calls != 1 || got.Version != "1.20.1" || got.Notes != "### Fixes" {
				t.Fatalf("check from %s for %s: %+v, %d requests, %v", current, arch, got, calls, err)
			}
			want := ""
			if current == "1.9.0" {
				want = "https://github.com/Licoy/sshyard/releases/download/v1.20.1/sshyard_1.20.1_" + arch + ".deb"
			}
			if got.Download != want {
				t.Fatalf("download from %s for %s: %q, want %q", current, arch, got.Download, want)
			}
		}
	}
}

func TestDebCheckRejectsInvalidReleases(t *testing.T) {
	for _, doc := range []string{
		debDocument + "{}",
		debDocument + strings.Repeat(" ", MaxManifestSize),
		strings.ReplaceAll(debDocument, "amd64", "arm64"),
		strings.ReplaceAll(debDocument, "1.20.1", "1.20.1-beta-20261201000000"),
		strings.ReplaceAll(debDocument, "1.20.1", "1.20.1+../../evil"),
		strings.ReplaceAll(debDocument, "### Fixes", "  "),
		strings.ReplaceAll(debDocument, "github.com", "github.com.example.org"),
		strings.ReplaceAll(debDocument, "Licoy", "other"),
		strings.ReplaceAll(debDocument, "v1.20.1", "v2.0.0"),
	} {
		got, err := debCheck("1.0.0", "amd64", debTransport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(doc))}, nil
		}))(t.Context())
		if !errors.Is(err, ErrDebManifest) || got != (DebRelease{}) {
			t.Fatalf("invalid manifest %.160q returned %+v, %v", doc, got, err)
		}
	}
}

func TestDebCheckRedirects(t *testing.T) {
	const tagged = "https://github.com/Licoy/sshyard/releases/download/v1.20.1/update-linux-amd64.json"
	const asset = "https://release-assets.githubusercontent.com/github-production-release-asset/123/abc?sig=x"
	for _, target := range []string{
		tagged, asset, strings.Replace(tagged, "https", "http", 1),
		strings.Replace(tagged, "amd64", "arm64", 1),
		strings.Replace(tagged, "Licoy", "other", 1),
		strings.Replace(tagged, "github.com", "attacker@github.com", 1),
		strings.Replace(asset, "githubusercontent.com", "githubusercontent.com.example.com", 1),
		strings.Replace(asset, "123", "%2e%2e", 1),
	} {
		calls := 0
		check := debCheck("1.0.0", "amd64", debTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			if calls == 1 {
				return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {target}}, Body: http.NoBody}, nil
			}
			if target != tagged && target != asset {
				t.Fatalf("followed %q", target)
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(debDocument))}, nil
		}))
		got, err := check(t.Context())
		if target == tagged || target == asset {
			if err != nil || calls != 2 || got.Download == "" {
				t.Fatalf("official redirect failed: %v", err)
			}
		} else if !errors.Is(err, ErrDebManifest) || calls != 1 || got != (DebRelease{}) {
			t.Fatalf("unsafe redirect %q: %+v, %v", target, got, err)
		}
	}
}

func TestDebCheckFailures(t *testing.T) {
	check := debCheck("1.0.0", "amd64", debTransport(func(r *http.Request) (*http.Response, error) {
		if err := r.Context().Err(); err != nil {
			return nil, fmt.Errorf("request: %w", err)
		}
		return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody}, nil
	}))
	if got, err := check(t.Context()); err == nil || !strings.Contains(err.Error(), "404") || got != (DebRelease{}) {
		t.Fatalf("HTTP failure returned %+v, %v", got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := check(ctx); !errors.Is(err, context.Canceled) || got != (DebRelease{}) {
		t.Fatalf("cancel returned %+v, %v", got, err)
	}
}
