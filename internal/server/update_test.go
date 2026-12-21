package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"bbflow/internal/client"
	pb "bbflow/internal/gen/bbflow/v1"
	rpc "bbflow/internal/gen/bbflow/v1/bbflowv1connect"
	"bbflow/internal/gen/bridge"
	"bbflow/internal/history"
	"bbflow/internal/protocol"
)

// fakeReleases gives the offers of offers in order, and then the last one again. A nil
// offer reports the newest release. Check waits for gate when it is set, and it fails
// with checkFail. Update fails with fail, or returns ended.
type fakeReleases struct {
	mu        sync.Mutex
	offers    []*protocol.Update
	checks    int
	gate      chan struct{}
	checking  chan struct{} // Check sends on it before it waits for gate.
	checkFail error
	updates   []string
	fail      error
	ended     chan error
	// checkPanic and updatePanic make Check and Update panic.
	checkPanic, updatePanic bool
}

func (f *fakeReleases) Check(context.Context) (*protocol.Update, error) {
	f.mu.Lock()
	gate, checking := f.gate, f.checking
	f.mu.Unlock()
	if gate != nil {
		checking <- struct{}{}
		<-gate
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	offer := f.offers[min(f.checks, len(f.offers)-1)]
	f.checks++
	if f.checkPanic {
		panic("fixture: the check panics")
	}
	if f.checkFail != nil {
		return nil, f.checkFail
	}
	if offer == nil {
		return nil, nil
	}
	fresh := *offer
	return &fresh, nil
}

func (f *fakeReleases) Update(_ context.Context, offer protocol.Update, instance string) (<-chan error, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updates = append(f.updates, offer.Available+" "+string(offer.State)+" "+instance)
	if f.updatePanic {
		panic("fixture: the update panics")
	}
	return f.ended, f.fail
}

func (f *fakeReleases) panics(check, update bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checkPanic, f.updatePanic = check, update
}

func (f *fakeReleases) set(fail error, ended chan error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail, f.ended = fail, ended
}

func (f *fakeReleases) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.checks
}

// updateServer runs an in-process server with releases and a status watch.
type updateServer struct {
	t      *testing.T
	target client.Target
	info   protocol.ServerInfo
	watch  *protocol.ClientConn
}

func serveReleases(t *testing.T, releases Releases) *updateServer {
	t.Helper()
	// Clients compare the canonical directory, and the macOS temporary folder is a symlink.
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store, err := history.Open(filepath.Join(directory, "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() {
		_, err := Serve(ctx, listener, store, "0.0.1", releases)
		served <- err
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-served; err != nil {
			t.Error(err)
		}
		store.Close()
	})
	u := &updateServer{t: t, target: client.Target{Dir: directory}}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if u.info, err = u.target.Health(); err == nil {
			break
		} else if time.Now().After(deadline) {
			t.Fatal(err)
		}
	}
	if u.watch, err = u.target.Connect(&pb.Control{Body: &pb.Control_StatusWatch{StatusWatch: &pb.Empty{}}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { u.watch.Close() })
	return u
}

// state returns the release check state of the first statuses message that matches.
func (u *updateServer) state(reason string, match func(protocol.Release) bool) protocol.Release {
	u.t.Helper()
	for {
		u.watch.SetReadDeadline(time.Now().Add(5 * time.Second))
		message, err := u.watch.Receive()
		if err != nil {
			u.t.Fatalf("%s: %v", reason, err)
		}
		if r := message.GetStatuses().GetRelease(); r != nil {
			release := bridge.FromRelease(r)
			if match(release) {
				return release
			}
		}
	}
}

// next returns the offer of the first statuses message whose offer matches.
func (u *updateServer) next(reason string, match func(*protocol.Update) bool) *protocol.Update {
	u.t.Helper()
	return u.state(reason, func(r protocol.Release) bool { return match(r.Offer) }).Offer
}

func (u *updateServer) check() error {
	_, err := client.Call(u.target, rpc.WorkspaceServiceClient.UpdateCheck, &pb.UpdateCheckRequest{})
	return err
}

func (u *updateServer) start(version string, revision int64) error {
	_, err := client.Call(u.target, rpc.WorkspaceServiceClient.UpdateStart, &pb.UpdateStartRequest{Version: version, Revision: revision})
	return err
}

