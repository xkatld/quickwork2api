package oauth

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"quickwork-openai/internal/store"
)

// ErrNoRefreshToken means the account must be logged in again.
var ErrNoRefreshToken = errors.New("no refresh_token stored; run login again")

// Refresh renews an account's tokens and returns an updated copy. The caller
// persists it with Store.Update.
func Refresh(ctx context.Context, a *store.Account) (*store.Account, error) {
	return RefreshWithProxy(ctx, a, "")
}

func RefreshWithProxy(ctx context.Context, a *store.Account, proxyURL string) (*store.Account, error) {
	if a == nil {
		return nil, errors.New("account is nil")
	}
	if strings.TrimSpace(a.RefreshToken) == "" {
		return nil, ErrNoRefreshToken
	}
	out := *a
	provider := normalizedProvider(out.Provider)

	var (
		raw map[string]any
		err error
	)
	switch {
	case isEnterpriseDiscovery(provider):
		if out.TokenEndpoint == "" {
			return nil, errors.New("account has no token_endpoint; run login again")
		}
		form := url.Values{
			"grant_type":    {"refresh_token"},
			"refresh_token": {out.RefreshToken},
			"client_id":     {out.ClientID},
		}
		if out.ClientSecret != "" {
			form.Set("client_secret", out.ClientSecret)
		}
		raw, err = postFormWithProxy(ctx, proxyURL, out.TokenEndpoint, form)
	default:
		endpoint := out.TokenEndpoint
		if endpoint == "" {
			region := out.IDCRegion
			if region == "" {
				region = out.Region
			}
			if region == "" {
				region = "us-east-1"
			}
			endpoint = "https://oidc." + region + ".amazonaws.com/token"
		}
		raw, err = postJSONWithProxy(ctx, proxyURL, endpoint, map[string]any{
			"clientId":     out.ClientID,
			"clientSecret": out.ClientSecret,
			"grantType":    "refresh_token",
			"refreshToken": out.RefreshToken,
		}, nil)
	}
	if err != nil {
		return nil, err
	}
	t := tokensFromMap(raw)
	if t.AccessToken == "" {
		return nil, errors.New("refresh returned no access_token")
	}
	if t.RefreshToken == "" {
		t.RefreshToken = out.RefreshToken
	}

	info := UserInfo{
		Email:        out.Email,
		DisplayName:  out.DisplayName,
		UserARN:      out.ActorARN,
		AWSAccountID: out.AWSAccountID,
		AccountName:  out.AccountName,
	}
	if strings.TrimSpace(out.TenantURL) != "" {
		d := discovery{TenantURL: out.TenantURL, Region: out.Region}
		profile_ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if fetched, infoErr := fetchUserInfoWithProxy(profile_ctx, proxyURL, provider, out.BuildStage, d, out.TenantURL, t.AccessToken); infoErr == nil {
			info = fetched
		}
	}
	if err := applySession(&out, t, info); err != nil {
		return nil, err
	}
	return &out, nil
}
