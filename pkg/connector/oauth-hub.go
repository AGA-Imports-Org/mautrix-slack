// mautrix-slack - A Matrix-Slack puppeting bridge.
// Copyright (C) 2026 AGA Imports (fork changes)
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.

package connector

import (
	"context"
	"encoding/json"
	"reflect"
	"sync"
	"time"

	"github.com/rs/zerolog"
	"github.com/slack-go/slack"
	"github.com/slack-go/slack/slackevents"
	"github.com/slack-go/slack/socketmode"
)

// oauthHub is the AGA fork's shared Socket Mode connection for "Sign in with Slack" logins.
//
// A user OAuth token (xoxp-) cannot use RTM, so events come from the Slack app's Events API over Socket Mode. Slack
// spreads one app's events across all of its open socket connections, so the logins cannot each open their own: one
// connection per bridge receives everything, and each event goes only to the logins Slack says it is for
// (apps.event.authorizations.list). When that list cannot be read (for example the app token lacks
// authorizations:read) the hub falls back to the one authorization Slack puts in the event payload itself, which is
// also a person the event is visible to; with neither the event is dropped, never guessed: a DM between two people
// must never reach a third person's login.
type oauthHub struct {
	log     zerolog.Logger
	api     *slack.Client
	socket  *socketmode.Client
	lock    sync.RWMutex
	clients map[string]*SlackClient // "<team id>-<user id>" -> login
	// listAuthorizations is apps.event.authorizations.list; a field so tests can stub it.
	listAuthorizations func(ctx context.Context, eventContext string) ([]slack.EventAuthorization, error)
	// deliver hands one event to one login; a field so tests can count deliveries.
	deliver        func(ctx context.Context, sc *SlackClient, evt any)
	warnedFallback sync.Once
}

func newOAuthHub(log zerolog.Logger, appToken string) *oauthHub {
	api := slack.New("", slack.OptionAppLevelToken(appToken), slack.OptionRetry(slackMaxRetries),
		slack.OptionLog(slackgoZerolog{Logger: log.With().Str("component", "slackgo").Logger()}))
	h := &oauthHub{
		log:     log,
		api:     api,
		clients: make(map[string]*SlackClient),
	}
	h.listAuthorizations = api.ListEventAuthorizationsContext
	h.deliver = func(ctx context.Context, sc *SlackClient, evt any) {
		sc.HandleSlackEvent(sc.UserLogin.Log.WithContext(ctx), evt)
	}
	h.socket = socketmode.New(api, socketmode.OptionLog(slackgoZerolog{Logger: log.With().Str("component", "slackgo socketmode").Logger()}))
	return h
}

func hubKey(teamID, userID string) string { return teamID + "-" + userID }

func (h *oauthHub) register(sc *SlackClient) {
	h.lock.Lock()
	h.clients[hubKey(sc.TeamID, sc.UserID)] = sc
	h.lock.Unlock()
	h.log.Debug().Str("team_id", sc.TeamID).Str("user_id", sc.UserID).Msg("OAuth login joined the shared Socket Mode connection")
}

func (h *oauthHub) unregister(sc *SlackClient) {
	h.lock.Lock()
	if h.clients[hubKey(sc.TeamID, sc.UserID)] == sc {
		delete(h.clients, hubKey(sc.TeamID, sc.UserID))
	}
	h.lock.Unlock()
}

func (h *oauthHub) get(teamID, userID string) *SlackClient {
	h.lock.RLock()
	defer h.lock.RUnlock()
	return h.clients[hubKey(teamID, userID)]
}

func (h *oauthHub) run(ctx context.Context) {
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case evt := <-h.socket.Events:
				h.handle(ctx, evt)
			}
		}
	}()
	for ctx.Err() == nil {
		// RunContext never returns a nil error (staticcheck SA4023), so only the context decides.
		if err := h.socket.RunContext(ctx); ctx.Err() == nil {
			h.log.Err(err).Msg("Shared Socket Mode connection failed, reconnecting in 10 seconds")
			select {
			case <-ctx.Done():
			case <-time.After(10 * time.Second):
			}
		}
	}
}