func (u *updateServer) setCheck(enabled bool) {
	u.t.Helper()
	result, err := client.Call(u.target, rpc.WorkspaceServiceClient.SettingsGet, &pb.SettingsGetRequest{})
	settings := bridge.FromSettings(result)
	settings.UpdateCheck = enabled
	if err == nil {
		_, err = client.Call(u.target, rpc.WorkspaceServiceClient.SettingsSave, &pb.SettingsSaveRequest{Settings: bridge.ToSettings(settings)})
	}
	if err != nil {
		u.t.Fatal(err)
	}
}

var offer002 = protocol.Update{Version: "0.0.1", Available: "0.0.2"}

func TestServerOffersAndStartsUpdates(t *testing.T) {
	t.Parallel()
	releases := &fakeReleases{offers: []*protocol.Update{&offer002}}
	u := serveReleases(t, releases)
	offer := u.next("offer after start", func(o *protocol.Update) bool { return o != nil })
	if *offer != (protocol.Update{Revision: 1, Version: "0.0.1", Available: "0.0.2", State: "available"}) {
		t.Fatalf("offer: %+v", offer)
	}
	// A view can start only the offered release.
	if err := u.start("0.0.3", 1); err == nil || !strings.Contains(err.Error(), "not available now") {
		t.Fatal("started another release:", err)
	}
	releases.set(errors.New("download failed"), nil)
	if err := u.start("0.0.2", 1); err != nil {
		t.Fatal(err)
	}
	failed := u.state("failed download", func(r protocol.Release) bool { return r.Failed != nil })
	if *failed.Failed != (protocol.UpdateFailure{Available: "0.0.2", Error: "download failed"}) || failed.Offer == nil || failed.Offer.State != "available" {
		t.Fatalf("failed download: %+v %+v", failed.Failed, failed.Offer)
	}
	// The second attempt starts the updater. It shows as in progress until the updater
	// ends while this server still runs. The start removes the earlier failure.
	ended := make(chan error, 1)
	releases.set(nil, ended)
	if err := u.start("0.0.2", 1); err != nil {
		t.Fatal(err)
	}
	if progress := u.state("update in progress", func(r protocol.Release) bool { return r.Offer != nil && r.Offer.State == "updating" }); progress.Failed != nil {
		t.Fatalf("an update in progress shows an earlier failure: %+v", progress.Failed)
	}
	if err := u.start("0.0.2", 1); err == nil || !strings.Contains(err.Error(), "already in progress") {
		t.Fatal("started a second update:", err)
	}
	// The off setting controls only the daily check. The offer stays.
	u.setCheck(false)
	ended <- errors.New("the restart failed")
	failed = u.state("failed restart", func(r protocol.Release) bool { return r.Failed != nil })
	if failed.Failed.Error != "the restart failed" || failed.Offer == nil || failed.Offer.State != "available" {
		t.Fatalf("state after a failed restart: %+v %+v", failed.Failed, failed.Offer)
	}
	// The server checks only once a day.
	if releases.count() != 1 {
		t.Fatalf("the server checked %d times", releases.count())
	}
	releases.mu.Lock()
	defer releases.mu.Unlock()
	want := []string{"0.0.2 updating " + u.info.Instance, "0.0.2 updating " + u.info.Instance}
	if strings.Join(releases.updates, ",") != strings.Join(want, ",") {
		t.Fatalf("updates: %q", releases.updates)
	}
}

