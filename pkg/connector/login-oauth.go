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
	"fmt"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"

	"go.mau.fi/mautrix-slack/pkg/slackid"
)

// LoginFlowIDOAuth is the AGA fork's "Sign in with Slack" login: the person's own user OAuth token (xoxp-), which
// the AGA app gets from Slack's OAuth v2 flow and hands to the bridge through the provisioning API.
const LoginFlowIDOAuth = "oauth"
const LoginStepIDOAuthToken = "fi.mau.slack.login.enter_oauth_token"

type SlackOAuthLogin struct {
	User *bridgev2.User
	Main *SlackConnector
}

var _ bridgev2.LoginProcessUserInput = (*SlackOAuthLogin)(nil)

func (s *SlackOAuthLogin) Start(ctx context.Context) (*bridgev2.LoginStep, error) {
	return &bridgev2.LoginStep{
		Type:   bridgev2.LoginStepTypeUserInput,
		StepID: LoginStepIDOAuthToken,
		UserInputParams: &bridgev2.LoginUserInputParams{
			Fields: []bridgev2.LoginInputDataField{{
				Type:        bridgev2.LoginInputFieldTypeToken,
				ID:          "user_token",
				Name:        "User OAuth token",
				Description: "Your Slack user token from Sign in with Slack (starts with `xoxp-`)",
				Pattern:     "^xoxp-.+$",
			}},
		},
	}, nil
}

func (s *SlackOAuthLogin) Cancel() {}

func (s *SlackOAuthLogin) SubmitUserInput(ctx context.Context, input map[string]string) (*bridgev2.LoginStep, error) {
	if s.Main.oauth == nil {
		return nil, fmt.Errorf("sign in with Slack is not configured on this bridge")
	}
	token := input["user_token"]
	client := makeSlackClient(&s.User.Log, token, "", "")
	info, err := client.AuthTestContext(ctx)
	if err != nil {
		return nil, wrapSlackLoginError(err)
	}
	if info.BotID != "" {
		return nil, fmt.Errorf("that is a bot token, not a user token")
	}
	ul, err := s.User.NewLogin(ctx, &database.UserLogin{
		ID:         slackid.MakeUserLoginID(info.TeamID, info.UserID),
		RemoteName: fmt.Sprintf("%s - %s", info.Team, info.User),
		Metadata: &slackid.UserLoginMetadata{
			Token: token,
		},
	}, &bridgev2.NewLoginParams{
		DeleteOnConflict:  true,
		DontReuseExisting: false,
	})
	if err != nil {
		return nil, err
	}
	sc := ul.Client.(*SlackClient)
	go sc.Connect(ul.Log.WithContext(context.Background()))
	return &bridgev2.LoginStep{
		Type:         bridgev2.LoginStepTypeComplete,
		StepID:       LoginStepIDComplete,
		Instructions: fmt.Sprintf("Successfully logged into %s as %s", info.Team, info.User),
		CompleteParams: &bridgev2.LoginCompleteParams{
			UserLoginID: ul.ID,
			UserLogin:   ul,
		},
	}, nil
}
