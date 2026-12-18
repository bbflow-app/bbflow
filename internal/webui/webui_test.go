package webui

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestBundleEncodings(t *testing.T) {
	mux := http.NewServeMux()
	Register(mux, func() (string, error) { return "system", nil })
	get := func(path, accept string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Accept-Encoding", accept)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Length") != strconv.Itoa(rec.Body.Len()) {
			t.Fatalf("%s: status %d, length %d, headers %v", path, rec.Code, rec.Body.Len(), rec.Header())
		}
		return rec
	}
	index, err := files.ReadFile("dist/index.html")
	if err != nil {
		t.Fatal(err)
	}
	paths := regexp.MustCompile(`/assets/app-[0-9a-f]+[.](js|css)`).FindAllString(string(index), -1)
	if len(paths) != 2 {
		t.Fatalf("expected two bundles, got %v", paths)
	}
	for _, path := range paths {
		plain := get(path, "gzip;q=0")
		compressed := get(path, "br, gzip, deflate")
		if plain.Header().Get("Content-Encoding") != "" || compressed.Header().Get("Content-Encoding") != "gzip" ||
			compressed.Body.Len() >= plain.Body.Len() {
			t.Fatalf("%s: incorrect encoding or size", path)
		}
		reader, err := gzip.NewReader(compressed.Body)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(reader)
		reader.Close()
		if err != nil || !bytes.Equal(data, plain.Body.Bytes()) {
			t.Fatalf("%s: gzip copy differs from the bundle: %v", path, err)
		}
	}
}

func TestAcceptsGzip(t *testing.T) {
	for accept, want := range map[string]bool{
		"": false, "br, deflate": false, "notgzip": false, "gzip;q=0": false,
		"br, GZip; q=0.5": true, "*": true, "*;q=0": false, "*, gzip;q=0": false,
	} {
		if got := acceptsGzip(http.Header{"Accept-Encoding": {accept}}); got != want {
			t.Errorf("Accept-Encoding %q: got %t, want %t", accept, got, want)
		}
	}
}

func TestPagePaths(t *testing.T) {
	mux := http.NewServeMux()
	appearance := "dark"
	Register(mux, func() (string, error) { return appearance, nil })
	for path, want := range map[string]int{
		"/":                    http.StatusOK,
		"/sessions/31a54e53":   http.StatusOK,
		"/settings":            http.StatusOK,
		"/sessions":            http.StatusNotFound,
		"/sessions/":           http.StatusNotFound,
		"/sessions/31a54e53/x": http.StatusNotFound,
		"/settings/":           http.StatusNotFound,
		"/unknown":             http.StatusNotFound,
	} {
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != want {
			t.Errorf("GET %s: status %d, want %d", path, recorder.Code, want)
			continue
		}
		if want == http.StatusOK && (!strings.Contains(recorder.Body.String(), "<title>bbflow</title>") ||
			!strings.Contains(recorder.Body.String(), `data-appearance="dark"`)) {
			t.Errorf("GET %s did not serve the dark UI page", path)
		}
	}
	appearance = "light"
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	if !strings.Contains(recorder.Body.String(), `data-appearance="light"`) {
		t.Fatal("UI did not use the updated appearance")
	}
}

func TestPageUsesSystemWhenAppearanceReadFails(t *testing.T) {
	mux := http.NewServeMux()
	Register(mux, func() (string, error) { return "", errors.New("cannot read settings") })
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `data-appearance="system"`) {
		t.Fatalf("cannot load the UI with System appearance: %d", recorder.Code)
	}
}

// iOS shows transparent pixels of a home screen icon as black, and it ignores SVG icons.
func TestPageLinksOpaqueAppleTouchIcon(t *testing.T) {
	mux := http.NewServeMux()
	Register(mux, func() (string, error) { return "system", nil })
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	if !strings.Contains(recorder.Body.String(), `<link rel="apple-touch-icon" href="/assets/apple-touch-icon.png">`) {
		t.Fatal("the page does not link the apple-touch-icon")
	}
	recorder = httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/assets/apple-touch-icon.png", nil))
	if recorder.Code != http.StatusOK || recorder.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("apple-touch-icon: status %d, type %q", recorder.Code, recorder.Header().Get("Content-Type"))
	}
	icon, err := png.Decode(recorder.Body)
	if err != nil {
		t.Fatal(err)
	}
	if size := icon.Bounds().Size(); size.X != 180 || size.Y != 180 {
		t.Fatalf("apple-touch-icon is %v, want 180x180", size)
	}
	at := func(x, y int) color.NRGBA { return color.NRGBAModel.Convert(icon.At(x, y)).(color.NRGBA) }
	for y := range 180 {
		for x := range 180 {
			if at(x, y).A != 0xff {
				t.Fatalf("apple-touch-icon pixel (%d, %d) is not opaque", x, y)
			}
		}
	}
	// The tile is a neutral mid gray, so it stays visible on light and dark wallpapers.
	// Each channel is in the mid range, and the channels differ by at most 16.
	for _, pixel := range []color.NRGBA{at(0, 0), at(0, 179)} {
		low, high := min(pixel.R, pixel.G, pixel.B), max(pixel.R, pixel.G, pixel.B)
		if low < 0x28 || high > 0x60 || high-low > 0x10 {
			t.Fatalf("apple-touch-icon tile color %v is not a neutral mid gray", pixel)
		}
	}
	// The letter stem and prompt chevron show the dark-appearance logo colors.
	// The 32-unit logo renders inside a 40-unit viewBox (4.5 pixels per unit, 18-pixel margin).
	logo, err := os.ReadFile("../../web/src/bbflow.svg")
	if err != nil {
		t.Fatal(err)
	}
	letterFill := regexp.MustCompile(`\.letter \{ fill: #([0-9a-f]{6}) \}`).FindStringSubmatch(string(logo))
	promptStroke := regexp.MustCompile(`\.prompt \{ stroke: #([0-9a-f]{6}) \}`).FindStringSubmatch(string(logo))
	if letterFill == nil || promptStroke == nil {
		t.Fatal("cannot find dark letter and prompt colors in the logo")
	}
	for _, sample := range []struct {
		name string
		x, y int
		want string
	}{
		{name: "letter", x: 38, y: 90, want: letterFill[1]},
		{name: "prompt", x: 130, y: 91, want: promptStroke[1]},
	} {
		pixel := at(sample.x, sample.y)
		got := fmt.Sprintf("%02x%02x%02x", pixel.R, pixel.G, pixel.B)
		if got != sample.want {
			t.Errorf("apple-touch-icon %s is #%s, want #%s", sample.name, got, sample.want)
		}
	}
}