// The views see a running check, its time, and its failure. A failed check keeps the
// offer of the last successful check.
func TestStatusShowsTheCheck(t *testing.T) {
	t.Parallel()
	releases := &fakeReleases{offers: []*protocol.Update{nil, &offer002}, gate: make(chan struct{}), checking: make(chan struct{})}
	u := serveReleases(t, releases)
	<-releases.checking
	if running := u.state("running check", func(r protocol.Release) bool { return r.Checking }); !sameRelease(running, protocol.Release{Version: "0.0.1", CanUpdate: true, Checking: true}) {
		t.Fatalf("running check: %+v", running)
	}
	// Later checks do not wait.
	releases.mu.Lock()
	gate := releases.gate
	releases.gate = nil
	releases.mu.Unlock()
	close(gate)
	newest := u.state("newest release", func(r protocol.Release) bool { return !r.Checking })
	if newest.Offer != nil || newest.Error != "" {
		t.Fatalf("check without a newer release: %+v", newest)
	}
	if checked, err := time.Parse(time.RFC3339, newest.Checked); err != nil || time.Since(checked) > time.Minute {
		t.Fatalf("check time %q: %v", newest.Checked, err)
	}
	if err := u.check(); err != nil {
		t.Fatal(err)
	}
	u.next("offer of a requested check", func(o *protocol.Update) bool { return o != nil })
	releases.mu.Lock()
	releases.checkFail = errors.New("GitHub is down")
	releases.mu.Unlock()
	if err := u.check(); err != nil {
		t.Fatal(err)
	}
	failed := u.state("failed check", func(r protocol.Release) bool { return r.Error != "" })
	if failed.Error != "GitHub is down" || failed.Checking || failed.Offer == nil || failed.Offer.Available != "0.0.2" {
		t.Fatalf("failed check: %+v", failed)
	}
}

// Two checks can end in the same second, with the same result, and so fast that the
// status watch does not see them run. The count of checks still changes the status, so
// that a view sees the end of its check.
func TestEachCheckChangesTheStatus(t *testing.T) {
	t.Parallel()
	releases := &fakeReleases{offers: []*protocol.Update{nil}}
	u := serveReleases(t, releases)
	u.state("first check", func(r protocol.Release) bool { return r.Checks == 1 && !r.Checking })
	for want := int64(2); want <= 4; want++ {
		if err := u.check(); err != nil {
			t.Fatal(err)
		}
		u.state(fmt.Sprint("check ", want), func(r protocol.Release) bool { return r.Checks == want && !r.Checking })
	}
}

// The checks that end during an update apply when the update fails, because the server
// then continues. Until then, the views show the update in progress and the earlier
// check. The failure stays with the release of the update, also when a check changes
// the offer. A failed check keeps the offer of a successful check before it.
func TestChecksDuringUpdateApplyAfterFailure(t *testing.T) {
	at := func(hour int) time.Time { return time.Date(2026, 11, 25, hour, 0, 0, 0, time.UTC) }
	newer := protocol.Update{Version: "0.0.1", Available: "0.0.3"}
	down := errors.New("GitHub is down")
	failure := &protocol.UpdateFailure{Available: "0.0.2", Error: "download failed"}
	first := &protocol.Update{Revision: 1, Version: "0.0.1", Available: "0.0.2", State: "available"}
	second := &protocol.Update{Revision: 2, Version: "0.0.1", Available: "0.0.3", State: "available"}
	for _, tc := range []struct {
		name   string
		during []checkResult
		want   protocol.Release
	}{
		{"same release", []checkResult{{&offer002, nil, at(11)}},
			protocol.Release{Checks: 2, Checked: "2026-11-25T11:00:00Z", Offer: first, Failed: failure}},
		{"newer release", []checkResult{{&newer, nil, at(11)}},
			protocol.Release{Checks: 2, Checked: "2026-11-25T11:00:00Z", Offer: second, Failed: failure}},
		{"no newer release", []checkResult{{nil, nil, at(11)}},
			protocol.Release{Checks: 2, Checked: "2026-11-25T11:00:00Z", Failed: failure}},
		{"failed check", []checkResult{{nil, down, at(11)}},
			protocol.Release{Checks: 2, Checked: "2026-11-25T11:00:00Z", Error: "GitHub is down", Offer: first, Failed: failure}},
		{"newer release, then a failed check", []checkResult{{&newer, nil, at(11)}, {nil, down, at(12)}, {nil, down, at(13)}},
			protocol.Release{Checks: 4, Checked: "2026-11-25T13:00:00Z", Error: "GitHub is down", Offer: second, Failed: failure}},
		{"failed check, then a newer release", []checkResult{{nil, down, at(11)}, {&newer, nil, at(12)}},
			protocol.Release{Checks: 3, Checked: "2026-11-25T12:00:00Z", Offer: second, Failed: failure}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := updates{wake: make(chan struct{}, 1)}
			fresh := func(offer *protocol.Update) *protocol.Update {
				if offer == nil {
					return nil
				}
				copy := *offer
				return &copy
			}
			u.ended(fresh(&offer002), nil, at(10))
			if _, err := u.start("0.0.2", 1); err != nil {
				t.Fatal(err)
			}
			for _, result := range tc.during {
				u.ended(fresh(result.offer), result.err, result.at)
			}
			if state := u.current(); state.Checked != "2026-11-25T10:00:00Z" || state.Error != "" || state.Failed != nil || state.Offer.State != "updating" {
				t.Fatalf("state during the update: %+v %+v", state, state.Offer)
			}
			if len(u.held) > 2 {
				t.Fatalf("held %d results", len(u.held))
			}
			u.failed("0.0.2", errors.New("download failed"))
			if state := u.current(); !sameRelease(state, tc.want) {
				t.Fatalf("state after the failure: %+v %+v %+v", state, state.Offer, state.Failed)
			}
		})
	}
}

