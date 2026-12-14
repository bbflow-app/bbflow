package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"bbflow/internal/client"
	pb "bbflow/internal/gen/bbflow/v1"
	"bbflow/internal/protocol"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// Use an alternate screen. The host keeps its scrollback and never receives
// the agent's original output. This view only forwards keyboard input.
func attachSession(target client.Target, id string, fit bool) error {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return errors.New("attach needs a terminal on stdin and stdout")
	}
	session, err := readSession(target, id)
	if err != nil {
		return err
	}
	if session.Run == nil || session.Run.Status.Ended() || (session.Preparation != nil && session.Preparation.Chat) {
		return errors.New("attach needs a live terminal")
	}
	conn, err := joinTerminal(target, id, string(session.Run.ID))
	if err != nil {
		return err
	}
	defer conn.Close()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT, syscall.SIGQUIT, syscall.SIGWINCH)
	defer signal.Stop(signals)
	state, err := term.MakeRaw(fd)
	if err != nil {
		return err
	}
	defer term.Restore(fd, state)
	if _, err = io.WriteString(os.Stdout, "\x1b[?1049h"); err != nil {
		return err
	}
	defer io.WriteString(os.Stdout, "\x1b[0m\x1b[?1l\x1b[?66l\x1b[?2004l\x1b[?7h\x1b[?25h\x1b[?1049l")
	return viewTerminal(conn, signals, fit)
}

func checkViewSize(shown, window *pb.Size) error {
	if shown.Cols > window.Cols || shown.Rows > window.Rows {
		return errors.New("shared terminal is larger than this view, enlarge the window or attach with --fit")
	}
	return nil
}

func viewTerminal(conn *protocol.ClientConn, signals <-chan os.Signal, fit bool) error {
	type reply struct {
		event *pb.Event
		err   error
	}
	incoming := make(chan reply)
	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			conn.SetReadDeadline(time.Now().Add(25 * time.Second))
			event, err := conn.Receive()
			select {
			case incoming <- reply{event, err}:
			case <-done:
				return
			}
			if err != nil {
				return
			}
		}
	}()
	ping := time.NewTicker(8 * time.Second)
	defer ping.Stop()
	keys := time.NewTicker(10 * time.Millisecond)
	defer keys.Stop()
	fds := []unix.PollFd{{Fd: int32(os.Stdin.Fd()), Events: unix.POLLIN}}
	var data [4096]byte
	var shown *pb.Size
	var seq uint64
	var pending string
	var detaching, ready bool
	var deadline <-chan time.Time
	resize := func(size *pb.Size) error {
		return conn.Send(&pb.Control{Body: &pb.Control_Resize{Resize: size}})
	}
	for {
		select {
		case <-deadline:
			return errors.New("detached without confirmation of the last input")
		case sig := <-signals:
			if sig != syscall.SIGWINCH {
				return fmt.Errorf("detached on %v", sig)
			}
			if shown != nil {
				size, err := viewSize()
				if err != nil {
					return err
				}
				if !fit {
					if err := checkViewSize(shown, size); err != nil {
						return err
					}
					continue
				}
				ready = size.Cols == shown.Cols && size.Rows == shown.Rows
				if err := resize(size); err != nil {
					return err
				}
			}
		case <-ping.C:
			if err := conn.Send(&pb.Control{Body: &pb.Control_Ping{Ping: &pb.Empty{}}}); err != nil {
				return err
			}
		case <-keys.C:
			if !ready || detaching {
				continue
			}
			n, err := unix.Poll(fds, 0)
			if err == unix.EINTR {
				continue
			}
			if err != nil {
				return err
			}
			if n == 0 {
				continue
			}
			n, err = os.Stdin.Read(data[:])
			if err != nil {
				return err
			}
			if at := bytes.IndexByte(data[:n], 0x1d); at >= 0 {
				n = at
				detaching = true
				deadline = time.After(5 * time.Second)
			}
			if n > 0 {
				seq++
				pending = strconv.FormatUint(seq, 10)
				input := &pb.Keystrokes{Data: data[:n], Id: pending}
				if err = conn.Send(&pb.Control{Body: &pb.Control_Input{Input: input}}); err != nil {
					return fmt.Errorf("input delivery uncertain: %w", err)
				}
			}
			if detaching && pending == "" {
				return nil
			}
		case result := <-incoming:
			if result.err != nil {
				return fmt.Errorf("terminal disconnected, check the last input: %w", result.err)
			}
			event := result.event
			if problem := event.GetError(); problem != "" {
				return errors.New(problem)
			}
			if opened := event.GetSession(); opened != nil && !opened.Active {
				return errors.New("terminal already ended")
			}
			if exit := event.GetExit(); exit != nil {
				if exit.Error != "" {
					return errors.New(exit.Error)
				}
				if pending != "" {
					return errors.New("terminal ended without confirmation of the last input")
				}
				return nil
			}
			if receipt := event.GetInputAck(); receipt != nil {
				if receipt.Error != "" {
					return errors.New(receipt.Error)
				}
				if receipt.Id == pending {
					pending = ""
					if detaching {
						return nil
					}
				}
			}
			if f := event.GetFrame(); f != nil {
				first := shown == nil
				shown = f.Size
				size, err := viewSize()
				if err != nil {
					return err
				}
				if shown == nil {
					return errors.New("missing terminal size")
				}
				if err := checkViewSize(shown, size); err != nil {
					if !fit || ready {
						return err
					}
				} else {
					screen := bytes.Replace(f.Data, []byte("\x1b[3J"), nil, 1)
					if _, err := os.Stdout.Write(screen); err != nil {
						return err
					}
					ready = true
				}
				if err := ackFrame(conn, f); err != nil {
					return err
				}
				if first && fit {
					if err := resize(size); err != nil {
						return err
					}
				}
			}
		}
	}
}

func viewSize() (*pb.Size, error) {
	cols, rows, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil {
		return nil, err
	}
	if cols < 2 || rows < 1 {
		return nil, errors.New("enlarge the terminal window before attaching")
	}
	return &pb.Size{Cols: uint32(min(512, cols)), Rows: uint32(min(256, rows))}, nil
}