func (h *oauthHub) handle(ctx context.Context, evt socketmode.Event) {
	if evt.Request != nil && evt.Request.EnvelopeID != "" {
		// Ack first: Slack retries unacked events after 3 seconds, and handling may take longer.
		h.socket.Ack(*evt.Request)
	}
	switch evt.Type {
	case socketmode.EventTypeConnected:
		h.log.Info().Msg("Shared Socket Mode connection is up")
	case socketmode.EventTypeConnectionError:
		h.log.Warn().Msg("Shared Socket Mode connection error")
	case socketmode.EventTypeEventsAPI:
		eaEvt, ok := evt.Data.(slackevents.EventsAPIEvent)
		if !ok || eaEvt.Type != slackevents.CallbackEvent {
			return
		}
		var payload []slack.EventAuthorization
		if evt.Request != nil {
			payload = payloadAuthorizations(evt.Request.Payload)
		}
		h.dispatch(ctx, eaEvt, payload...)
	}
}

// dispatch hands one Events API event to every connected login Slack lists for it.
// payloadAuthorizations reads the "authorizations" Slack puts in an Events API payload (at most one, by design).
func payloadAuthorizations(raw json.RawMessage) []slack.EventAuthorization {
	if len(raw) == 0 {
		return nil
	}
	var p struct {
		Authorizations []slack.EventAuthorization `json:"authorizations"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return nil
	}
	return p.Authorizations
}

func (h *oauthHub) dispatch(ctx context.Context, eaEvt slackevents.EventsAPIEvent, payload ...slack.EventAuthorization) int {
	outer, ok := eaEvt.Data.(*slackevents.EventsAPICallbackEvent)
	if !ok || outer.EventContext == "" {
		h.log.Warn().Str("event_type", eaEvt.InnerEvent.Type).Msg("Event without event_context, dropped")
		return 0
	}
	authCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	auths, err := h.listAuthorizations(authCtx, outer.EventContext)
	if err != nil {
		if len(payload) == 0 {
			h.log.Err(err).Str("event_type", eaEvt.InnerEvent.Type).Str("event_id", outer.EventID).
				Msg("Could not read who an event is for, dropped")
			return 0
		}
		h.warnedFallback.Do(func() {
			h.log.Warn().Err(err).Msg("apps.event.authorizations.list unavailable (give the app token authorizations:read); " +
				"using the event's own authorization, so a second linked person in the same conversation may miss events")
		})
		auths = payload
	}
	inner := rtmEventFromEventsAPI(outer, eaEvt.InnerEvent.Data)
	delivered := 0
	for _, a := range auths {
		if a.IsBot || a.UserID == "" {
			continue
		}
		sc := h.get(a.TeamID, a.UserID)
		if sc == nil {
			continue
		}
		delivered++
		h.log.Debug().Str("event_type", eaEvt.InnerEvent.Type).Str("event_id", outer.EventID).
			Str("user_id", a.UserID).Msg("OAuth event delivered")
		h.deliver(ctx, sc, inner)
	}
	return delivered
}

// rtmEventFromEventsAPI turns an Events API inner event into the RTM event type the bridge's HandleSlackEvent knows
// (slackevents.MessageEvent -> *slack.MessageEvent and so on; the JSON of both is the same Slack event). Types with no
// RTM twin are passed on as they came.
func rtmEventFromEventsAPI(outer *slackevents.EventsAPICallbackEvent, fallback any) any {
	if outer == nil || outer.InnerEvent == nil {
		return fallback
	}
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(*outer.InnerEvent, &head); err != nil || head.Type == "" {
		return fallback
	}
	proto, ok := slack.EventMapping[head.Type]
	if !ok {
		return fallback
	}
	evt := reflect.New(reflect.TypeOf(proto)).Interface()
	if err := json.Unmarshal(*outer.InnerEvent, evt); err != nil {
		return fallback
	}
	return evt
}
