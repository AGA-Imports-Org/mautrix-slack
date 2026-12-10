package connector

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/rs/zerolog"
	"github.com/slack-go/slack"
)

// AGA 12/10: the app logged a fresh Sign in with Slack login out while Connect was still booting it. LogoutRemote set
// s.Client to nil between team.info and users.info, and GetUserInfoContext panicked on the nil client, crashing the
// whole bridge. A logout mid-Connect must stop the connect quietly, never panic.
func TestConnectStopsWhenLoggedOutMidBoot(t *testing.T) {
	var sc *SlackClient
	var userInfoCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/team.info":
			sc.Disconnect() // the logout lands while Connect is between its boot calls
			_, _ = w.Write([]byte(`{"ok":true,"team":{"id":"T06M4NWGE7M","name":"AGA Imports","domain":"agaimports"}}`))
		case "/users.info":
			userInfoCalls.Add(1)
			_, _ = w.Write([]byte(`{"ok":true,"user":{"id":"U07995E8LU9","name":"e.klien","profile":{"email":"e.klein@agaimport.com"}}}`))
		default:
			_, _ = w.Write([]byte(`{"ok":false,"error":"unknown_method"}`))
		}
	}))
	defer srv.Close()
	sc = &SlackClient{
		Client: slack.New("xoxp-test", slack.OptionAPIURL(srv.URL+"/")),
		UserID: "U07995E8LU9",
		TeamID: "T06M4NWGE7M",
	}
	ctx := zerolog.Nop().WithContext(context.Background())

	panicked := func() (p any) {
		defer func() { p = recover() }()
		sc.Connect(ctx)
		return nil
	}()
	if panicked != nil {
		t.Fatalf("Connect panicked after a logout mid-boot: %v", panicked)
	}
	if n := userInfoCalls.Load(); n != 0 {
		t.Fatalf("Connect kept booting a logged-out login (users.info called %d times)", n)
	}
	if sc.Client != nil {
		t.Fatal("Connect brought a logged-out client back")
	}
}

// After a logout, the sync helpers that run in Connect's goroutines must not panic on the nil client.
func TestSyncHelpersSurviveNilClient(t *testing.T) {
	sc := &SlackClient{IsRealUser: true, Main: &SlackConnector{}}
	sc.Main.Config.DMOnly = true // unlimited: the conversation loop runs at least once
	ctx := zerolog.Nop().WithContext(context.Background())
	if got := sc.getLatestMessageIDs(ctx); got != nil {
		t.Fatalf("want nil latest IDs with no client, got %v", got)
	}
	if _, err := sc.fetchConversationsForSync(ctx, dmConversationTypes); err == nil {
		t.Fatal("want an error fetching conversations with no client")
	}
}
