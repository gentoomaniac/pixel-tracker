package pixel

import (
	"bytes"
	"context"
	"image/gif"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/gentoomaniac/pixel-tracker/pkg/sites"
	"github.com/gentoomaniac/pixel-tracker/pkg/store"
)

type fakeSource []store.Site

func (f fakeSource) ListSites(context.Context) ([]store.Site, error) { return f, nil }

type unusedResolver struct{}

func (unusedResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return nil, nil
}

type recorder struct{ events []string }

func (r *recorder) Hit(site, country string) { r.events = append(r.events, "hit "+site+" "+country) }

func (r *recorder) Ignored(site, reason string) {
	r.events = append(r.events, "ignored "+site+" "+reason)
}

func newHandler(t *testing.T) (*Handler, *recorder) {
	t.Helper()
	registry := sites.New(fakeSource{
		{ID: "open", Slug: "open-site", Enabled: true, CountBots: false},
		{ID: "off", Slug: "off-site", Enabled: false},
		{ID: "mine", Slug: "mine", Enabled: true, Exclusions: []string{"192.0.2.0/24"}},
		{ID: "strict", Slug: "strict", Enabled: true, AllowedHosts: []string{"Example.org"}, RequireReferer: true},
		{ID: "lax", Slug: "lax", Enabled: true, AllowedHosts: []string{"example.org"}},
		{ID: "bots", Slug: "bots", Enabled: true, CountBots: true},
		{ID: "dnt", Slug: "dnt", Enabled: true, RespectDNT: true},
	}, unusedResolver{})
	if err := registry.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	return &Handler{
		Sites:          registry,
		TrustedProxies: []netip.Prefix{netip.MustParsePrefix("172.16.0.0/12")},
		Country: func(addr netip.Addr) string {
			if addr == netip.MustParseAddr("198.51.100.1") {
				return "DE"
			}
			return "unknown"
		},
		Recorder: rec,
	}, rec
}

const browserUA = "Mozilla/5.0 (X11; Linux x86_64) Firefox/130.0"

func request(method, target, remoteAddr string, headers map[string]string) *http.Request {
	r := httptest.NewRequest(method, target, nil)
	r.RemoteAddr = remoteAddr
	r.Header.Set("User-Agent", browserUA)
	for name, value := range headers {
		r.Header.Set(name, value)
	}
	return r
}

func TestGIFIsValid(t *testing.T) {
	if len(transparentGIF) != 43 {
		t.Fatalf("GIF is %d bytes, want 43", len(transparentGIF))
	}
	img, err := gif.Decode(strings.NewReader(transparentGIF))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 1 || b.Dy() != 1 {
		t.Errorf("GIF is %v, want 1x1", b)
	}
}