// A check request runs at once, also while the setting is off. A running check answers
// another request. The result shows, and a view can start its offer.
func TestCheckNowRunsWhileTheSettingIsOff(t *testing.T) {
	t.Parallel()
	releases := &fakeReleases{offers: []*protocol.Update{nil, &offer002}, gate: make(chan struct{}), checking: make(chan struct{})}
	u := serveReleases(t, releases)
	<-releases.checking
	// A settings save applies at once, also while a slow check runs.
	u.setCheck(false)
	releases.gate <- struct{}{}
	u.state("first check", func(r protocol.Release) bool { return !r.Checking && r.Checked != "" })
	for range 2 {
		if err := u.check(); err != nil {
			t.Fatal(err)
		}
	}
	<-releases.checking
	if err := u.check(); err != nil {
		t.Fatal(err)
	}
	releases.gate <- struct{}{}
	state := u.state("offer while the setting is off", func(r protocol.Release) bool { return r.Offer != nil })
	if state.Checking || *state.Offer != (protocol.Update{Revision: 1, Version: "0.0.1", Available: "0.0.2", State: "available"}) {
		t.Fatalf("state after the check: %+v", state)
	}
	if releases.count() != 2 {
		t.Fatalf("the server checked %d times", releases.count())
	}
	releases.set(nil, make(chan error))
	if err := u.start("0.0.2", 1); err != nil {
		t.Fatal(err)
	}
	u.next("update in progress", func(o *protocol.Update) bool { return o != nil && o.State == "updating" })
}

// A view confirmed a restart, but the executable changed. The update changes nothing,
// and the server checks again at once for a new offer.
func TestStaleOfferChecksAgain(t *testing.T) {
	t.Parallel()
	restart := protocol.Update{Version: "0.0.1", Available: "0.0.2", Installed: true}
	releases := &fakeReleases{offers: []*protocol.Update{&restart, &offer002}}
	u := serveReleases(t, releases)
	u.next("restart offer", func(o *protocol.Update) bool { return o != nil && o.Installed })
	releases.set(fmt.Errorf("%w: it has bbflow 0.0.1 now", ErrStaleOffer), nil)
	if err := u.start("0.0.2", 1); err != nil {
		t.Fatal(err)
	}
	offer := u.next("new offer", func(o *protocol.Update) bool { return o != nil && o.State == "available" && !o.Installed })
	if *offer != (protocol.Update{Revision: 2, Version: "0.0.1", Available: "0.0.2", State: "available"}) || releases.count() != 2 {
		t.Fatalf("offer after a stale restart: %+v after %d checks", offer, releases.count())
	}
	// Another view confirmed the restart before the new check. Its confirmation does
	// not start the download of the new offer.
	if err := u.start("0.0.2", 1); err == nil || !strings.Contains(err.Error(), "changed after you opened it") {
		t.Fatal("an earlier confirmation started the new offer:", err)
	}
	releases.set(nil, make(chan error))
	if err := u.start("0.0.2", 2); err != nil {
		t.Fatal(err)
	}
	u.next("update in progress", func(o *protocol.Update) bool { return o != nil && o.State == "updating" })
	releases.mu.Lock()
	defer releases.mu.Unlock()
	if len(releases.updates) != 2 {
		t.Fatalf("updates: %q", releases.updates)
	}
}

