package identity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
)

// Keycloak required actions: things an account must do before its next sign-in
// completes.
const (
	actionUpdatePassword = "UPDATE_PASSWORD"
	actionConfigureTOTP  = "CONFIGURE_TOTP"
)

// ErrAccountMissing reports a subject the identity provider does not know,
// which means somebody removed the account behind a portal user directly.
var ErrAccountMissing = errors.New("the identity provider has no account for this user")

// AccountStatus is the sign-in half of a portal user, which only the identity
// provider knows.
type AccountStatus struct {
	Enabled               bool `json:"enabled"`
	MFAEnabled            bool `json:"mfa_enabled"`
	MFAPending            bool `json:"mfa_pending"`
	PasswordChangePending bool `json:"password_change_pending"`
	// LockedOut is a temporary lock from repeated failed sign-ins.
	LockedOut bool `json:"locked_out"`
}

// AccountStatus implements AccountProvisioner.
func (k *KeycloakAdmin) AccountStatus(ctx context.Context, subject string) (AccountStatus, error) {
	var user struct {
		Enabled         bool     `json:"enabled"`
		RequiredActions []string `json:"requiredActions"`
	}
	if err := k.call(ctx, http.MethodGet, k.userURL(subject), nil, &user); err != nil {
		return AccountStatus{}, err
	}
	otp, err := k.otpCredentials(ctx, subject)
	if err != nil {
		return AccountStatus{}, err
	}
	var lock struct {
		Disabled bool `json:"disabled"`
	}
	if err := k.call(ctx, http.MethodGet, k.lockURL(subject), nil, &lock); err != nil {
		return AccountStatus{}, err
	}
	return AccountStatus{
		Enabled:               user.Enabled,
		MFAEnabled:            len(otp) > 0,
		MFAPending:            slices.Contains(user.RequiredActions, actionConfigureTOTP),
		PasswordChangePending: slices.Contains(user.RequiredActions, actionUpdatePassword),
		LockedOut:             lock.Disabled,
	}, nil
}

// ResetPassword implements AccountProvisioner.
func (k *KeycloakAdmin) ResetPassword(ctx context.Context, subject string) (string, error) {
	temporary, err := temporaryPassword()
	if err != nil {
		return "", err
	}
	err = k.call(ctx, http.MethodPut, k.userURL(subject)+"/reset-password", map[string]any{
		"type": "password", "value": temporary, "temporary": true,
	}, nil)
	if err != nil {
		return "", err
	}
	// Somebody locked out for guessing their old password would otherwise be
	// handed a new one that also does not work.
	return temporary, k.Unlock(ctx, subject)
}

// ResetMFA implements AccountProvisioner. It removes every enrolled one-time
// code device and requires a new one to be enrolled at the next sign-in, so
// losing a phone does not become a way to an account with no second factor.
func (k *KeycloakAdmin) ResetMFA(ctx context.Context, subject string) error {
	// The requirement goes on first: a failure in between then leaves an account
	// that must enrol, rather than one with no second factor.
	if err := k.updateUser(ctx, subject, func(user map[string]any) {
		actions, _ := user["requiredActions"].([]any)
		if !slices.Contains(actions, any(actionConfigureTOTP)) {
			user["requiredActions"] = append(actions, actionConfigureTOTP)
		}
	}); err != nil {
		return err
	}
	otp, err := k.otpCredentials(ctx, subject)
	if err != nil {
		return err
	}
	for _, id := range otp {
		if err := k.call(ctx, http.MethodDelete, k.userURL(subject)+"/credentials/"+url.PathEscape(id), nil, nil); err != nil {
			return err
		}
	}
	return nil
}

// SetEnabled implements AccountProvisioner.
func (k *KeycloakAdmin) SetEnabled(ctx context.Context, subject string, enabled bool) error {
	return k.updateUser(ctx, subject, func(user map[string]any) { user["enabled"] = enabled })
}

// SignOut implements AccountProvisioner.
func (k *KeycloakAdmin) SignOut(ctx context.Context, subject string) error {
	return k.call(ctx, http.MethodPost, k.userURL(subject)+"/logout", nil, nil)
}

// Unlock implements AccountProvisioner.
func (k *KeycloakAdmin) Unlock(ctx context.Context, subject string) error {
	return k.call(ctx, http.MethodDelete, k.lockURL(subject), nil, nil)
}

func (k *KeycloakAdmin) otpCredentials(ctx context.Context, subject string) ([]string, error) {
	var credentials []struct {
		ID   string `json:"id"`
		Type string `json:"type"`
	}
	if err := k.call(ctx, http.MethodGet, k.userURL(subject)+"/credentials", nil, &credentials); err != nil {
		return nil, err
	}
	var ids []string
	for _, c := range credentials {
		if c.Type == "otp" {
			ids = append(ids, c.ID)
		}
	}
	return ids, nil
}

// updateUser reads, changes and writes back the whole representation, because
// Keycloak treats a missing attribute in a PUT as one to clear.
func (k *KeycloakAdmin) updateUser(ctx context.Context, subject string, change func(map[string]any)) error {
	user := map[string]any{}
	if err := k.call(ctx, http.MethodGet, k.userURL(subject), nil, &user); err != nil {
		return err
	}
	change(user)
	return k.call(ctx, http.MethodPut, k.userURL(subject), user, nil)
}

func (k *KeycloakAdmin) userURL(subject string) string {
	return k.usersURL() + "/" + url.PathEscape(subject)
}

func (k *KeycloakAdmin) lockURL(subject string) string {
	return k.baseURL + "/admin/realms/" + url.PathEscape(k.realm) +
		"/attack-detection/brute-force/users/" + url.PathEscape(subject)
}

// call makes one admin API request, encoding in and decoding into out when they
// are given.
func (k *KeycloakAdmin) call(ctx context.Context, method, endpoint string, in, out any) error {
	token, err := k.accessToken(ctx)
	if err != nil {
		return err
	}
	var body io.Reader
	if in != nil {
		encoded, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("failed to build the identity provider request: %w", err)
		}
		body = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := k.http.Do(req)
	if err != nil {
		return fmt.Errorf("failed to reach the identity provider: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return ErrAccountMissing
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("the identity provider refused the request: %s", describe(resp))
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("the identity provider returned an unreadable reply: %w", err)
	}
	return nil
}