func TestCounting(t *testing.T) {
	const peer = "198.51.100.1:5000"
	tests := []struct {
		name    string
		target  string
		peer    string
		headers map[string]string
		want    string
	}{
		{"hit", "/p/open.gif", peer, nil, "hit open-site DE"},
		{"hit with query string", "/p/open.gif?x=1&y=2", peer, nil, "hit open-site DE"},
		{"head counts too", "/p/open.gif", peer, nil, "hit open-site DE"},
		{"unknown id", "/p/nope.gif", peer, nil, "ignored unknown unknown_site"},
		{"disabled", "/p/off.gif", peer, nil, "ignored off-site disabled"},
		{"excluded", "/p/mine.gif", "192.0.2.9:1", nil, "ignored mine excluded"},
		{"excluded via trusted proxy", "/p/mine.gif", "172.16.0.2:1", map[string]string{"X-Forwarded-For": "192.0.2.9"}, "ignored mine excluded"},
		{"not excluded elsewhere", "/p/mine.gif", peer, nil, "hit mine DE"},

		{"referer allowed, case-insensitive", "/p/strict.gif", peer, map[string]string{"Referer": "https://EXAMPLE.org/page"}, "hit strict DE"},
		{"referer other host", "/p/strict.gif", peer, map[string]string{"Referer": "https://evil.example/page"}, "ignored strict referer"},
		{"referer suffix is not the host", "/p/strict.gif", peer, map[string]string{"Referer": "https://example.org.evil.example/"}, "ignored strict referer"},
		{"referer malformed", "/p/strict.gif", peer, map[string]string{"Referer": "http://[::1"}, "ignored strict referer"},
		{"referer missing but required", "/p/strict.gif", peer, nil, "ignored strict referer"},
		{"referer missing accepted", "/p/lax.gif", peer, nil, "hit lax DE"},
		{"referer any host accepted without allowed hosts", "/p/open.gif", peer, map[string]string{"Referer": "https://anything.example/"}, "hit open-site DE"},
		{"referer other host on lax", "/p/lax.gif", peer, map[string]string{"Referer": "https://evil.example/"}, "ignored lax referer"},

		{"bot", "/p/open.gif", peer, map[string]string{"User-Agent": "Googlebot/2.1"}, "ignored open-site bot"},
		{"curl", "/p/open.gif", peer, map[string]string{"User-Agent": "curl/8.0"}, "ignored open-site bot"},
		{"empty user agent", "/p/open.gif", peer, map[string]string{"User-Agent": ""}, "ignored open-site bot"},
		{"bot counted when allowed", "/p/bots.gif", peer, map[string]string{"User-Agent": "Googlebot/2.1"}, "hit bots DE"},

		{"dnt", "/p/dnt.gif", peer, map[string]string{"DNT": "1"}, "ignored dnt dnt"},
		{"gpc", "/p/dnt.gif", peer, map[string]string{"Sec-GPC": "1"}, "ignored dnt dnt"},
		{"dnt 0", "/p/dnt.gif", peer, map[string]string{"DNT": "0"}, "hit dnt DE"},
		{"dnt ignored if not respected", "/p/open.gif", peer, map[string]string{"DNT": "1"}, "hit open-site DE"},

		{"xff from trusted proxy", "/p/open.gif", "172.16.0.2:1", map[string]string{"X-Forwarded-For": "198.51.100.1"}, "hit open-site DE"},
		{"xff right-most untrusted entry wins", "/p/open.gif", "172.16.0.2:1", map[string]string{"X-Forwarded-For": "192.0.2.50, 198.51.100.1, 172.16.0.9"}, "hit open-site DE"},
		{"xff spoofed by untrusted peer is ignored", "/p/mine.gif", "203.0.113.5:1", map[string]string{"X-Forwarded-For": "192.0.2.9"}, "hit mine unknown"},
		{"xff spoofed entry left of the real one is ignored", "/p/mine.gif", "172.16.0.2:1", map[string]string{"X-Forwarded-For": "192.0.2.9, 198.51.100.1"}, "hit mine DE"},
		{"xff malformed falls back to the peer", "/p/mine.gif", "172.16.0.2:1", map[string]string{"X-Forwarded-For": "192.0.2.9, garbage"}, "hit mine unknown"},
		{"xff missing from trusted proxy uses the peer", "/p/mine.gif", "172.16.0.2:1", nil, "hit mine unknown"},
		{"xff all trusted uses the peer", "/p/mine.gif", "172.16.0.2:1", map[string]string{"X-Forwarded-For": "172.16.0.3"}, "hit mine unknown"},
		{"unreadable peer counts as unknown country", "/p/mine.gif", "pipe", nil, "hit mine unknown"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler, rec := newHandler(t)
			method := http.MethodGet
			if tt.name == "head counts too" {
				method = http.MethodHead
			}
			handler.ServeHTTP(httptest.NewRecorder(), request(method, tt.target, tt.peer, tt.headers))

			if len(rec.events) != 1 || rec.events[0] != tt.want {
				t.Errorf("events = %q, want [%q]", rec.events, tt.want)
			}
		})
	}
}

func TestResponseIsIdenticalForEveryOutcome(t *testing.T) {
	handler, _ := newHandler(t)
	var first *httptest.ResponseRecorder
	for _, target := range []string{"/p/open.gif", "/p/nope.gif", "/p/off.gif", "/p/mine.gif?a=b"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, request(http.MethodGet, target, "192.0.2.9:1", map[string]string{"User-Agent": "bot"}))

		if first == nil {
			first = rec
			assertGIFResponse(t, rec, true)
			continue
		}
		if !bytes.Equal(rec.Body.Bytes(), first.Body.Bytes()) || !headersEqual(rec.Header(), first.Header()) {
			t.Errorf("%s: response differs: %v vs %v", target, rec.Header(), first.Header())
		}
	}
}

func TestHead(t *testing.T) {
	handler, _ := newHandler(t)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, request(http.MethodHead, "/p/open.gif", "198.51.100.1:1", nil))
	assertGIFResponse(t, rec, false)
}

func assertGIFResponse(t *testing.T, rec *httptest.ResponseRecorder, wantBody bool) {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d", rec.Code)
	}
	wantHeaders := map[string]string{
		"Content-Type":   "image/gif",
		"Cache-Control":  "no-store",
		"Content-Length": "43",
	}
	for name, want := range wantHeaders {
		if got := rec.Header().Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if len(rec.Header()) != len(wantHeaders) {
		t.Errorf("unexpected headers: %v", rec.Header())
	}
	if wantBody != (rec.Body.String() == transparentGIF) || (!wantBody && rec.Body.Len() != 0) {
		t.Errorf("body = %q, wantBody %v", rec.Body.String(), wantBody)
	}
}

