package transloadit

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

// BearerTokenOptions selects the scope and audience of a client credentials grant.
// An empty Scope inherits the Auth Key's scopes. An empty Audience uses the
// deployment's default audience.
type BearerTokenOptions struct {
	Scope    string // Space- or comma-separated scopes.
	Audience string
}

// BearerToken contains a newly issued access token. Keep AccessToken secret.
type BearerToken struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int    `json:"expires_in"` // Lifetime in seconds.
	Scope       string `json:"scope"`
}

// CreateBearerToken exchanges the client's Auth Key and Secret for a bearer
// token. It neither caches the token nor changes how the client signs requests.
// API errors are returned as RequestError values.
func (client *Client) CreateBearerToken(ctx context.Context, options BearerTokenOptions) (BearerToken, error) {
	form := url.Values{"grant_type": {"client_credentials"}}
	if options.Scope != "" {
		form.Set("scope", options.Scope)
	}
	if options.Audience != "" {
		form.Set("aud", options.Audience)
	}

	endpoint := strings.TrimRight(client.config.Endpoint, "/") + "/token"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return BearerToken{}, hideURL(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(client.config.AuthKey, client.config.AuthSecret)

	var token BearerToken
	if err := client.doRequest(req, &token); err != nil {
		if apiErr, ok := err.(RequestError); ok {
			// A token endpoint might echo the submitted credentials.
			basic := strings.TrimPrefix(req.Header.Get("Authorization"), "Basic ")
			redact := strings.NewReplacer(basic, "[redacted]", client.config.AuthSecret, "[redacted]")
			apiErr.Code = redact.Replace(apiErr.Code)
			apiErr.Message = redact.Replace(apiErr.Message)
			return BearerToken{}, apiErr
		}
		if ctx.Err() != nil {
			return BearerToken{}, ctx.Err()
		}
		return BearerToken{}, err
	}
	if token.TokenType != "Bearer" || token.AccessToken == "" || token.ExpiresIn <= 0 || token.Scope == "" {
		return BearerToken{}, errors.New("transloadit: invalid bearer token response")
	}
	return token, nil
}
