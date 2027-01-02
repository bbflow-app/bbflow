package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"bbflow/internal/client"
	pb "bbflow/internal/gen/bbflow/v1"
	rpc "bbflow/internal/gen/bbflow/v1/bbflowv1connect"
	"bbflow/internal/history"
	"bbflow/internal/protocol"
)

func (o launchOptions) hasMessage() bool {
	return o.sendDraft || o.handoff || o.set["message"] || len(o.files) > 0
}

func saveMessage(target client.Target, id string, draft *pb.Draft) (int64, error) {
	saved, err := client.Call(target, rpc.WorkspaceServiceClient.ComposerDraft, &pb.ComposerDraftRequest{Session: id, Draft: draft, Latest: true})
	if err != nil {
		return 0, err
	}
	if saved.GetRejected() || saved.GetDraft().GetRevision() <= 0 {
		return 0, errors.New("the draft changed, check the editor")
	}
	return saved.Draft.Revision, nil
}

func (o launchOptions) prepareMessage(target client.Target, id, tool string) (int64, error) {
	if !o.hasMessage() {
		return 0, nil
	}
	state, err := client.Call(target, rpc.WorkspaceServiceClient.ComposerDraft, &pb.ComposerDraftRequest{Session: id})
	if err != nil {
		return 0, err
	}
	d := state.GetDraft()
	if d == nil || d.Pending {
		return 0, errors.New("delivery uncertain, check the message in the editor")
	}
	if o.sendDraft {
		if strings.TrimSpace(d.Text) == "" && len(d.Attachments) == 0 {
			return 0, errors.New("no saved message")
		}
		if !o.handoff {
			return d.Revision, nil
		}
	} else {
		if d.Text != "" || len(d.Attachments) > 0 {
			return 0, errors.New("the editor already has a message, review it before using --send-draft")
		}
		d.Text = o.message
	}
	if o.handoff {
		info, err := client.Call(target, rpc.WorkspaceServiceClient.SessionHandoff, &pb.SessionHandoffRequest{Session: id})
		if err != nil {
			return 0, err
		}
		if !info.Available || info.Prompt == "" || (info.GetResume() != "" && info.GetResume() == tool) {
			return 0, errors.New("handoff unavailable for this launch")
		}
		if !strings.HasPrefix(d.Text, info.Prompt) {
			if d.Text != "" {
				d.Text = "\n\n" + d.Text
			}
			d.Text = info.Prompt + d.Text
		}
		fmt.Fprintln(os.Stderr, info.Prompt)
	}
	for _, path := range o.files {
		file, err := target.Upload(history.SessionID(id), path)
		if err != nil {
			return 0, err
		}
		d.Attachments = append(d.Attachments, file.ID)
	}
	return saveMessage(target, id, d)
}

func (o launchOptions) sendDuringTurn(target client.Target, id, run string) error {
	revision, err := o.prepareMessage(target, id, "")
	if err != nil {
		return err
	}
	if o.now {
		_, err = client.Call(target, rpc.WorkspaceServiceClient.ChatSteer, &pb.ChatSteerRequest{Session: id, Run: run, Revision: revision})
	} else {
		_, err = client.Call(target, rpc.WorkspaceServiceClient.ChatQueue, &pb.ChatQueueRequest{Session: id, Run: run, Revision: revision, Queued: true})
	}
	if err != nil {
		return fmt.Errorf("%w (check the chat and editor before trying again)", err)
	}
	return nil
}

func joinTerminal(target client.Target, id, run string) (*protocol.ClientConn, error) {
	return target.Connect(&pb.Control{Body: &pb.Control_SessionResume{SessionResume: &pb.Resume{Session: id, Run: run, Size: terminalSize(), ScreenOnly: true}}})
}

func ackFrame(conn *protocol.ClientConn, f *pb.Frame) error {
	return conn.Send(&pb.Control{Body: &pb.Control_FrameAck{FrameAck: f.Revision}})
}

// Never reconnect or submit twice. A missing receipt can mean the PTY got the input.
func submitTerminal(target client.Target, id, run string, message int64) error {
	conn, err := joinTerminal(target, id, run)
	if err != nil {
		return err
	}
	defer conn.Close()
	conn.SetReadDeadline(time.Now().Add(30 * time.Second))
	submitted := false
	for {
		event, err := conn.Receive()
		if err != nil {
			return fmt.Errorf("no delivery confirmation, check the editor: %w", err)
		}
		if problem := event.GetError(); problem != "" {
			return errors.New(problem)
		}
		if opened := event.GetSession(); opened != nil && !opened.Active {
			return errors.New("terminal already ended")
		}
		if event.GetExit() != nil {
			return errors.New("terminal exited without a delivery confirmation")
		}
		if f := event.GetFrame(); f != nil {
			if err = ackFrame(conn, f); err != nil {
				return fmt.Errorf("no delivery confirmation: %w", err)
			}
			if !submitted {
				submitted = true
				if err = conn.Send(&pb.Control{Body: &pb.Control_Submit{Submit: message}}); err != nil {
					return fmt.Errorf("delivery uncertain: %w", err)
				}
			}
		}
		if receipt := event.GetInputAck(); receipt != nil {
			if receipt.Error != "" {
				return fmt.Errorf("delivery uncertain: %s", receipt.Error)
			}
			pending, err := strconv.ParseInt(strings.TrimPrefix(receipt.Id, "draft-"), 10, 64)
			if !submitted || !strings.HasPrefix(receipt.Id, "draft-") || err != nil || pending <= message {
				return errors.New("unexpected input receipt, check the editor")
			}
			if _, err = saveMessage(target, id, &pb.Draft{Revision: pending}); err != nil {
				return fmt.Errorf("terminal received the message but the draft did not clear: %w", err)
			}
			return nil
		}
	}
}
