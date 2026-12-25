package main

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestArtifactHelp(t *testing.T) {
	t.Setenv("BBFLOW_DIR", t.TempDir())
	t.Setenv("BBFLOW_SESSION", "")
	for _, args := range [][]string{{}, {"-h"}, {"--help"}, {"create", "--help"}, {"update", "-h"}} {
		out, err := testCommand(append([]string{"artifact"}, args...)...).CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) != artifactUsage {
			t.Fatalf("artifact %v: %v %s", args, err, out)
		}
	}
}

func TestArtifactCLI(t *testing.T) {
	dir := t.TempDir()
	port := startTestServer(t, dir)
	t.Setenv("BBFLOW_DIR", dir)
	store := archive(t, dir)
	session, err := store.CreateSession("Orbit", t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.CreateSession("Other", t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(session.Workspace, "-sample.HTML")
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cli := func(args ...string) string {
		t.Helper()
		cmd := testCommand(args...)
		cmd.Dir = session.Workspace
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	fail := func(want string, args ...string) {
		t.Helper()
		out, err := testCommand(append([]string{"artifact"}, args...)...).CombinedOutput()
		if err == nil || !strings.Contains(string(out), want) {
			t.Fatalf("%v: %v %s, want %q", args, err, out, want)
		}
	}
	original := `<!doctype html><p>🌏 &amp; "quotes"</p><script>document.title = '</iframe>'</script>`
	write(original)
	t.Setenv("BBFLOW_SESSION", "")
	fail("BBFLOW_SESSION", "create", path)
	t.Setenv("BBFLOW_SESSION", string(session.ID))
	fail("Usage:", "update", path)
	fail("choose", "create", "")
	fail("unknown artifact command", "other", path)
	fail("flag provided but not defined", "create", "-sample.HTML")
	bad := filepath.Join(t.TempDir(), "file.md")
	if err := os.WriteFile(bad, nil, 0600); err != nil {
		t.Fatal(err)
	}
	fail("html", "create", bad)
	link := cli("artifact", "create", "--", "-sample.HTML")
	base := "http://localhost:" + port
	id := strings.TrimPrefix(link, base+"/artifacts/")
	if !regexp.MustCompile("^[0-9a-f]{32}$").MatchString(id) {
		t.Fatal(link)
	}
	const host, login = "mac.example.ts.net:8443", "user@example.com"
	request := func(url, user string, status int, headers http.Header) (string, http.Header) {
		t.Helper()
		r, err := http.NewRequest("GET", url, nil)
		if err != nil {
			t.Fatal(err)
		}
		if headers != nil {
			r.Header = headers
		}
		if user != "" {
			r.Host = host
			r.Header.Set("X-Forwarded-Host", host)
			r.Header.Set("Tailscale-User-Login", user)
		}
		res, err := (&http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != status {
			t.Fatalf("get %s: %v %v", url, res.Status, err)
		}
		return string(body), res.Header
	}
	frameNames := map[string]bool{}
	get := func(url, user string, status int, content string) string {
		t.Helper()
		body, h := request(url, user, status, nil)
		if status != 200 {
			return ""
		}
		frame := regexp.MustCompile(`<iframe [^>]*name="([^"]+)"`).FindStringSubmatch(body)
		if frame == nil || frameNames[frame[1]] {
			t.Fatal("missing or reused frame name")
		}
		frameNames[frame[1]] = true
		match := regexp.MustCompile(`sandbox="allow-scripts" referrerpolicy="no-referrer" src="(/artifact-content/[a-f0-9]{64}/)index.html"`).FindStringSubmatch(body)
		if match == nil || strings.Contains(body, "<script>") || h.Get("Access-Control-Allow-Origin") != "" || h.Get("Cache-Control") != "no-store" {
			t.Fatal("unexpected viewer")
		}
		if !strings.Contains(body, "@media (display-mode: standalone)") ||
			!strings.Contains(body, `<a href="/">Back to bbflow</a>`) {
			t.Fatal("the standalone viewer needs a way back to bbflow")
		}
		origin := base
		if user != "" {
			origin = "https://" + host
		}
		root := origin + match[1]
		if policy := h.Get("Content-Security-Policy"); !strings.Contains(policy, "frame-src "+root+";") || !strings.Contains(policy, "frame-ancestors 'none'") {
			t.Fatal("unexpected frame policy")
		}
		body, h = request(base+match[1]+"index.html", user, 200, nil)
		if body != content || h.Get("Access-Control-Allow-Origin") != "*" || h.Get("Access-Control-Allow-Credentials") != "" || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Referrer-Policy") != "no-referrer" {
			t.Fatal("unexpected artifact response")
		}
		policy := h.Get("Content-Security-Policy")
		for _, rule := range []string{"sandbox allow-scripts", "default-src 'none'", "frame-src 'none'", "form-action 'none'", "base-uri 'none'", "frame-ancestors 'self'", "connect-src " + root + ";", "worker-src 'none'"} {
			if !strings.Contains(policy, rule) || strings.Contains(policy, "allow-same-origin") {
				t.Fatal("invalid artifact policy", rule)
			}
		}
		return base + match[1]
	}
	get(link, "", 200, original)
	get(link+"0", "", 404, "")
	get(link, login, 403, "")
	cli("settings", "set", "remote-host", host)
	cli("settings", "set", "remote-login", login)
	cli("settings", "set", "remote", "true")
	get(link, "other@example.com", 403, "")
	remote := get(link, login, 200, original)
	request(remote+"index.html", "", 404, nil)
	request(remote+"index.html", "wrong", 403, nil)
	write(" ")
	fail("nonempty", "update", id, path)
	write("\xff")
	fail("UTF-8", "create", path)
	if err := os.Truncate(path, 64<<20+1); err != nil {
		t.Fatal(err)
	}
	fail("64 MiB", "create", path)
	write("updated")
	fail("artifact ID", "update", "", path)
	fail("not found", "update", id+"0", path)
	t.Setenv("BBFLOW_SESSION", string(other.ID))
	fail("not found", "update", id, path)
	get(link, login, 200, original)
	t.Setenv("BBFLOW_SESSION", string(session.ID))
	if got := cli("artifact", "update", "--", id, "-sample.HTML"); got != "https://"+host+"/artifacts/"+id {
		t.Fatal(got)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	get(link, login, 200, "updated")
	cli("settings", "set", "remote", "false")
	get(link, login, 403, "")
	old := get(link, "", 200, "updated")
	if old == get(link, "", 200, "updated") {
		t.Fatal("reused preview token")
	}
	site := t.TempDir()
	fail("index.html", "create", site)
	path = filepath.Join(site, "index.html")
	write("folder")
	path = filepath.Join(site, ".env")
	write("hidden")
	fail("hidden", "create", site)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(site, "link")
	if err := os.Symlink("index.html", path); err != nil {
		t.Fatal(err)
	}
	fail("regular", "create", site)
	fail("symbolic link", "create", path)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(site, "assets"), 0700); err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(site, "assets", "large file.bin")
	write(strings.Repeat("a", 4<<20) + "\x00\xff")
	if got := cli("artifact", "update", id, site); got != link {
		t.Fatal(got)
	}
	request(old+"index.html", "", 404, nil)
	root := get(link, "", 200, "folder")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	data, h := request(root+"assets/large%20file.bin", "", 206, http.Header{"Range": {"bytes=-3"}})
	if data != "a\x00\xff" || h.Get("Content-Range") != "bytes 4194303-4194305/4194306" {
		t.Fatal("bad range", data, h)
	}
	data, h = request(root+"assets/large%20file.bin", "", 206, http.Header{"Range": {"bytes=0-3,4194303-4194305"}})
	if !strings.Contains(h.Get("Content-Type"), "multipart/byteranges") || !strings.Contains(data, "aaaa") || !strings.Contains(data, "a\x00\xff") {
		t.Fatal("bad multipart range")
	}
	request(root+"index.html", "", 403, http.Header{"Sec-Fetch-Dest": {"document"}})
	for _, name := range []string{"../index.html", "%2e%2e/index.html", "assets//missing", "assets/.env", "missing"} {
		request(root+name, "", 404, nil)
	}
	path = filepath.Join(site, "index.html")
	write("new folder")
	newLink := cli("artifact", "create", site)
	get(newLink, "", 200, "new folder")
	cli("artifact", "update", id, path)
	request(root+"index.html", "", 404, nil)
	request(get(link, "", 200, "new folder")+"assets/large%20file.bin", "", 404, nil)
}
