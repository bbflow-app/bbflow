package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"bbflow/internal/history"
	"bbflow/internal/server"
)

func TestInstanceDirectorySelection(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	original := instanceDirName
	t.Cleanup(func() { instanceDirName = original })
	sessions := make(map[string]history.SessionID)
	ports := make(map[string]string)
	for _, name := range []string{".bbflow-dev", ".bbflow"} {
		directory := filepath.Join(home, name)
		store, err := history.Open(filepath.Join(directory, "history.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		session, err := store.CreateSession(name, home, "")
		store.Close()
		if err != nil {
			t.Fatal(err)
		}
		sessions[name] = session.ID
		ports[name] = startTestServer(t, directory)
	}
	if ports[".bbflow-dev"] == ports[".bbflow"] {
		t.Fatal("instances share a port")
	}
	for _, name := range []string{".bbflow-dev", ".bbflow"} {
		t.Run(name, func(t *testing.T) {
			instanceDirName = name
			t.Setenv("BBFLOW_DIR", "")
			directory := filepath.Join(home, name)
			if defaultInstanceDir() != directory {
				t.Fatal("wrong build default")
			}
			// The subprocess is a development binary. Select the release directory explicitly
			// for checks of both live archives.
			t.Setenv("BBFLOW_DIR", directory)
			result := queryCLI(t)
			if len(result.Rows) != 1 || result.Rows[0][0] != string(sessions[name]) {
				t.Fatalf("wrong history: %+v", result)
			}
			other := ".bbflow"
			if name == other {
				other = ".bbflow-dev"
			}
			t.Setenv("BBFLOW_DIR", filepath.Join(home, other))
			result = queryCLI(t)
			if len(result.Rows) != 1 || result.Rows[0][0] != string(sessions[other]) {
				t.Fatalf("environment override: %+v", result)
			}
			result = queryCLI(t, "--dir", directory)
			if len(result.Rows) != 1 || result.Rows[0][0] != string(sessions[name]) {
				t.Fatalf("flag override: %+v", result)
			}
		})
	}
}

func TestRemovedConnectionFlags(t *testing.T) {
	for _, args := range [][]string{
		{"--port", "7331", "ui"},
		{"server", "start", "--port", "7331"},
		{"server", "start", "--data-dir", t.TempDir()},
		{"ui", "--port", "7331"},
		{"query", "--port", "7331", "SELECT 1"},
	} {
		if err := run(args); err == nil {
			t.Fatalf("accepted removed flag: %v", args)
		}
	}
}

func TestVersion(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "absent")
	cmd := testCommand("--dir", directory, "--version")
	output, err := cmd.CombinedOutput()
	if err != nil || string(output) != "bbflow dev\n" {
		t.Fatalf("version: %q %v", output, err)
	}
	if _, err := os.Stat(directory); !os.IsNotExist(err) {
		t.Fatalf("version accessed the instance: %v", err)
	}
	if err := run([]string{"--version", "server", "start"}); err == nil {
		t.Fatal("version accepted a command")
	}
}

func TestMain(m *testing.M) {
	if os.Getenv("BBFLOW_MENUBAR_CHILD") == "1" && os.Getenv("BBFLOW_TEST_MENU_HELPER") != "" {
		menuBarFixture()
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "--fixture-agent" {
		fixtureAgent()
		return
	}
	// Test the management CLI in a subprocess.
	if os.Getenv("BBFLOW_TEST_CLI") == "1" {
		// Update fixtures act as release builds.
		if v := os.Getenv("BBFLOW_TEST_VERSION"); v != "" {
			version = v
		}
		// Runtime tests do not add native menus. The menu tests use a fixture companion.
		if os.Getenv("BBFLOW_TEST_MENU_HELPER") == "" {
			menuBar = "off"
		}
		// The built-in tools stay off, whatever CLIs this computer has.
		server.InstalledTools = func(context.Context, map[string]string) (map[string]bool, error) { return map[string]bool{}, nil }
		if path := os.Getenv("BBFLOW_TEST_EXECUTABLE"); path != "" {
			executablePath = func() (string, error) { return path, nil }
		}
		// A short idle delay keeps the status tests short. The server fixtures check the
		// real delay with a simulated clock.
		server.IdleAfter = testIdleAfter
		if os.Getenv("BBFLOW_SERVER_CHILD") == "1" {
			go stopWithTestProcess()
		}
		main()
		return
	}
	os.Setenv("SHELL", "/bin/sh")
	os.Setenv("ENV", "")
	os.Setenv("PS1", "BBFLOW_SHELL_PROMPT> ")
	// No instance can be in this path, so a CLI command without --dir fails. A test that
	// needs BBFLOW_DIR sets it.
	os.Setenv("BBFLOW_DIR", filepath.Join(os.DevNull, "no-instance"))
	os.Exit(runTests(m))
}

// testIdleAfter is the idle delay of a test server.
const testIdleAfter = 3 * time.Second

// runTests runs the tests and returns the exit code. It prepares the environment of the
// subprocesses for the race detector. Each subprocess writes its race reports to a
// file, because a test does not see the output or the exit code of a detached server.
// A report fails the run. A subprocess also does not sleep for one second at its exit.
// A GORACE value of the user replaces these options.
func runTests(m *testing.M) int {
	os.Setenv("BBFLOW_TEST_PROCESS", strconv.Itoa(os.Getpid()))
	reports, err := os.MkdirTemp("", "bbflow-race")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer os.RemoveAll(reports)
	if os.Getenv("GORACE") == "" {
		// The race runtime divides the options at spaces. A quoted value can have a
		// space. The value has no escape, so the quote is one that the path does not have.
		quote := `"`
		if strings.Contains(reports, quote) {
			quote = "'"
		}
		os.Setenv("GORACE", "atexit_sleep_ms=0 log_path="+quote+filepath.Join(reports, "report")+quote)
	}
	code := m.Run()
	// Each file in the folder is the report of one subprocess.
	files, err := os.ReadDir(reports)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	for _, file := range files {
		data, err := os.ReadFile(filepath.Join(reports, file.Name()))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
		os.Stderr.Write(data)
	}
	if len(files) > 0 {
		fmt.Fprintf(os.Stderr, "%d subprocesses reported a data race.\n", len(files))
		if code == 0 {
			code = 1
		}
	}
	return code
}

// stopWithTestProcess stops a test server after the test process is gone. An interrupt,
// a test timeout, or a kill ends the test process without the cleanup that stops the
// server. The signal starts the usual shutdown.
func stopWithTestProcess() {
	process, err := strconv.Atoi(os.Getenv("BBFLOW_TEST_PROCESS"))
	if err != nil {
		return
	}
	for syscall.Kill(process, 0) == nil {
		time.Sleep(500 * time.Millisecond)
	}
	syscall.Kill(os.Getpid(), syscall.SIGTERM)
}

func queryCLI(t *testing.T, global ...string) history.QueryResult {
	t.Helper()
	output, err := testCommand(append(global, "query", "SELECT id FROM sessions")...).CombinedOutput()
	var result history.QueryResult
	if err != nil || json.Unmarshal(output, &result) != nil {
		t.Fatalf("query: %s %v", output, err)
	}
	return result
}
