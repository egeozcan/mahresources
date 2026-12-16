package application_context

import (
	"errors"
	"time"

	"mahresources/auth"
	"mahresources/models"
)

// ErrCredentialRevoked is returned by RecheckCredential when the credential no
// longer resolves to an enabled account: the session or token is gone, expired
// or disabled, or its account is deleted or disabled.
var ErrCredentialRevoked = errors.New("the credential no longer resolves to an enabled account")

// RecheckCredential reads which account a request's credential (an API token
// when bearer, else a session cookie value) resolves to now, for the server's
// account recheck. Unlike ValidateApiToken and ValidateSession it writes
// nothing (no last-used touch, no expired-row cleanup), and it keeps a
// credential that is gone (ErrCredentialRevoked) apart from one that could not
// be read (the database error, unchanged), so a database hiccup is not
// reported as a sign-out.
func (ctx *MahresourcesContext) RecheckCredential(bearer bool, raw string) (*models.User, error) {
	if raw == "" {
		return nil, ErrCredentialRevoked
	}
	var userID uint
	if bearer {
		var tokens []models.ApiToken
		if err := ctx.db.Where("token_hash = ?", auth.HashToken(raw)).Limit(1).Find(&tokens).Error; err != nil {
			return nil, err
		}
		if len(tokens) == 0 || tokens[0].Disabled || (tokens[0].ExpiresAt != nil && time.Now().After(*tokens[0].ExpiresAt)) {
			return nil, ErrCredentialRevoked
		}
		userID = tokens[0].UserId
	} else {
		var sessions []models.Session
		if err := ctx.db.Where("token_hash = ?", auth.HashToken(raw)).Limit(1).Find(&sessions).Error; err != nil {
			return nil, err
		}
		if len(sessions) == 0 || time.Now().After(sessions[0].ExpiresAt) {
			return nil, ErrCredentialRevoked
		}
		userID = sessions[0].UserId
	}
	var users []models.User
	if err := ctx.db.Where("id = ?", userID).Limit(1).Find(&users).Error; err != nil {
		return nil, err
	}
	if len(users) == 0 || users[0].Disabled {
		return nil, ErrCredentialRevoked
	}
	return &users[0], nil
}
