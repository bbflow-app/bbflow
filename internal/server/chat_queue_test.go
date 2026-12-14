package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	pb "bbflow/internal/gen/bbflow/v1"
	"bbflow/internal/history"
	"bbflow/internal/plugin/builtin"
	"bbflow/internal/protocol"
)

func TestChatQueue(t *testing.T) {
	const success = `echo '{"type":"result","session_id":"chat-1","result":"Done"}'`
	for _, test := range []struct {
		name, script string
	}{
		{"send", success},
		{"ACP", ""},
		{"ACP without resume", ""},
		{"ACP setup failure", ""},
		{"stop", success},
		{"shutdown", success},
		{"no resume", `echo '{"type":"result","result":"Done"}'`},
		{"failed", `echo '{"type":"result","session_id":"chat-1","is_error":true,"result":"Error"}'`},
		{"incomplete", `echo '{"type":"system","subtype":"init","session_id":"chat-1"}'`},
		{"bad exit", success + "\nexit 1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("SHELL", "/bin/sh")
			s, _ := composerServer(t)
			s.sessions = map[history.SessionID]*runningSession{}
			ctx, cancel := context.WithCancel(context.Background())
			s.ctx = ctx
			t.Cleanup(func() {
				cancel()
				s.wg.Wait()
				s.jobs.Wait()
				for _, c := range s.connections {
					c.Close()
				}
			})
			project, err := s.addProject("Chat", t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			hold := filepath.Join(t.TempDir(), "hold")
			if err = os.WriteFile(hold, nil, 0600); err != nil {
				t.Fatal(err)
			}
			wait := "while [ -e " + hold + " ]; do sleep 0.05; done"
			kind, script := builtin.ClaudeID, wait+"\n"+test.script+"\n"
			requests := filepath.Join(t.TempDir(), "requests")
			if test.script == "" {
				kind = builtin.AgyID
				script = strings.Replace(acpAgent(requests), `"session/prompt"'*)`, `"session/prompt"'*) `+wait+";", 1)
				if test.name == "ACP setup failure" {
					script = strings.Replace(script, `"session/resume"'*)`, `"session/resume"'*) exit 1;`, 1)
				}
				if test.name == "ACP without resume" {
					script = strings.Replace(script, `"resume":{},`, "", 1)
				}
			}
			tool, args := standInChatTool(t, s, kind, script)
			draft, err := s.prepareProject(ctx, project.ID, "")
			if err != nil {
				t.Fatal(err)
			}
			id := draft.ID
			draft, err = s.savePreparation(&protocol.Configure{Session: id, Preparation: &protocol.PreparationConfig{Revision: draft.Preparation.Revision, ToolID: tool, Chat: true}})
			if err != nil {
				t.Fatal(err)
			}
			first, err := s.composer(id, &protocol.Draft{Text: "first"})
			if err != nil {
				t.Fatal(err)
			}
			detail, err := s.startChatDraft(ctx, &protocol.Start{Session: id, Revision: draft.Preparation.Revision, Message: first.Draft.Revision})
			if err != nil || detail.Run == nil {
				t.Fatalf("start: %v %v", detail, err)
			}
			run := detail.Run.ID
			api := workspaceAPI{s}
			queue := func(rev int64, queued bool) *pb.Composer {
				t.Helper()
				v, err := api.ChatQueue(ctx, &pb.ChatQueueRequest{Session: string(id), Run: string(run), Revision: rev, Queued: queued})
				if err != nil || v.GetQueued() != queued {
					t.Fatalf("queue: %v, %v", v, err)
				}
				return v
			}
			// An ACP process starts before it sends the prompt.
			for deadline := time.Now().Add(10 * time.Second); mustDraft(t, s, id).Text != ""; time.Sleep(10 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("the first message did not clear")
				}
			}
			empty := mustDraft(t, s, id)
			if _, err = s.queueChat(id, run, empty.Revision, true); err == nil {
				t.Fatal("queued an empty draft")
			}
			file, err := s.upload(id, "test.txt", "text/plain", []byte("example"))
			if err != nil {
				t.Fatal(err)
			}
			state, err := s.composer(id, &protocol.Draft{Revision: empty.Revision, Attachments: []int64{file.ID}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.queueChat(id, run, empty.Revision, true); err == nil {
				t.Fatal("queued a stale draft")
			}
			if _, err = s.queueChat(id, "earlier", state.Draft.Revision, true); err == nil {
				t.Fatal("queued for a stale turn")
			}
			if stopped, err := s.stopRun(id, nil, "earlier"); err != nil || stopped {
				t.Fatal("stale stop", stopped, err)
			}
			files := queue(state.Draft.Revision, true)
			for _, latest := range []bool{false, true} {
				reply, err := api.ComposerDraft(ctx, &pb.ComposerDraftRequest{Session: string(id), Latest: latest, Draft: &pb.Draft{Revision: files.Draft.Revision, Text: "replace queue"}})
				if err != nil || !reply.GetQueued() || !reply.GetRejected() || reply.GetDraft().GetRevision() != files.Draft.Revision {
					t.Fatalf("edit of a queued message: %v, %v", reply, err)
				}
			}
			if _, err = s.queueChat(id, run, files.Draft.Revision, true); err == nil {
				t.Fatal("queued twice")
			}
			edit, err := s.composer(id, &protocol.Draft{Text: "stale edit", Revision: state.Draft.Revision})
			if err != nil || !edit.Rejected || !edit.Queued {
				t.Fatalf("replaced queue: %+v %v", edit, err)
			}
			unqueued := queue(files.Draft.Revision, false)
			if len(unqueued.Attachments) != 1 {
				t.Fatal("lost the file")
			}
			second, err := s.composer(id, &protocol.Draft{Revision: unqueued.Draft.Revision, Text: "second", Attachments: []int64{file.ID}})
			if err != nil {
				t.Fatal(err)
			}
			queued := queue(second.Draft.Revision, true)
			if _, err = s.queueChat(id, run, files.Draft.Revision, false); err == nil {
				t.Fatal("unqueued a different message")
			}
			if read, err := s.composer(id, nil); err != nil || !read.Queued || read.Draft.Revision != queued.Draft.Revision {
				t.Fatal("other view", read, err)
			}
			switch test.name {
			case "stop":
				if stopped, err := s.stopRun(id, nil, run); err != nil || !stopped {
					t.Fatal(stopped, err)
				}
			case "shutdown":
				cancel()
			default:
				if err = os.Remove(hold); err != nil {
					t.Fatal(err)
				}
			}
			s.wg.Wait()
			turns, err := s.chatTurns(context.Background(), id)
			if err != nil {
				t.Fatal(err)
			}
			state, err = s.composer(id, nil)
			if err != nil || state.Queued || state.Draft.Pending {
				t.Fatalf("final draft: %+v %v", state, err)
			}
			if test.name == "send" || test.name == "ACP" {
				if len(turns) != 2 || turns[1].Message == nil || turns[1].Message.Text != "second" || len(turns[1].Message.Attachments) != 1 || state.Draft.Text != "" || len(state.Attachments) != 0 {
					t.Fatalf("send: %+v, %+v", turns, state)
				}
				resume := "--resume|chat-1|"
				if test.name == "ACP" {
					args, resume = requests, "session/resume"
				}
				data, err := os.ReadFile(args)
				if err != nil || !strings.Contains(string(data), resume) {
					t.Fatalf("resume: %s %v", data, err)
				}
			} else {
				count := 1
				if test.name == "ACP setup failure" {
					count = 2
				}
				if len(turns) != count || state.Draft.Text != "second" || len(state.Attachments) != 1 || state.Draft.Revision <= queued.Draft.Revision {
					t.Fatalf("recovery: %+v, %+v", turns, state)
				}
				if test.name == "ACP without resume" {
					if s.connection(id).Snapshot() == nil {
						t.Fatal("queue closed the only connection for a manual follow-up")
					}
					if stopped, err := s.stopSession(id, nil); err != nil || !stopped || s.connection(id) != nil {
						t.Fatalf("stop idle agent: %v, %v", stopped, err)
					}
				}
			}
		})
	}
}
