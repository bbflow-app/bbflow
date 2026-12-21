package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"bbflow/internal/client"
	"bbflow/internal/history"
	"bbflow/internal/instance"
)

// Replace AppKit for lifecycle tests that run without a graphical login. Use the real
// inherited pipe, child process, server, and archive shutdown.
func menuBarFixture() {
	log, err := os.OpenFile(os.Getenv("BBFLOW_TEST_MENU_HELPER"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		os.Exit(1)
	}
	defer log.Close()
	fmt.Fprintf(log, "start %d\n", os.Getpid())
	control := os.NewFile(3, "lifetime")
	io.Copy(io.Discard, control)
	control.Close()
	// A slow companion keeps its server in the last shutdown step.
	if delay, err := time.ParseDuration(os.Getenv("BBFLOW_TEST_MENU_EXIT_DELAY")); err == nil {
		time.Sleep(delay)
	}
	fmt.Fprintf(log, "exit %d\n", os.Getpid())
}

func menuEvents(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(data)
}

func TestMenuFollowsServerLifecycle(t *testing.T) {
	if !menuBarSupported {
		t.Skip("automatic menu is macOS only")
	}
	path := filepath.Join(t.TempDir(), "menu-events")
	t.Setenv("BBFLOW_TEST_MENU_HELPER", path)
	directory := t.TempDir()
	startTestServer(t, directory)
	t.Setenv("BBFLOW_DIR", directory)
	waitFor(t, func() bool { return strings.HasPrefix(menuEvents(t, path), "start ") })
	first := menuEvents(t, path)
	if output, err := testCommand("server", "start").CombinedOutput(); err != nil {
		t.Fatalf("repeat start: %v %s", err, output)
	}
	if current := menuEvents(t, path); current != first {
		t.Fatalf("repeat start duplicated the menu: %q", current)
	}
	if output, err := testCommand("server", "restart").CombinedOutput(); err != nil {
		t.Fatalf("restart: %v %s", err, output)
	}
	waitFor(t, func() bool { return strings.Count(menuEvents(t, path), "start ") == 2 })
	if output, err := testCommand("server", "stop").CombinedOutput(); err != nil {
		t.Fatalf("stop: %v %s", err, output)
	}
	lines := strings.Fields(menuEvents(t, path))
	if len(lines) != 8 || lines[0] != "start" || lines[2] != "exit" || lines[4] != "start" || lines[6] != "exit" || lines[1] != lines[3] || lines[5] != lines[7] || lines[1] == lines[5] {
		t.Fatalf("menus did not follow server generations: %v", lines)
	}
}

func TestMenuQuitFinalizesActiveSession(t *testing.T) {
	t.Parallel()
	if !menuBarSupported {
		t.Skip("automatic menu is macOS only")
	}
	path := filepath.Join(t.TempDir(), "menu-events")
	directory := t.TempDir()
	startTestServer(t, directory, "BBFLOW_TEST_MENU_HELPER="+path)
	c := launchAgent(t, t.TempDir(), "wait")
	waitFor(t, func() bool {
		return strings.Contains(c.text(), "READY") && strings.HasPrefix(menuEvents(t, path), "start ")
	})
	store := archive(t, directory)
	listed, _ := store.ListSessions(history.SessionFilter{Limit: 1})
	sessions := listed.Sessions
	target := client.Target{Dir: directory}
	info, err := target.Health()
	if err != nil {
		t.Fatal(err)
	}
	// Quit must still reach its parent after disposable connection data is lost.
	if err = instance.Remove(directory); err != nil {
		t.Fatal(err)
	}
	if err = client.StopInstance(info); err != nil {
		t.Fatal(err)
	}
	c.wait(t, 137)
	if err = waitServerRelease(target); err != nil {
		t.Fatal(err)
	}
	run, err := store.LatestRun(sessions[0].ID)
	if err != nil || run.Status != "stopped" {
		t.Fatalf("quit did not finalize history: %+v %v", run, err)
	}
	if strings.Count(menuEvents(t, path), "exit ") != 1 {
		t.Fatal("server released the archive before its menu exited")
	}
}

func TestMenuPipeClosesAfterServerCrash(t *testing.T) {
	if !menuBarSupported {
		t.Skip("automatic menu is macOS only")
	}
	path := filepath.Join(t.TempDir(), "menu-events")
	t.Setenv("BBFLOW_TEST_MENU_HELPER", path)
	directory := t.TempDir()
	startTestServer(t, directory)
	waitFor(t, func() bool { return strings.HasPrefix(menuEvents(t, path), "start ") })
	info, err := (client.Target{Dir: directory}).Health()
	if err != nil {
		t.Fatal(err)
	}
	// This PID belongs to the fixture server we just launched and verified.
	if err = syscall.Kill(info.PID, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return strings.Count(menuEvents(t, path), "exit ") == 1 })
}

