package modelcatalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/Licoy/sshyard/internal/settings"
)

const (
	File     = "models-dev.json"
	endpoint = "https://models.dev/api.json"
	lifetime = 7 * 24 * time.Hour
)

var (
	ErrCache = errors.New("models.dev: cache unavailable")
	client   = &http.Client{
		Timeout: 20 * time.Second,
		// No provider proxy, credentials, headers or cookies. Do not follow
		// redirects, even to another path on the same host.
		Transport:     &http.Transport{MaxResponseHeaderBytes: 64 << 10},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
)

type Snapshot struct {
	Catalog Catalog
	Checked time.Time
}

type record struct {
	Checked      time.Time
	ETag         string
	LastModified string
	Raw          json.RawMessage
}

// Load returns the last valid snapshot alongside a refresh error. The caller
// can keep using its manual fields regardless of catalog availability.
func Load(ctx context.Context, dir string, force bool) (Snapshot, error) {
	return load(ctx, client, cacheRequest{dir, force, time.Now().UTC()})
}

type cacheRequest struct {
	dir   string
	force bool
	now   time.Time
}

func load(ctx context.Context, cl *http.Client, req cacheRequest) (Snapshot, error) {
	path := filepath.Join(req.dir, File)
	var old record
	var last Snapshot
	if req.dir != "" {
		saved, err := readRecord(path)
		if err == nil && !saved.Checked.After(req.now) {
			if c, err := parse(saved.Raw); err == nil {
				last, old = Snapshot{c, saved.Checked}, saved
				if !req.force && req.now.Sub(saved.Checked) < lifetime {
					return last, nil
				}
			}
		}
	}
	next, err := download(ctx, cl, old)
	if err != nil {
		return last, err
	}
	c := last.Catalog
	if next.Raw == nil {
		// 304 only after a conditional request for a validated snapshot.
		next = old
	} else if c, err = parse(next.Raw); err != nil {
		return last, err
	}
	next.Checked = req.now
	if err := ctx.Err(); err != nil {
		return last, err
	}
	result := Snapshot{c, req.now}
	b, err := json.Marshal(next)
	if err != nil || req.dir == "" || len(b) > maxBytes+4096 {
		return result, ErrCache
	}
	if err := settings.WriteFileAtomic(path, b, 0o600); err != nil {
		return result, fmt.Errorf("%w: %w", ErrCache, err)
	}
	return result, nil
}

func readRecord(path string) (record, error) {
	f, err := os.Open(path)
	if err != nil {
		return record{}, err
	}
	defer f.Close()
	var r record
	b, err := io.ReadAll(io.LimitReader(f, maxBytes+4097))
	if err != nil || len(b) > maxBytes+4096 || json.Unmarshal(b, &r) != nil || r.Checked.IsZero() ||
		!validHeader(r.ETag) || !validHeader(r.LastModified) {
		return record{}, ErrInvalid
	}
	return r, nil
}

func validHeader(s string) bool {
	return len(s) <= 512 && strings.IndexFunc(s, unicode.IsControl) < 0
}

func download(ctx context.Context, cl *http.Client, old record) (record, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return record{}, err
	}
	if old.ETag != "" {
		req.Header.Set("If-None-Match", old.ETag)
	}
	if old.LastModified != "" {
		req.Header.Set("If-Modified-Since", old.LastModified)
	}
	resp, err := cl.Do(req)
	if err != nil {
		return record{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified && (old.ETag != "" || old.LastModified != "") {
		return record{}, nil
	}
	if resp.StatusCode != http.StatusOK {
		return record{}, fmt.Errorf("models.dev: HTTP %d", resp.StatusCode)
	}
	v := record{ETag: resp.Header.Get("ETag"), LastModified: resp.Header.Get("Last-Modified")}
	if resp.ContentLength > maxBytes || !validHeader(v.ETag) || !validHeader(v.LastModified) {
		return record{}, ErrInvalid
	}
	v.Raw, err = io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return record{}, err
	}
	if len(v.Raw) == 0 || len(v.Raw) > maxBytes {
		return record{}, ErrInvalid
	}
	return v, nil
}
