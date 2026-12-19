package modelcatalog

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (fn roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestCatalogFreshAndConditional(t *testing.T) {
	req := cacheRequest{dir: t.TempDir(), now: time.Now().UTC()}
	const modified = "Wed, 02 Dec 2026 16:30:00 GMT"
	calls := 0
	cl := *client
	cl.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != endpoint || r.Method != http.MethodGet || r.Body != nil {
			t.Fatalf("request %v", r)
		}
		if calls == 1 {
			if len(r.Header) != 0 {
				t.Fatalf("unexpected headers %v", r.Header)
			}
			h := http.Header{}
			h.Set("ETag", `"v1"`)
			h.Set("Last-Modified", modified)
			return &http.Response{StatusCode: 200, Header: h, Body: io.NopCloser(strings.NewReader(sample))}, nil
		}
		if len(r.Header) != 2 || r.Header.Get("If-None-Match") != `"v1"` || r.Header.Get("If-Modified-Since") != modified {
			t.Fatalf("conditional request %v", r.Header)
		}
		return &http.Response{StatusCode: 304, Body: http.NoBody}, nil
	})
	for i, tc := range []struct {
		force                bool
		days, calls, checked int
	}{{false, 0, 1, 0}, {false, 6, 1, 0}, {false, 7, 2, 7}, {false, 8, 2, 7}, {true, 8, 3, 8}} {
		r := req
		r.force, r.now = tc.force, req.now.Add(time.Duration(tc.days)*24*time.Hour)
		s, err := load(t.Context(), &cl, r)
		if err != nil || calls != tc.calls || len(s.Catalog) != 2 || !s.Checked.Equal(req.now.Add(time.Duration(tc.checked)*24*time.Hour)) {
			t.Fatalf("step %d: calls=%d checked=%v err=%v", i, calls, s.Checked, err)
		}
	}
}

func TestCatalogFailedRefreshKeepsCache(t *testing.T) {
	req := cacheRequest{dir: t.TempDir(), now: time.Now().UTC()}
	cl := *client
	resp := func(code int, body string) *http.Response {
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}
	}
	cl.Transport = roundTrip(func(*http.Request) (*http.Response, error) { return resp(200, sample), nil })
	old, err := load(t.Context(), &cl, req)
	if err != nil {
		t.Fatal(err)
	}
	req.now = req.now.Add(lifetime)
	redirect := resp(302, "")
	redirect.Header = http.Header{"Location": {"https://other.example/"}}
	large := resp(200, sample)
	large.ContentLength = maxBytes + 1
	for _, reply := range []*http.Response{nil, resp(200, "{"), resp(200, "{}"), resp(500, ""), resp(304, ""), redirect, large} {
		cl.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() != endpoint {
				t.Fatalf("followed redirect to %s", r.URL)
			}
			if reply == nil {
				return nil, errors.New("offline")
			}
			return reply, nil
		})
		s, err := load(t.Context(), &cl, req)
		if err == nil || !s.Checked.Equal(old.Checked) || len(s.Catalog) != 2 {
			t.Fatalf("lost previous snapshot: %v err=%v", s.Checked, err)
		}
	}
}

func TestCatalogDamagedCacheAndWriteFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, File)
	if err := os.WriteFile(path, []byte(`{"ETag":"bad","Raw":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	cl := *client
	cl.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if len(r.Header) != 0 {
			t.Fatalf("reused corrupt cache %v", r.Header)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(sample))}, nil
	})
	if _, err := load(t.Context(), &cl, cacheRequest{dir: dir, now: time.Now()}); err != nil {
		t.Fatal(err)
	}
	s, err := load(t.Context(), &cl, cacheRequest{dir: path, now: time.Now()})
	if !errors.Is(err, ErrCache) || len(s.Catalog) == 0 {
		t.Fatalf("write failure: %v", err)
	}
}
