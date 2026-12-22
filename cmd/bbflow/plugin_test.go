package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bbflow/internal/plugin"
)

func TestPluginValidateOffline(t *testing.T) {
	dir := t.TempDir()
	valid := filepath.Join(dir, "valid.json")
	content := `{
		"apiVersion": 3,
		"id": "acme/test-cli",
		"name": "Acme Test",
		"program": "acme-test",
		"models": {"source": "command", "command": "echo '{\"models\":[{\"id\":\"fast\",\"name\":\"Fast\"}]}'"},
		"usage": {"command": "echo '{\"plan\":\"pro\",\"groups\":[{\"windows\":[{\"label\":\"Daily\",\"used\":12.5}]}]}'"},
		"terminal": {"model": {"args": ["--model", "{model}"]}}
	}`
	if err := os.WriteFile(valid, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	// Runs offline without a server or --dir.
	if err := run([]string{"plugin", "validate", valid}); err != nil {
		t.Fatalf("validate valid manifest: %v", err)
	}
	if err := run([]string{"plugin", "validate", "--test-commands", valid}); err != nil {
		t.Fatalf("validate --test-commands: %v", err)
	}
	// Rejects unknown JSON fields.
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte(`{"apiVersion":3,"id":"acme/bad","name":"Bad","program":"bad","unknownField":true,"terminal":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"plugin", "validate", bad}); err == nil || err.Error() != `unknown field "unknownField"` {
		t.Fatalf("expected unknown-field error, got %v", err)
	}
	// A manifest with several errors gives each of them, one on each line.
	several := filepath.Join(dir, "several.json")
	if err := os.WriteFile(several, []byte(`{"apiVersion":3,"id":"acme/several","name":"","program":"bad","terminal":{"args":["it's"],"flags":[]},"unknownField":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	want := "the manifest has 4 errors:\n" +
		"  terminal: unknown field \"flags\"\n" +
		"  unknown field \"unknownField\"\n" +
		"  plugin name: name must be 1 to 200 characters without control characters\n" +
		"  terminal.args: argument token \"it's\" cannot contain single quotes or backslashes"
	if err := run([]string{"plugin", "validate", several}); err == nil || err.Error() != want {
		t.Fatalf("validate of a manifest with several errors:\n%v\nwant:\n%s", err, want)
	}
	// Rejects out-of-range usage in --test-commands.
	badUsage := filepath.Join(dir, "bad-usage.json")
	if err := os.WriteFile(badUsage, []byte(`{
		"apiVersion": 3,
		"id": "acme/bad-usage",
		"name": "Bad Usage",
		"program": "bad",
		"usage": {"command": "echo '{\"groups\":[{\"windows\":[{\"label\":\"5h\",\"used\":4200}]}]}'"},
		"terminal": {}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"plugin", "validate", "--test-commands", badUsage}); err == nil || !strings.Contains(err.Error(), "outside 0..100") {
		t.Fatalf("expected out-of-range usage error, got %v", err)
	}
}

// A manifest can name the output format of its command, as the built-in manifests do.
func TestPluginValidateReadsAnOutputFormat(t *testing.T) {
	dir := t.TempDir()
	cli := filepath.Join(dir, "agy")
	if err := os.WriteFile(cli, []byte("#!/bin/sh\nprintf 'gemini-4-neon-high\\tGemini 4 Neon (High)\\n'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(dir, "agy.json")
	content := `{
		"apiVersion": 3,
		"id": "test/agy",
		"name": "Agy",
		"program": "` + cli + `",
		"terminal": {"model":{"args":["--model","{model}"]},"effort":{"style":"model-suffix"}},
		"models": {
			"source": "command",
			"command": "\"$BBFLOW_PROGRAM\" models",
			"format": "agy-models"
		}
	}`
	if err := os.WriteFile(manifest, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"plugin", "validate", "--test-commands", manifest}); err != nil {
		t.Fatalf("validate --test-commands: %v", err)
	}
	// The exit status of the CLI counts, also after a valid list.
	if err := os.WriteFile(cli, []byte("#!/bin/sh\nprintf 'gemini-4-neon-high\\tGemini 4 Neon (High)\\n'\necho 'not signed in' >&2\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"plugin", "validate", "--test-commands", manifest}); err == nil || !strings.Contains(err.Error(), "not signed in") {
		t.Fatalf("validate --test-commands with a failed CLI: %v", err)
	}
}

func TestPluginLifecycleAgainstLiveServer(t *testing.T) {
	directory := t.TempDir()
	startTestServer(t, directory)
	t.Setenv("BBFLOW_DIR", directory)
	cli := func(args ...string) string {
		t.Helper()
		output, err := testCommand(args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s %v", args, output, err)
		}
		return string(output)
	}
	fails := func(want string, args ...string) {
		t.Helper()
		output, err := testCommand(args...).CombinedOutput()
		if err == nil || !strings.Contains(string(output), want) {
			t.Fatalf("%v: want error %q, got %s %v", args, want, output, err)
		}
	}

	listed := cli("plugin", "list")
	for _, want := range []string{
		"codex\tCodex\tbuiltin\tsession,title\tcodex\toff",
		"claude\tClaude Code\tbuiltin\tsession,title\tclaude\toff",
		"agy\tAntigravity\tbuiltin\tsession\tagy\toff",
		"apple\tApple Foundation Models\tbuiltin\ttitle\t/usr/bin/fm\t—",
	} {
		if !strings.Contains(listed, want) {
			t.Fatalf("plugin list missing %q:\n%s", want, listed)
		}
	}

	manifestPath := filepath.Join(t.TempDir(), "minimal.json")
	if err := os.WriteFile(manifestPath, []byte(`{"apiVersion":3,"id":"acme/minimal","name":"Acme Minimal","program":"acme-min","terminal":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	out := cli("plugin", "add", manifestPath)
	if !strings.Contains(out, "starts off") {
		t.Fatalf("expected starts-off note: %q", out)
	}
	if got := cli("plugin", "list"); !strings.Contains(got, "acme/minimal\tAcme Minimal\texternal\tsession\tacme-min\toff") {
		t.Fatalf("plugin list after add:\n%s", got)
	}
	// A manifest near the size limit installs as it validates. The CLI sends the bytes of
	// the file. An escape of each & or a new encoding would make them larger.
	items := make([]string, 4000)
	for i := range items {
		items[i] = fmt.Sprintf(`{"id":"m%04d","name":"R&D R&D"}`, i)
	}
	largePath := filepath.Join(t.TempDir(), "large.json")
	large := `{"apiVersion":3,"id":"acme/large","name":"Acme Large","program":"acme-large","terminal":{"model":{"args":["--model","{model}"]}},"models":{"source":"static","items":[` + strings.Join(items, ",") + `]}}`
	// The escape \u0026 has 5 bytes more than &.
	if len(large) > plugin.MaxManifestBytes || len(large)+5*strings.Count(large, "&") <= plugin.MaxManifestBytes {
		t.Fatalf("the large manifest has %d bytes", len(large))
	}
	if err := os.WriteFile(largePath, []byte(large), 0o600); err != nil {
		t.Fatal(err)
	}
	cli("plugin", "validate", largePath)
	cli("plugin", "add", largePath)
	cli("plugin", "remove", "acme/large")
	fails("built-in plugin \"codex\" cannot be removed; turn its tool off instead", "plugin", "remove", "codex")
	fails("built-in plugin \"apple\" cannot be removed", "plugin", "remove", "apple")
	fails("plugin \"foo\" is not installed", "plugin", "remove", "foo")

	// After a name collision with a built-in tool, the hint names the tool of the plugin.
	if err := os.WriteFile(manifestPath, []byte(`{"apiVersion":3,"id":"acme/collide","name":"Codex","program":"acme-co","terminal":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if out = cli("plugin", "add", manifestPath); !strings.Contains(out, `bbflow tool enable "Codex (plugin)"`) {
		t.Fatalf("hint after a name collision: %q", out)
	}
	cli("tool", "enable", "Codex (plugin)")
	// An update without session support removes a tool that is on only with the reset.
	if err := os.WriteFile(manifestPath, []byte(`{"apiVersion":3,"id":"acme/collide","name":"Codex","program":"acme-co","title":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	fails("pass --reset-invalid-defaults to remove its session tool", "plugin", "add", manifestPath)
	cli("plugin", "add", "--reset-invalid-defaults", manifestPath)
	if got := cli("tool", "list"); strings.Contains(got, "Codex (plugin)") {
		t.Fatalf("the reset kept the session tool:\n%s", got)
	}
	cli("plugin", "remove", "acme/collide")

	// Add with --enable and add a title-only external plugin.
	if err := os.WriteFile(manifestPath, []byte(`{"apiVersion":3,"id":"acme/enabled","name":"Acme Enabled","program":"acme-en","terminal":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if out = cli("plugin", "add", "--enable", manifestPath); !strings.Contains(out, "Added and enabled") {
		t.Fatalf("unexpected output: %q", out)
	}
	if got := cli("plugin", "list"); !strings.Contains(got, "acme/enabled\tAcme Enabled\texternal\tsession\tacme-en\ton") {
		t.Fatalf("plugin list after add --enable:\n%s", got)
	}
	titlerScript := filepath.Join(t.TempDir(), "titler.sh")
	if err := os.WriteFile(titlerScript, []byte("#!/bin/sh\necho 'bbflow-title: CLI External Title'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	titleOnlyPath := filepath.Join(t.TempDir(), "title-only.json")
	if err := os.WriteFile(titleOnlyPath, []byte(`{"apiVersion":3,"id":"acme/titler","name":"Acme Titler","program":"`+titlerScript+`","title":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	fails("--enable applies only to plugins with session support", "plugin", "add", "--enable", titleOnlyPath)
	if out = cli("plugin", "add", titleOnlyPath); !strings.Contains(out, "title-only plugin") {
		t.Fatalf("unexpected title-only output: %q", out)
	}
	if got := cli("plugin", "list"); !strings.Contains(got, "acme/titler\tAcme Titler\texternal\ttitle\t"+titlerScript+"\t—") {
		t.Fatalf("plugin list missing title-only plugin:\n%s", got)
	}
	if got := cli("title-tool", "list"); !strings.Contains(got, "acme/titler") {
		t.Fatalf("title-tool list missing acme/titler:\n%s", got)
	}
	// A model that the server rejects starts no test, so no test banner shows.
	if output, err := testCommand("title-tool", "set", "codex", "--model", "bad model").CombinedOutput(); err == nil ||
		strings.Contains(string(output), "Testing") || !strings.Contains(string(output), "model name") {
		t.Fatalf("title-tool set with a bad model: %s %v", output, err)
	}
	if got := cli("title-tool", "set", "acme/titler"); !strings.Contains(got, "CLI External Title") {
		t.Fatalf("title-tool set acme/titler:\n%s", got)
	}
	if got := cli("title-tool", "show"); !strings.Contains(got, "Acme Titler (plugin acme/titler)") {
		t.Fatalf("title-tool show external:\n%s", got)
	}
	if got := cli("plugin", "remove", "acme/titler"); !strings.Contains(got, "Automatic titles were reset to None") {
		t.Fatalf("plugin remove active title-only:\n%s", got)
	}
	cli("plugin", "remove", "acme/minimal")
	cli("plugin", "remove", "acme/enabled")
	if got := cli("plugin", "list"); strings.Contains(got, "acme/") {
		t.Fatalf("removed plugins still listed:\n%s", got)
	}
}
