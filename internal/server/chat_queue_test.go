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
		{"Claude steer", success},
		{"Codex steer", `{"id":5,"result":{"turnId":"t"}}`},
		{"Codex direct steer", `{"id":5,"result":{"turnId":"t"}}`},
		{"Codex reject", `{"id":5,"error":{"message":"no active turn"}}`},
		{"Codex uncertain", `{"id":5,"result":{"turnId":"other"}}`},
		{"ACP", ""},
		{"ACP without resume", ""},
		{"ACP setup failure", ""},
		{"stop", success},
		{"shutdown", success},
		{"no resume", `echo '{"type":"result","result":"Done"}'`},
		{"failed", `echo '{"type":"result","session_id":"chat-1","is_error":true,"result":"Error"}'`},
		{"incomplete", `echo '{"type":"system","subtype":"init","session_id":"chat-1"}'`},
		{"exit during background work", `echo '{"type":"system","subtype":"background_tasks_changed","tasks":[{"task_id":"a"}]}'
echo '{"type":"result","session_id":"chat-1","result":"Started"}'`},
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
			if test.name == "Claude steer" {
				script = `IFS= read -r second || exit 1
case "$second" in *second*test.txt*) ;; *) exit 1;; esac
uuid=$(printf '%s' "$second" | sed 's/.*"uuid":"\([^"]*\)".*/\1/')
echo '{"type":"result","session_id":"chat-1","result":"First reply","user_message_uuids":["first"]}'
` + wait + `
printf '{"type":"result","session_id":"chat-1","result":"Done","user_message_uuids":["%s"]}\n' "$uuid"
`
			}
			if strings.HasPrefix(test.name, "Codex ") {
				kind = builtin.CodexID
				script = `IFS= read -r init
echo '{"id":1,"result":{}}'
IFS= read -r initialized
IFS= read -r thread
echo '{"id":2,"result":{"thread":{"id":"th"}}}'
IFS= read -r turn
echo '{"id":3,"result":{"turn":{"id":"t"}}}'
IFS= read -r steer || exit 1
case "$steer" in *turn/steer*expectedTurnId*'"t"'*second*test.txt*threadId*'"th"'*) ;; *) exit 1;; esac
echo '` + test.script + `'
` + wait + `
echo '{"method":"turn/completed","params":{"threadId":"th","turn":{"id":"t","status":"completed"}}}'
`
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
			if detail.CanSteer != (kind == builtin.CodexID || kind == builtin.ClaudeID) {
				t.Fatalf("canSteer for %s: %v", kind, detail.CanSteer)
			}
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
			direct := test.name == "Codex direct steer"
			revision := second.Draft.Revision
			if !direct {
				revision = queue(revision, true).Draft.Revision
			}
			if _, err = s.queueChat(id, run, files.Draft.Revision, false); err == nil {
				t.Fatal("unqueued a different message")
			}
			if read, err := s.composer(id, nil); err != nil || read.Queued == direct || read.Draft.Revision != revision {
				t.Fatal("other view", read, err)
			}
			steer := strings.HasSuffix(test.name, " steer")
			reject, uncertain := test.name == "Codex reject", test.name == "Codex uncertain"
			if _, err := s.steerChat(id, "earlier", revision); err == nil {
				t.Fatal("accepted a stale run")
			}
			if _, err := s.steerChat(id, run, unqueued.Draft.Revision); err == nil {
				t.Fatal("accepted a stale draft")
			}
			if steer || reject || uncertain || kind == builtin.AgyID {
				// Keep room for both a premature warning and a final receipt.
				w := &draftWatcher{changed: make(chan struct{}, 2)}
				s.watchMu.Lock()
				s.watchers = map[history.SessionID]map[*draftWatcher]struct{}{id: {w: {}}}
				s.watchMu.Unlock()
				req := &pb.ChatSteerRequest{Session: string(id), Run: string(run), Revision: revision}
				// Two views can send the same revision at the same time.
				type reply struct {
					state *pb.Composer
					err   error
				}
				replies := make(chan reply, 2)
				for range 2 {
					go func() {
						got, err := api.ChatSteer(ctx, req)
						replies <- reply{got, err}
					}()
				}
				first, second := <-replies, <-replies
				if first.err != nil {
					first, second = second, first
				}
				if (first.err == nil) != steer || second.err == nil {
					t.Fatalf("steer results: %v, %v", first.err, second.err)
				}
				if (steer || reject || uncertain) && (len(w.changed) != 1 || w.latest.Draft.Pending != uncertain) {
					t.Fatalf("expected only the delivery outcome, got %d updates, latest %+v", len(w.changed), w.latest)
				}
				if steer {
					if got := first.state; got.GetQueued() || got.Draft.Pending || got.Draft.Text != "" {
						t.Fatalf("steer: %+v", got)
					}
					turns, err := s.chatTurns(ctx, id)
					if err != nil || len(turns) != 1 || turns[0].Ended != "" {
						t.Fatalf("live chat: %+v %v", turns, err)
					}
					checkFollowUp(t, turns[0])
				}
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
			if err != nil || state.Queued || state.Draft.Pending != uncertain {
				t.Fatalf("final draft: %+v %v", state, err)
			}
			if (reject || uncertain) && (len(turns) != 1 || !turns[0].Result || turns[0].ReplyError) {
				t.Fatalf("steer failure interrupted the turn: %+v", turns)
			}
			if reject && len(turns[0].Steps) != 0 {
				t.Fatalf("rejected follow-up in chat: %+v", turns[0].Steps)
			}
			if uncertain && (len(turns[0].Steps) != 1 || turns[0].Steps[0].Message == nil || turns[0].Steps[0].Message.Confirmed) {
				t.Fatalf("lost unconfirmed follow-up: %+v", turns[0].Steps)
			}
			if steer {
				if len(turns) != 1 || !turns[0].Result || state.Draft.Text != "" || len(state.Attachments) != 0 {
					t.Fatalf("steer: %+v, %+v", turns, state)
				}
				checkFollowUp(t, turns[0])
				if kind == builtin.ClaudeID && turns[0].Reply != "Done" {
					t.Fatalf("lost second response: %+v", turns[0])
				}
			} else if test.name == "send" || test.name == "ACP" {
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
				if len(turns) != count || state.Draft.Text != "second" || len(state.Attachments) != 1 || state.Draft.Revision <= revision {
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

func TestRejectedFollowUpAfterReply(t *testing.T) {
	s, sid := composerServer(t)
	run, err := s.store.NewChatRun(sid, history.ChatPrint, "claude", "Claude Code", history.Choices{})
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		`{"type":"assistant","message":{"content":[{"type":"text","text":"Final reply"}]}}`,
		`{"type":"result","result":"Final reply"}`,
	} {
		if _, err := s.store.Append(sid, run.ID, history.EventStdout, []byte(line+"\n"), ""); err != nil {
			t.Fatal(err)
		}
	}
	pending, err := s.store.SaveChatFollowUp(sid, run.ID, 0, []byte(`{"text":"Too late","pending":true}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.SaveChatFollowUp(sid, run.ID, pending, []byte(`{"text":"Too late","pending":false}`)); err != nil {
		t.Fatal(err)
	}
	record, err := s.store.RunRecord(sid, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	r := &runningSession{id: sid, chat: true}
	var live, replay protocol.ChatTurn
	if err := r.liveChat(t.Context(), s.store, record, &live); err != nil {
		t.Fatal(err)
	}
	if err := s.parseTurn(t.Context(), sid, record, record.Last, &replay, nil); err != nil {
		t.Fatal(err)
	}
	for _, turn := range []protocol.ChatTurn{live, replay} {
		if turn.Reply != "Final reply" || len(turn.Steps) != 0 {
			t.Fatalf("expected the reply only, got %+v", turn)
		}
	}
}

func checkFollowUp(t *testing.T, turn protocol.ChatTurn) {
	t.Helper()
	count := 0
	for _, step := range turn.Steps {
		if m := step.Message; m != nil {
			count++
			if m.Text != "second" || !m.Confirmed || len(m.Attachments) != 1 || m.Attachments[0].Name != "test.txt" {
				t.Fatalf("follow-up: %+v", m)
			}
		}
	}
	if turn.Message == nil || turn.Message.Text != "first" || count != 1 {
		t.Fatalf("wrong messages: %+v", turn)
	}
}
