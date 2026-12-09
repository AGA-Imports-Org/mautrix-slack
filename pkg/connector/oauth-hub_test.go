package connector

import (
	"context"
	"errors"
	"testing"

	"github.com/rs/zerolog"
	"github.com/slack-go/slack"
	"github.com/slack-go/slack/slackevents"
	"github.com/stretchr/testify/assert"
)

func testHub(auths []slack.EventAuthorization, err error) *oauthHub {
	h := &oauthHub{log: zerolog.Nop(), clients: map[string]*SlackClient{}}
	h.listAuthorizations = func(ctx context.Context, eventContext string) ([]slack.EventAuthorization, error) {
		return auths, err
	}
	return h
}

func callback(ctx string) slackevents.EventsAPIEvent {
	return slackevents.EventsAPIEvent{
		Type:       slackevents.CallbackEvent,
		Data:       &slackevents.EventsAPICallbackEvent{EventContext: ctx, EventID: "Ev1"},
		InnerEvent: slackevents.EventsAPIInnerEvent{Type: "unknown_test_event"},
	}
}

func TestOAuthHubDropsWhenAuthorizationsUnreadable(t *testing.T) {
	h := testHub(nil, errors.New("invalid_auth"))
	h.clients[hubKey("T1", "U1")] = &SlackClient{TeamID: "T1", UserID: "U1"}
	assert.Equal(t, 0, h.dispatch(context.Background(), callback("ctx")))
}

func TestOAuthHubDropsWithoutEventContext(t *testing.T) {
	h := testHub([]slack.EventAuthorization{{TeamID: "T1", UserID: "U1"}}, nil)
	h.clients[hubKey("T1", "U1")] = &SlackClient{TeamID: "T1", UserID: "U1"}
	assert.Equal(t, 0, h.dispatch(context.Background(), callback("")))
}

func TestOAuthHubOnlyListedLoginsAndNoBots(t *testing.T) {
	h := testHub([]slack.EventAuthorization{{TeamID: "T1", UserID: "UBOT", IsBot: true}, {TeamID: "T1", UserID: "U9"}}, nil)
	// U1 and U2 are connected, but Slack says the event is for U9 (not connected here) and a bot: nobody gets it.
	h.clients[hubKey("T1", "U1")] = &SlackClient{TeamID: "T1", UserID: "U1"}
	h.clients[hubKey("T1", "U2")] = &SlackClient{TeamID: "T1", UserID: "U2"}
	assert.Equal(t, 0, h.dispatch(context.Background(), callback("ctx")))
}

func TestOAuthHubRegisterUnregister(t *testing.T) {
	h := testHub(nil, nil)
	a := &SlackClient{TeamID: "T1", UserID: "U1"}
	b := &SlackClient{TeamID: "T1", UserID: "U1"}
	h.register(a)
	h.register(b) // a re-login replaces the old client
	h.unregister(a)
	assert.Same(t, b, h.get("T1", "U1"))
	h.unregister(b)
	assert.Nil(t, h.get("T1", "U1"))
}

func TestOAuthFlowOnlyWhenConfigured(t *testing.T) {
	off := &SlackConnector{}
	for _, f := range off.GetLoginFlows() {
		assert.NotEqual(t, LoginFlowIDOAuth, f.ID)
	}
	_, err := off.CreateLogin(context.Background(), nil, LoginFlowIDOAuth)
	assert.Error(t, err)
	on := &SlackConnector{oauth: testHub(nil, nil)}
	flows := on.GetLoginFlows()
	assert.Equal(t, LoginFlowIDOAuth, flows[len(flows)-1].ID)
}
