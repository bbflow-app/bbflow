package server

import (
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"

	pb "bbflow/internal/gen/bbflow/v1"
	"bbflow/internal/guard"
	"bbflow/internal/history"
	webpush "github.com/SherClockHolmes/webpush-go"
)

func (s *workspaceAPI) PushKey(context.Context, *pb.PushKeyRequest) (*pb.PushKeyResult, error) {
	_, public, err := s.store.PushKeys(webpush.GenerateVAPIDKeys)
	return &pb.PushKeyResult{PublicKey: public}, err
}

// Only send to known push services. Endpoints come from clients and can contain secrets.
func validEndpoint(endpoint string) bool {
	if len(endpoint) > 4096 {
		return false
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || len(u.Path) < 2 || u.Fragment != "" {
		return false
	}
	switch u.Host {
	case "fcm.googleapis.com", "updates.push.services.mozilla.com":
		return true
	}
	return strings.HasSuffix(u.Host, ".push.apple.com") || strings.HasSuffix(u.Host, ".notify.windows.com")
}

func (s *workspaceAPI) PushSubscribe(ctx context.Context, req *pb.PushSubscribeRequest) (*pb.PushState, error) {
	if !validEndpoint(req.Endpoint) {
		return nil, errors.New("This push service is not supported.")
	}
	auth, err := base64.RawURLEncoding.DecodeString(req.Auth)
	if err != nil || len(auth) != 16 {
		return nil, errors.New("Invalid push authentication key.")
	}
	key, err := base64.RawURLEncoding.DecodeString(req.P256Dh)
	if err != nil {
		return nil, errors.New("Invalid push public key.")
	}
	if _, err = ecdh.P256().NewPublicKey(key); err != nil {
		return nil, errors.New("Invalid push public key.")
	}
	rpc := currentRPC(ctx)
	err = s.store.Subscribe(history.PushSubscription{Endpoint: req.Endpoint, Auth: req.Auth, P256dh: req.P256Dh, Host: rpc.host, Login: rpc.remoteLogin})
	return &pb.PushState{Enabled: err == nil}, err
}

func (s *workspaceAPI) PushUnsubscribe(ctx context.Context, req *pb.PushEndpoint) (*pb.PushState, error) {
	return &pb.PushState{}, s.store.Unsubscribe(req.Endpoint)
}

func (s *workspaceAPI) PushStatus(ctx context.Context, req *pb.PushEndpoint) (*pb.PushState, error) {
	if req.Endpoint == "" {
		return &pb.PushState{}, nil
	}
	subs, err := s.store.PushSubscriptions(req.Endpoint, s.info.Port)
	return &pb.PushState{Enabled: len(subs) > 0}, err
}

func (s *workspaceAPI) PushTest(ctx context.Context, req *pb.PushEndpoint) (*pb.PushTestResult, error) {
	if req.Endpoint == "" {
		return nil, errors.New("Turn on chat notifications first.")
	}
	subs, err := s.store.PushSubscriptions(req.Endpoint, s.info.Port)
	if err != nil {
		return nil, err
	}
	if len(subs) == 0 {
		return nil, errors.New("Turn on chat notifications first.")
	}
	if err := s.sendPush(ctx, subs[0], "Test notification", "/settings"); err != nil {
		log.Printf("cannot send test notification: %v", err)
		return nil, err
	}
	return &pb.PushTestResult{Accepted: true}, nil
}

func (s *workspaceAPI) ChatViewed(ctx context.Context, req *pb.ChatViewedRequest) (*pb.ChatViewedResult, error) {
	id := history.RunID(req.Run)
	s.mu.Lock()
	defer s.mu.Unlock()
	if cancel := s.pendingPush[id]; cancel != nil {
		cancel()
	} else if r := s.sessions[history.SessionID(req.Session)]; r != nil && r.chat {
		// A chat read can see the saved exit before startChat schedules the notification.
		r.viewed = id
	}
	return &pb.ChatViewedResult{Viewed: true}, nil
}

func (s *Server) schedulePush(r *runningSession, run history.Run, delay time.Duration) {
	if run.Status != history.RunExited && run.Status != history.RunFailed {
		return
	}
	subs, err := s.store.PushSubscriptions("", s.info.Port)
	if err != nil {
		log.Printf("cannot read push subscriptions: %v", err)
		return
	}
	if len(subs) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.viewed == run.ID || s.pendingPush[run.ID] != nil {
		return
	}
	if s.pendingPush == nil {
		s.pendingPush = make(map[history.RunID]context.CancelFunc)
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.pendingPush[run.ID] = cancel
	s.jobs.Add(1)
	guard.Go("chat notification", func() {
		defer s.jobs.Done()
		defer cancel()
		defer func() {
			s.mu.Lock()
			delete(s.pendingPush, run.ID)
			s.mu.Unlock()
		}()
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		body := "Chat turn finished"
		if run.Status == history.RunFailed || run.Detail != "" {
			body = "Chat turn failed"
		}
		s.notifySession(ctx, subs, run.SessionID, body)
	})
}

func (s *Server) notifySession(ctx context.Context, subs []history.PushSubscription, id history.SessionID, body string) {
	for _, p := range subs {
		if ctx.Err() != nil {
			return
		}
		// The user may have switched notifications or remote access off during the delay.
		active, err := s.store.PushSubscriptions(p.Endpoint, s.info.Port)
		if err == nil && len(active) == 1 && active[0] == p {
			err = s.sendPush(ctx, p, body, "/sessions/"+url.PathEscape(string(id)))
		}
		if err != nil && ctx.Err() == nil {
			log.Printf("cannot send session notification: %v", err)
		}
	}
}

type pushClient struct {
	mu        sync.Mutex
	tokens    map[string]pushToken
	transport http.RoundTripper
}

type pushToken struct {
	header  string
	refresh time.Time
}

func (c *pushClient) Do(req *http.Request) (*http.Response, error) {
	// Apple limits how often a sender can change the JWT. The library signs a fresh
	// 12-hour token per call. Reuse one for the same audience for up to 11 hours.
	if host := req.URL.Host; strings.HasSuffix(host, ".push.apple.com") {
		c.mu.Lock()
		if c.tokens == nil {
			c.tokens = make(map[string]pushToken)
		}
		token := c.tokens[host]
		if time.Now().After(token.refresh) {
			token = pushToken{header: req.Header.Get("Authorization"), refresh: time.Now().Add(11 * time.Hour)}
			c.tokens[host] = token
		}
		req.Header.Set("Authorization", token.header)
		c.mu.Unlock()
	}
	client := http.Client{
		Transport: c.transport, Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return client.Do(req)
}

func (s *Server) sendPush(ctx context.Context, p history.PushSubscription, body, path string) error {
	if !validEndpoint(p.Endpoint) {
		return errors.New("This push service is not supported.")
	}
	private, public, err := s.store.PushKeys(webpush.GenerateVAPIDKeys)
	if err != nil {
		return err
	}
	data, err := json.Marshal(map[string]string{"body": body, "path": path})
	if err != nil {
		return err
	}
	sub := webpush.Subscription{Endpoint: p.Endpoint, Keys: webpush.Keys{Auth: p.Auth, P256dh: p.P256dh}}
	resp, err := webpush.SendNotificationWithContext(ctx, data, &sub, &webpush.Options{
		HTTPClient: &s.push, Subscriber: "https://github.com/bbflow-app/bbflow", TTL: 300, Urgency: webpush.UrgencyHigh,
		VAPIDPublicKey: public, VAPIDPrivateKey: private,
	})
	if err != nil {
		// A transport error can include the secret endpoint. Report only the cause.
		if request, ok := errors.AsType[*url.Error](err); ok {
			if request.Timeout() {
				return errors.New("The push service request timed out.")
			}
			if _, ok := errors.AsType[*net.DNSError](request); ok {
				return errors.New("Could not resolve the push service host name.")
			}
			if cause, ok := errors.AsType[syscall.Errno](request); ok {
				return fmt.Errorf("Could not reach the push service: %w", cause)
			}
			return fmt.Errorf("The push service request failed (%T).", request.Err)
		}
		return fmt.Errorf("Could not prepare the notification: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotFound, http.StatusGone:
		if err := s.store.Unsubscribe(p.Endpoint); err != nil {
			return err
		}
		return errors.New("The subscription expired. Turn on chat notifications again.")
	default:
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("The push service rejected the notification (HTTP %d).", resp.StatusCode)
		}
	}
	return nil
}
