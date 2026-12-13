package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"bbflow/internal/client"
	"bbflow/internal/history"
	"bbflow/internal/instance"
	"bbflow/internal/protocol"
	"bbflow/internal/server"
)

func serverCommand(target client.Target, args []string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Println("Usage: bbflow [--dir DIR] server start|stop|restart")
		return nil
	}
	action := args[0]
	if action != "start" && action != "stop" && action != "restart" {
		return errors.New("use bbflow server start|stop|restart")
	}
	flags := flag.NewFlagSet("server "+action, flag.ContinueOnError)
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("server command takes no positional arguments")
	}
	if os.Getenv("BBFLOW_MENUBAR_CHILD") == "1" {
		os.Unsetenv("BBFLOW_MENUBAR_CHILD")
		return runMenuBarChild(target)
	}
	if os.Getenv("BBFLOW_SERVER_CHILD") == "1" {
		os.Unsetenv("BBFLOW_SERVER_CHILD")
		return serve(target)
	}
	if err := os.MkdirAll(target.Dir, 0700); err != nil {
		return err
	}
	// Resolve the path again after directory creation. A new directory can have symlinked
	// parents, such as /tmp on macOS. The parent and daemon must use the same archive
	// path.
	path, err := filepath.EvalSymlinks(target.Dir)
	if err != nil {
		return err
	}
	target.Dir = path
	unlock, err := lockServerFile(target.Dir, "server-control.lock")
	if err != nil {
		return fmt.Errorf("another server lifecycle command is in progress: %w", err)
	}
	defer unlock()
	if action == "stop" || action == "restart" {
		if err = stopServer(target); err != nil {
			return err
		}
	}
	if action == "start" || action == "restart" {
		return startServer(target)
	}
	return nil
}

func lockServerFile(directory, name string) (func(), error) {
	file, err := os.OpenFile(filepath.Join(directory, name), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		return nil, err
	}
	return func() { file.Close() }, nil
}

func serve(target client.Target) error {
	unlock, err := lockServerFile(target.Dir, "server.lock")
	if err != nil {
		return fmt.Errorf("a server already owns %s: %w", target.Dir, err)
	}
	defer unlock()
	// Remove the descriptor last, immediately before the lock release. Until then,
	// clients find a server that refuses connections and wait for its shutdown.
	var owned protocol.ServerInfo
	defer func() { instance.RemoveOwned(owned) }()
	// After SQLite closes, close the companion before release of the archive lock. Quit
	// waits for this pipe to close. It does not wait for the lock.
	var menu *menuBarProcess
	defer func() { menu.close() }()
	store, err := history.Open(filepath.Join(target.Dir, "history.sqlite"))
	if err != nil {
		return err
	}
	defer store.Close()
	listener, err := listen(store)
	if err != nil {
		return err
	}
	defer listener.Close()
	if err = store.MarkInterrupted(); err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT)
	defer cancel()
	compactArchive(ctx, store)
	// A signal during the compaction stops the start. The server did not serve yet.
	if ctx.Err() != nil {
		return nil
	}
	if menuBar != "off" {
		menu, err = launchMenuBar(target)
		if err != nil {
			fmt.Fprintln(os.Stderr, "bbflow menu bar unavailable:", err)
		}
	}
	owned, err = server.Serve(ctx, listener, store, version, newReleases(target))
	return err
}

// listen tries the port from Settings first. Then it tries the port that the server of
// this instance last used, so open browser tabs can reconnect after a restart or an
// update. When other programs hold these ports, the server uses a free port. It saves the
// port that it uses as the last port. Settings keeps its port, so the next start tries
// that port again. The server holds each port at 127.0.0.1 and ::1, because the UI URL
// uses localhost.
func listen(store *history.Store) (net.Listener, error) {
	settings, err := store.Preferences()
	if err != nil {
		return nil, err
	}
	last, err := store.Port()
	if err != nil {
		return nil, err
	}
	try := func(port int, name string) net.Listener {
		if port == 0 {
			return nil
		}
		listener, err := server.ListenLoopback(port)
		if err != nil {
			fmt.Fprintf(os.Stderr, "bbflow cannot use %s (%v).\n", name, err)
			return nil
		}
		return listener
	}
	listener := try(settings.Port, fmt.Sprintf("port %d from Settings", settings.Port))
	if listener == nil && last != settings.Port {
		listener = try(last, fmt.Sprintf("its earlier port %d", last))
	}
	if listener == nil {
		if listener, err = server.ListenLoopback(0); err != nil {
			return nil, err
		}
		if settings.Port != 0 || last != 0 {
			fmt.Fprintf(os.Stderr, "bbflow uses the new port %d. Open tabs must open the new address.\n", listener.Addr().(*net.TCPAddr).Port)
		}
	}
	if port := listener.Addr().(*net.TCPAddr).Port; port != last {
		if err = store.SavePort(port); err != nil {
			listener.Close()
			return nil, err
		}
	}
	return listener, nil
}