func headersEqual(a, b http.Header) bool {
	if len(a) != len(b) {
		return false
	}
	for name, values := range a {
		if strings.Join(values, ",") != strings.Join(b[name], ",") {
			return false
		}
	}
	return true
}

func TestEverythingElseIsABare404(t *testing.T) {
	tests := []struct{ method, target string }{
		{http.MethodGet, "/"},
		{http.MethodGet, "/metrics"},
		{http.MethodGet, "/healthz"},
		{http.MethodGet, "/p/"},
		{http.MethodGet, "/p/.gif"},
		{http.MethodGet, "/p/open"},
		{http.MethodGet, "/p/open.png"},
		{http.MethodGet, "/p/open.gif/"},
		{http.MethodGet, "/p/open.gif/extra"},
		{http.MethodGet, "/p/a/b.gif"},
		{http.MethodGet, "/p//open.gif"},
		{http.MethodGet, "//p/open.gif"},
		{http.MethodGet, "/p/../p/open.gif"},
		{http.MethodGet, "/P/open.gif"},
		{http.MethodPost, "/p/open.gif"},
		{http.MethodPut, "/p/open.gif"},
		{http.MethodDelete, "/p/open.gif"},
		{http.MethodOptions, "/p/open.gif"},
		{http.MethodPatch, "/p/open.gif"},
		{"TRACE", "/p/open.gif"},
		{http.MethodPost, "/"},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.target, func(t *testing.T) {
			handler, rec := newHandler(t)
			resp := httptest.NewRecorder()
			handler.ServeHTTP(resp, request(tt.method, tt.target, "198.51.100.1:1", nil))

			if resp.Code != http.StatusNotFound || resp.Body.Len() != 0 {
				t.Errorf("status %d, body %q; want a bare 404", resp.Code, resp.Body.String())
			}
			if len(resp.Header()) != 0 {
				t.Errorf("headers = %v, want none", resp.Header())
			}
			if len(rec.events) != 0 {
				t.Errorf("a 404 was counted: %v", rec.events)
			}
		})
	}
}

func TestNoServerHeaderOrCookieOverTheWire(t *testing.T) {
	handler, _ := newHandler(t)
	server := httptest.NewServer(handler)
	defer server.Close()

	for _, path := range []string{"/p/open.gif", "/p/nope.gif", "/other"} {
		resp, err := http.Get(server.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		for _, name := range []string{"Server", "Set-Cookie", "X-Powered-By", "Allow", "Location"} {
			if values := resp.Header.Values(name); len(values) != 0 {
				t.Errorf("%s: %s = %v", path, name, values)
			}
		}
	}
}

func TestNothingIsLogged(t *testing.T) {
	var logged bytes.Buffer
	previous := log.Logger
	log.Logger = zerolog.New(&logged)
	t.Cleanup(func() { log.Logger = previous })

	handler, _ := newHandler(t)
	handler.ServeHTTP(httptest.NewRecorder(), request(http.MethodGet, "/p/open.gif", "198.51.100.1:1", map[string]string{
		"Referer":         "https://secret-referer.example/",
		"X-Forwarded-For": "203.0.113.99",
		"User-Agent":      "SecretAgent/1.0",
	}))
	handler.ServeHTTP(httptest.NewRecorder(), request(http.MethodGet, "/p/nope.gif", "198.51.100.1:1", nil))

	if logged.Len() != 0 {
		t.Errorf("log output: %s", logged.String())
	}
}

func TestOptionsStarIsABare404(t *testing.T) {
	handler, _ := newHandler(t)
	server := httptest.NewUnstartedServer(handler)
	server.Config.DisableGeneralOptionsHandler = NewServer("", nil).DisableGeneralOptionsHandler
	server.Start()
	defer server.Close()

	request, err := http.NewRequest(http.MethodOptions, server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.URL.Opaque = "*"
	resp, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound || resp.Header.Get("Allow") != "" {
		t.Errorf("OPTIONS * = %d, Allow %q", resp.StatusCode, resp.Header.Get("Allow"))
	}
}

func TestServerLimits(t *testing.T) {
	server := NewServer(":0", http.NotFoundHandler())
	if server.ReadHeaderTimeout == 0 || server.WriteTimeout == 0 || server.IdleTimeout == 0 || server.MaxHeaderBytes != 8<<10 {
		t.Errorf("server limits not set: %+v", server)
	}
}
