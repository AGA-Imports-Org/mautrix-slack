package connector

import (
	"context"
	"errors"
	"testing"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"
	"maunium.net/go/mautrix/id"
)

// AGA 12/10: logins made through the provisioning API never got a management room. Every connected login now asks for
// one (idempotently), and a person with no Matrix account yet is skipped without a panic.
func TestEnsureManagementRoom(t *testing.T) {
	orig := managementRoomFor
	defer func() { managementRoomFor = orig }()
	ctx := zerolog.Nop().WithContext(context.Background())

	var asked []id.UserID
	managementRoomFor = func(ctx context.Context, user *bridgev2.User) (id.RoomID, error) {
		asked = append(asked, user.MXID)
		if user.MXID == "@tova=40agaimport.com:chat.agaimports.com" {
			return "", errNoMatrixAccount
		}
		return "!mgmt:chat.agaimports.com", nil
	}
	for _, mxid := range []id.UserID{"@e.klein=40agaimport.com:chat.agaimports.com", "@tova=40agaimport.com:chat.agaimports.com"} {
		sc := &SlackClient{UserLogin: &bridgev2.UserLogin{User: &bridgev2.User{User: &database.User{MXID: mxid}}}}
		sc.ensureManagementRoom(ctx)
	}
	if len(asked) != 2 {
		t.Fatalf("want a management room asked for both logins, got %v", asked)
	}
	// no login or no user: nothing asked, no panic
	(&SlackClient{}).ensureManagementRoom(ctx)
	(&SlackClient{UserLogin: &bridgev2.UserLogin{}}).ensureManagementRoom(ctx)
	// a panic inside is recovered
	managementRoomFor = func(context.Context, *bridgev2.User) (id.RoomID, error) { panic(errors.New("boom")) }
	(&SlackClient{UserLogin: &bridgev2.UserLogin{User: &bridgev2.User{User: &database.User{MXID: "@x:y"}}}}).ensureManagementRoom(ctx)
	if len(asked) != 2 {
		t.Fatalf("asked for a room without a user: %v", asked)
	}
}