// shuttingDown reports a server that holds the archive lock but refuses connections. At
// shutdown, a server closes its listener first and releases the lock last.
func shuttingDown(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED)
}

func startServer(target client.Target) error {
	check, err := lockServerFile(target.Dir, "server.lock")
	if errors.Is(err, syscall.EWOULDBLOCK) {
		info, err := target.Health()
		if shuttingDown(err) {
			if err = waitServerRelease(target); err != nil {
				return err
			}
			return startServer(target)
		}
		if err != nil {
			return fmt.Errorf("a server owns %s but cannot be verified: %w", target.Dir, err)
		}
		fmt.Printf("bbflow is already running at %s (PID %d).\n", homeURL(info.Port), info.PID)
		return nil
	}
	if err != nil {
		return err
	}
	err = instance.Remove(target.Dir)
	check()
	if err != nil {
		return err
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	logPath := filepath.Join(target.Dir, "server.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	defer logFile.Close()
	cmd := exec.Command(executable, "--dir", target.Dir, "server", "start")
	cmd.Env = append(os.Environ(), "BBFLOW_SERVER_CHILD=1")
	cmd.Dir = target.Dir
	cmd.Stdout, cmd.Stderr = logFile, logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err = cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	for deadline := time.Now().Add(2 * time.Minute); time.Now().Before(deadline); {
		select {
		case err := <-done:
			return fmt.Errorf("server failed to start (%v); see %s", err, logPath)
		default:
		}
		if info, err := target.Health(); err == nil && info.PID == cmd.Process.Pid && info.DataDir == target.Dir {
			fmt.Printf("bbflow is running at %s (PID %d).\nHistory: %s\nLogs: %s\n", homeURL(info.Port), info.PID, target.Dir, logPath)
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	// This handle belongs to the child just launched. Never kill a process from a saved
	// PID.
	cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		cmd.Process.Kill()
		<-done
	}
	return fmt.Errorf("server did not become ready; see %s", logPath)
}

func stopServer(target client.Target) error {
	unlock, err := lockServerFile(target.Dir, "server.lock")
	if err == nil {
		defer unlock()
		if err = instance.Remove(target.Dir); err != nil {
			return err
		}
		fmt.Printf("No bbflow server is running in %s.\n", target.Dir)
		return nil
	}
	if !errors.Is(err, syscall.EWOULDBLOCK) {
		return err
	}
	// A server that refuses connections is already shutting down. Wait for it.
	if err = target.Stop(); err != nil && !shuttingDown(err) {
		return fmt.Errorf("stop server in %s: %w", target.Dir, err)
	}
	if err = waitServerRelease(target); err != nil {
		return err
	}
	fmt.Printf("Stopped bbflow in %s.\n", target.Dir)
	return nil
}

func waitServerRelease(target client.Target) error {
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); {
		unlock, err := lockServerFile(target.Dir, "server.lock")
		if err == nil {
			unlock()
			return nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return err
		}
		time.Sleep(50 * time.Millisecond)
	}
	return errors.New("server has not released its archive; no replacement was started")
}

// startCompaction limits the compaction before the server serves. server start waits
// two minutes for the server, and an archive of several gigabytes can need more time.
const startCompaction = time.Minute

// compactArchive compacts the ended terminals before the server serves, while no
// terminal records. Then it returns the free pages of the database file to the system.
// The first start after the upgrade to format 26 compacts the earlier terminals and
// rewrites the file once. A compaction that needs more than startCompaction stops. The
// server then compacts the other terminals in the background, and a later start
// rewrites the file. A failure leaves the rows, which every reader reads, and the server
// starts.
func compactArchive(ctx context.Context, store *history.Store) {
	started := time.Now()
	budget, cancel := context.WithTimeout(ctx, startCompaction)
	defer cancel()
	result, runs, err := store.CompactEnded(budget, nil)
	late := errors.Is(budget.Err(), context.DeadlineExceeded)
	if err != nil && budget.Err() == nil {
		fmt.Fprintf(os.Stderr, "bbflow cannot compact some ended terminals: %v\n", err)
	}
	if runs > 0 {
		fmt.Fprintf(os.Stderr, "bbflow compacted %d ended terminals in %s: %d events, %s of data in %s.\n",
			runs, time.Since(started).Round(time.Millisecond), result.Events, size(result.Bytes), size(result.Stored))
	}
	if ctx.Err() != nil {
		return
	}
	if late {
		fmt.Fprintln(os.Stderr, "bbflow compacts the other ended terminals after the start. A later start rewrites the archive file.")
		if err := store.FreePages(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "bbflow cannot free the pages of the archive file: %v\n", err)
		}
		return
	}
	started = time.Now()
	vacuumed, err := store.Shrink(ctx)
	if err != nil && ctx.Err() == nil {
		fmt.Fprintf(os.Stderr, "bbflow cannot shrink the archive file: %v\n", err)
	} else if vacuumed {
		fmt.Fprintf(os.Stderr, "bbflow rewrote the archive file in %s.\n", time.Since(started).Round(time.Millisecond))
	}
}