// A check with the same release and action keeps the revision, so an open dialog stays
// valid. Another release or another action gets a new revision.
func TestCheckKeepsTheRevisionOfTheSameOffer(t *testing.T) {
	u := updates{}
	revision := func(offer *protocol.Update) int64 {
		if offer != nil {
			fresh := *offer
			offer = &fresh
		}
		u.ended(offer, nil, time.Now())
		if u.offer == nil {
			return 0
		}
		return u.offer.Revision
	}
	restart := protocol.Update{Version: "0.0.1", Available: "0.0.2", Installed: true}
	newer := protocol.Update{Version: "0.0.1", Available: "0.0.3"}
	for i, want := range []struct {
		offer    *protocol.Update
		revision int64
	}{{&offer002, 1}, {&offer002, 1}, {&restart, 2}, {&newer, 3}, {nil, 0}, {&newer, 4}} {
		if got := revision(want.offer); got != want.revision {
			t.Fatalf("check %d: revision %d, want %d", i, got, want.revision)
		}
	}
}

func TestUpdateSettingKeepsTheNewestSave(t *testing.T) {
	u := updates{enabled: true, revision: 1, wake: make(chan struct{}, 1)}
	u.saved(history.Settings{Revision: 3, UpdateCheck: false})
	// The reply to an earlier save can come later. It does not apply.
	u.saved(history.Settings{Revision: 2, UpdateCheck: true})
	if start, enabled := u.next(time.Time{}); start || enabled {
		t.Fatal("an earlier save turned the check on again")
	}
}

// A development build shows its version, but it cannot check or update.
func TestDevelopmentBuildCannotUpdate(t *testing.T) {
	u := serveReleases(t, nil)
	if state := u.state("status", func(protocol.Release) bool { return true }); !sameRelease(state, protocol.Release{Version: "0.0.1"}) {
		t.Fatalf("release state: %+v", state)
	}
	if err := u.check(); err == nil || !strings.Contains(err.Error(), "cannot check") {
		t.Fatal("checked without releases:", err)
	}
	if err := u.start("0.0.2", 1); err == nil || !strings.Contains(err.Error(), "cannot update") {
		t.Fatal("started an update without releases:", err)
	}
}

// A panic of an update or of a check is a failure of that work. The state then shows no
// work in progress, and the next request starts the work again.
func TestPanicOfAReleaseWorkerIsAFailure(t *testing.T) {
	writer := log.Writer()
	log.SetOutput(io.Discard)
	t.Cleanup(func() { log.SetOutput(writer) })
	releases := &fakeReleases{offers: []*protocol.Update{&offer002}}
	u := serveReleases(t, releases)
	u.next("offer after start", func(o *protocol.Update) bool { return o != nil })
	releases.panics(false, true)
	if err := u.start("0.0.2", 1); err != nil {
		t.Fatal(err)
	}
	failed := u.state("update panic", func(r protocol.Release) bool { return r.Failed != nil })
	if !strings.Contains(failed.Failed.Error, "update failed with an internal error") || strings.Contains(failed.Failed.Error, "fixture") || failed.Offer == nil || failed.Offer.State != "available" {
		t.Fatalf("state after an update panic: %+v %+v", failed.Failed, failed.Offer)
	}
	// The offer is available again, so a second update starts.
	releases.panics(false, false)
	releases.set(errors.New("download failed"), nil)
	if err := u.start("0.0.2", 1); err != nil {
		t.Fatal("the update after a panic did not start:", err)
	}
	u.state("failed download", func(r protocol.Release) bool { return r.Failed != nil && r.Failed.Error == "download failed" })

	releases.panics(true, false)
	if err := u.check(); err != nil {
		t.Fatal(err)
	}
	checked := u.state("check panic", func(r protocol.Release) bool { return !r.Checking && r.Error != "" })
	if !strings.Contains(checked.Error, "release check failed with an internal error") || strings.Contains(checked.Error, "fixture") || checked.Offer == nil {
		t.Fatalf("state after a check panic: %+v", checked)
	}
	// The check job continues, so the next request runs a check.
	releases.panics(false, false)
	count := releases.count()
	if err := u.check(); err != nil {
		t.Fatal(err)
	}
	u.state("check after a panic", func(r protocol.Release) bool { return !r.Checking && r.Error == "" && r.Checks > checked.Checks })
	if releases.count() != count+1 {
		t.Fatalf("the server checked %d times after the panic; want 1", releases.count()-count)
	}
}
