package transloadit

import (
	"context"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestRequestSignatures(t *testing.T) {
	t.Parallel()

	const key, secret = "test-key", "test-secret"
	ctx := context.Background()
	tests := []struct {
		name     string
		path     string
		response string
		pageSize int
		call     func(*Client, *ListOptions) error
	}{
		{
			name:     "ListAssemblies",
			path:     "/assemblies",
			response: `{"items":[],"count":0}`,
			pageSize: 3,
			call: func(client *Client, options *ListOptions) error {
				_, err := client.ListAssemblies(ctx, options)
				return err
			},
		},
		{
			name:     "ListTemplates",
			path:     "/templates",
			response: `{"items":[],"count":0}`,
			pageSize: 3,
			call: func(client *Client, options *ListOptions) error {
				_, err := client.ListTemplates(ctx, options)
				return err
			},
		},
		{
			name:     "ListTemplateCredential",
			path:     "/template_credentials",
			response: `{"credentials":[]}`,
			pageSize: 3,
			call: func(client *Client, options *ListOptions) error {
				_, err := client.ListTemplateCredential(ctx, options)
				return err
			},
		},
		{
			name:     "GetTemplate",
			path:     "/templates/test-template",
			response: `{"id":"test-template"}`,
			call: func(client *Client, _ *ListOptions) error {
				_, err := client.GetTemplate(ctx, "test-template")
				return err
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requests := make(chan url.Values, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != tt.path {
					t.Errorf("got %s %s, want GET %s", r.Method, r.URL.Path, tt.path)
				}
				select {
				case requests <- r.URL.Query():
				default:
					t.Error("made an unexpected HTTP request")
				}

				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, tt.response)
			}))
			defer server.Close()

			client := NewClient(Config{AuthKey: key, AuthSecret: secret, Endpoint: server.URL})
			options := &ListOptions{PageSize: tt.pageSize}
			var previousNonce string
			for i := 0; i < 2; i++ {
				if err := tt.call(&client, options); err != nil {
					t.Fatal(err)
				}
				var query url.Values
				select {
				case query = <-requests:
				default:
					t.Fatal("made no HTTP request")
				}
				params := query.Get("params")
				mac := hmac.New(sha512.New384, []byte(secret))
				mac.Write([]byte(params))
				want := "sha384:" + hex.EncodeToString(mac.Sum(nil))
				if got := query.Get("signature"); got != want {
					t.Errorf("signature = %q, want %q", got, want)
				}

				var signed struct {
					Auth struct {
						Key     string `json:"key"`
						Expires string `json:"expires"`
					} `json:"auth"`
					Nonce    json.RawMessage `json:"nonce"`
					PageSize int             `json:"pagesize"`
				}
				if err := json.Unmarshal([]byte(params), &signed); err != nil {
					t.Fatalf("invalid params JSON: %v", err)
				}
				if signed.Auth.Key != key || signed.Auth.Expires == "" {
					t.Error("signed params must include the auth key and expiry")
				}
				if signed.PageSize != tt.pageSize {
					t.Errorf("signed pagesize = %d, want %d", signed.PageSize, tt.pageSize)
				}
				nonce := string(signed.Nonce)
				if nonce == "" || nonce == "null" || nonce == `""` {
					t.Fatal("signed params must include a nonce")
				}
				if nonce == previousNonce {
					t.Error("repeated call reused the previous nonce")
				}
				previousNonce = nonce
			}
		})
	}
}
