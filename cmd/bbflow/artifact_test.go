package main

import (
	"html"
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
	fail("unknown artifact command", "other", path)
	fail("flag provided but not defined", "create", "-sample.HTML")
	fail("html", "create", "file.md")
	link := cli("artifact", "create", "--", "-sample.HTML")
	base := "http://localhost:" + port
	id := strings.TrimPrefix(link, base+"/artifacts/")
	if !regexp.MustCompile("^[0-9a-f]{32}$").MatchString(id) {
		t.Fatal(link)
	}
	const host, login = "mac.example.ts.net:8443", "user@example.com"
	get := func(url, user string, status int, content string) {
		t.Helper()
		r, err := http.NewRequest("GET", url, nil)
		if err != nil {
			t.Fatal(err)
		}
		if user != "" {
			r.Host = host
			r.Header.Set("X-Forwarded-Host", host)
			r.Header.Set("Tailscale-User-Login", user)
		}
		res, err := (&http.Client{Timeout: 5 * time.Second}).Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != status {
			t.Fatalf("get %s: %v %v", url, res.Status, err)
		}
		if status != http.StatusOK {
			return
		}
		if res.Header.Get("Cache-Control") != "no-store" || !strings.Contains(string(body), `sandbox="allow-scripts" referrerpolicy="no-referrer" srcdoc="`+html.EscapeString(content)+`"`) ||
			strings.Contains(string(body), "<script>") {
			t.Fatalf("unexpected viewer: %s", body)
		}
		if !strings.Contains(string(body), "@media (display-mode: standalone)") ||
			!strings.Contains(string(body), `<a href="/">Back to bbflow</a>`) {
			t.Fatal("the standalone viewer needs a way back to bbflow")
		}
		policy := res.Header.Get("Content-Security-Policy")
		for _, rule := range []string{"sandbox allow-scripts", "default-src 'none'", "frame-src 'none'", "form-action 'none'", "base-uri 'none'", "frame-ancestors 'none'"} {
			if !strings.Contains(policy, rule) || strings.Contains(policy, "allow-same-origin") {
				t.Fatal(policy)
			}
		}
	}
	get(link, "", 200, original)
	get(link+"0", "", 404, "")
	get(link, login, 403, "")
	cli("settings", "set", "remote-host", host)
	cli("settings", "set", "remote-login", login)
	cli("settings", "set", "remote", "true")
	get(link, "other@example.com", 403, "")
	get(link, login, 200, original)
	write(" ")
	fail("nonempty", "update", id, path)
	write("\xff")
	fail("UTF-8", "create", path)
	write(strings.Repeat("a", 4<<20+1))
	fail("4 MiB", "create", path)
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
	get(link, "", 200, "updated")
}
