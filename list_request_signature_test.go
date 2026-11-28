package transloadit

import (
	"context"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRequestSignatures(t *testing.T) {
	t.Parallel()

	const secret = "test-secret"
	ctx := context.Background()
	tests := []struct {
		name     string
		path     string
		response string
		call     func(*Client) error
	}{
		{
			name:     "ListAssemblies",
			path:     "/assemblies",
			response: `{"items":[],"count":0}`,
			call: func(client *Client) error {
				_, err := client.ListAssemblies(ctx, &ListOptions{PageSize: 3})
				return err
			},
		},
		{
			name:     "ListTemplates",
			path:     "/templates",
			response: `{"items":[],"count":0}`,
			call: func(client *Client) error {
				_, err := client.ListTemplates(ctx, &ListOptions{PageSize: 3})
				return err
			},
		},
		{
			name:     "GetTemplate",
			path:     "/templates/test-template",
			response: `{"id":"test-template"}`,
			call: func(client *Client) error {
				_, err := client.GetTemplate(ctx, "test-template")
				return err
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			seen := make(chan struct{}, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				select {
				case seen <- struct{}{}:
				default:
					t.Error("made more than one HTTP request")
				}
				if r.Method != http.MethodGet || r.URL.Path != tt.path {
					t.Errorf("got %s %s, want GET %s", r.Method, r.URL.Path, tt.path)
				}

				query := r.URL.Query()
				params := query.Get("params")
				if params == "" {
					t.Error("missing params query parameter")
				}
				mac := hmac.New(sha512.New384, []byte(secret))
				mac.Write([]byte(params))
				want := "sha384:" + hex.EncodeToString(mac.Sum(nil))
				if got := query.Get("signature"); got != want {
					t.Errorf("signature = %q, want %q", got, want)
				}

				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, tt.response)
			}))
			defer server.Close()

			client := NewClient(Config{AuthKey: "test-key", AuthSecret: secret, Endpoint: server.URL})
			if err := tt.call(&client); err != nil {
				t.Fatal(err)
			}
			select {
			case <-seen:
			default:
				t.Fatal("made no HTTP request")
			}
		})
	}
}
