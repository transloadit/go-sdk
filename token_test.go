package transloadit

import (
	"context"
	"errors"
	"io"
	"io/ioutil"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestCreateBearerToken(t *testing.T) {
	const scope = "assemblies:read assemblies:write"
	for _, tt := range []struct {
		name    string
		options BearerTokenOptions
		form    url.Values
	}{
		{"defaults", BearerTokenOptions{}, url.Values{"grant_type": {"client_credentials"}}},
		{"scope", BearerTokenOptions{Scope: scope}, url.Values{"grant_type": {"client_credentials"}, "scope": {scope}}},
		{"audience", BearerTokenOptions{Scope: scope, Audience: "api2"}, url.Values{"grant_type": {"client_credentials"}, "scope": {scope}, "aud": {"api2"}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.RequestURI != "/token" {
					t.Error("expected POST /token without query parameters")
				}
				if key, secret, ok := r.BasicAuth(); !ok || key != "test-key" || secret != "test-secret" {
					t.Error("missing or incorrect Basic authentication")
				}
				if r.Header.Get("Transloadit-Client") != "go-sdk:"+Version || r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
					t.Error("incorrect request headers")
				}
				if err := r.ParseForm(); err != nil || !reflect.DeepEqual(r.PostForm, tt.form) {
					t.Error("unexpected token form")
				}
				io.WriteString(w, `{"access_token":"test-token","token_type":"Bearer","expires_in":21600,"scope":"assemblies:read assemblies:write"}`)
			}))
			defer server.Close()

			client := NewClient(Config{Endpoint: server.URL + "/", AuthKey: "test-key", AuthSecret: "test-secret"})
			token, err := client.CreateBearerToken(context.Background(), tt.options)
			if err != nil {
				t.Fatal(err)
			}
			if token != (BearerToken{AccessToken: "test-token", TokenType: "Bearer", ExpiresIn: 21600, Scope: scope}) {
				t.Error("incorrect token response")
			}
		})
	}
}

// Only use in serial tests since stdout is shared by the process.
func expectNoStdout(t *testing.T) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	saved := os.Stdout
	os.Stdout = w
	t.Cleanup(func() {
		os.Stdout = saved
		w.Close()
		defer r.Close()
		if output, err := ioutil.ReadAll(r); err != nil || len(output) != 0 {
			t.Error("expected no token response on stdout")
		}
	})
}

func TestCreateBearerTokenErrors(t *testing.T) {
	for _, tt := range []struct {
		name   string
		status int
		body   string
		code   string
	}{
		{"credentials", 401, `{"error":"TOKEN_INVALID_CREDENTIALS","message":"Invalid client credentials."}`, "TOKEN_INVALID_CREDENTIALS"},
		{"audience", 403, `{"error":"TOKEN_INVALID_AUDIENCE","message":"Invalid audience."}`, "TOKEN_INVALID_AUDIENCE"},
		{"echoed secret", 401, `{"error":"TOKEN_INVALID_CREDENTIALS","message":"Rejected test-secret"}`, "TOKEN_INVALID_CREDENTIALS"},
		{"malformed", 200, `{"access_token":"test-token",`, ""},
		{"type", 200, `{"access_token":"test-token","token_type":"Other","expires_in":1,"scope":"read"}`, ""},
		{"lifetime", 200, `{"access_token":"test-token","token_type":"Bearer","expires_in":0,"scope":"read"}`, ""},
		{"missing scope", 200, `{"access_token":"test-token","token_type":"Bearer","expires_in":1}`, ""},
		{"missing token", 200, `{"token_type":"Bearer","expires_in":1,"scope":"read"}`, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
				io.WriteString(w, tt.body)
			}))
			defer server.Close()
			client := NewClient(Config{Endpoint: server.URL, AuthKey: "test-key", AuthSecret: "test-secret"})
			expectNoStdout(t)
			token, err := client.CreateBearerToken(context.Background(), BearerTokenOptions{Audience: "other"})
			if err == nil || token != (BearerToken{}) {
				t.Fatal("expected an error and no token")
			}
			if strings.Contains(err.Error(), "test-token") || strings.Contains(err.Error(), "test-secret") {
				t.Error("token error contained sensitive data")
			}
			var apiErr RequestError
			if tt.code != "" && (!errors.As(err, &apiErr) || apiErr.Code != tt.code || apiErr.Message == "") {
				t.Errorf("expected RequestError with code %s and a message", tt.code)
			}
		})
	}
}

func TestCreateBearerTokenCanceled(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("canceled token request reached the server")
	}))
	defer server.Close()
	client := NewClient(Config{Endpoint: server.URL, AuthKey: "test-key", AuthSecret: "test-secret"})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := client.CreateBearerToken(ctx, BearerTokenOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatal("expected context cancellation")
	}
}