func TestMenuQuitLeavesReplacementConnectionFile(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	startTestServer(t, directory)
	target := client.Target{Dir: directory}
	original, err := target.Health()
	if err != nil {
		t.Fatal(err)
	}
	// If the test fails, stop only the fixture server that it launched.
	t.Cleanup(func() {
		client.StopInstance(original)
		waitServerRelease(target)
	})
	replacement := original
	replacement.Instance = "replacement"
	if err = instance.Publish(replacement); err != nil {
		t.Fatal(err)
	}
	if err = client.StopInstance(original); err != nil {
		t.Fatal(err)
	}
	if err = waitServerRelease(target); err != nil {
		t.Fatal(err)
	}
	saved, err := instance.Read(directory)
	if err != nil || saved != replacement {
		t.Fatalf("old server removed replacement connection information: %+v, %v", saved, err)
	}
}

func TestMenuQuitLabelNamesInstance(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	standard := filepath.Join(home, instanceDirName)
	if tag := instanceTag(standard); tag != "" {
		t.Fatalf("default directory tag: %q", tag)
	}
	if label := menuQuitLabel("dev", ""); label != "Quit bbflow (dev)" {
		t.Fatalf("default label: %q", label)
	}
	// The same folder name in two checkouts gets two tags.
	first := instanceTag(filepath.Join(home, "one", ".bbflow-demo"))
	second := instanceTag(filepath.Join(home, "two", ".bbflow-demo"))
	for _, tag := range []string{first, second} {
		if !strings.HasPrefix(tag, "demo-") || len(tag) != len("demo-")+5 {
			t.Fatalf("demo tag: %q", tag)
		}
	}
	if first == second || first != instanceTag(filepath.Join(home, "one", ".bbflow-demo")) {
		t.Fatalf("tags are not stable and distinct: %q %q", first, second)
	}
	if tag := instanceTag(filepath.Join(home, "bbflow-experiment")); !strings.HasPrefix(tag, "experiment-") {
		t.Fatalf("experiment tag: %q", tag)
	}
	if label := menuQuitLabel("0.0.10", first); label != "Quit bbflow ("+first+")" {
		t.Fatalf("tagged label: %q", label)
	}
}

// The server keeps server.json until the last shutdown step. Lifecycle commands must
// wait for that server. They must not fail on a missing descriptor.
func TestLifecycleWaitsForSlowMenuShutdown(t *testing.T) {
	t.Parallel()
	if !menuBarSupported {
		t.Skip("automatic menu is macOS only")
	}
	for _, action := range []string{"stop", "start"} {
		t.Run(action, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "menu-events")
			directory, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			env := []string{"BBFLOW_TEST_MENU_HELPER=" + path, "BBFLOW_TEST_MENU_EXIT_DELAY=2s"}
			startTestServer(t, directory, env...)
			waitFor(t, func() bool { return strings.HasPrefix(menuEvents(t, path), "start ") })
			target := client.Target{Dir: directory}
			info, err := target.Health()
			if err != nil {
				t.Fatal(err)
			}
			// Request shutdown without a wait, as an earlier stop that ended early does.
			if err = client.StopInstance(info); err != nil {
				t.Fatal(err)
			}
			waitFor(t, func() bool { _, err := target.Identify(); return shuttingDown(err) })
			output, err := commandWithEnv(env, "--dir", directory, "server", action).CombinedOutput()
			if err != nil {
				t.Fatalf("%s during the menu shutdown: %s %v", action, output, err)
			}
			if !strings.Contains(menuEvents(t, path), "exit ") {
				t.Fatal("the command did not wait for the menu shutdown")
			}
			if action == "start" {
				if after, err := target.Health(); err != nil || after.Instance == info.Instance {
					t.Fatalf("start did not replace the server: %+v %v", after, err)
				}
			}
		})
	}
}
