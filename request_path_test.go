package transloadit

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Escape IDs in request paths
func TestEscapeIDsInRequestPaths(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	methods := []struct {
		name   string
		method string
		prefix string
		suffix string
		call   func(*Client, string) error
	}{
		{"GetTemplate", "GET", "/templates/", "", func(client *Client, id string) error {
			_, err := client.GetTemplate(ctx, id)
			return err
		}},
		{"UpdateTemplate", "PUT", "/templates/", "", func(client *Client, id string) error {
			return client.UpdateTemplate(ctx, id, Template{})
		}},
		{"SetTemplateRequireSignatureAuth", "PUT", "/templates/", "", func(client *Client, id string) error {
			return client.SetTemplateRequireSignatureAuth(ctx, id, false)
		}},
		{"DeleteTemplate", "DELETE", "/templates/", "", func(client *Client, id string) error {
			return client.DeleteTemplate(ctx, id)
		}},
		{"GetTemplateCredential", "GET", "/template_credentials/", "", func(client *Client, id string) error {
			_, err := client.GetTemplateCredential(ctx, id)
			return err
		}},
		{"UpdateTemplateCredential", "PUT", "/template_credentials/", "", func(client *Client, id string) error {
			return client.UpdateTemplateCredential(ctx, id, NewTemplateCredential())
		}},
		{"DeleteTemplateCredential", "DELETE", "/template_credentials/", "", func(client *Client, id string) error {
			return client.DeleteTemplateCredential(ctx, id)
		}},
		{"ReplayNotification", "POST", "/assembly_notifications/", "/replay", func(client *Client, id string) error {
			return client.ReplayNotification(ctx, id, "")
		}},
	}
	// An empty segment means that no request may be sent.
	ids := []struct {
		id      string
		segment string
	}{
		{"15a6b3701d3811e78d7bfba4db1b053e", "15a6b3701d3811e78d7bfba4db1b053e"},
		{"my-template_1.0", "my-template_1.0"},
		{"my-template@latest", "my-template@latest"},
		{"azAZ09-._~!$&'()*+,;=:@", "azAZ09-._~!$&'()*+,;=:@"},
		{"a/../b?c=d#e%2f", "a%2F..%2Fb%3Fc=d%23e%252f"},
		{"a b\\c+ü", "a%20b%5Cc+%C3%BC"},
		{"[a]\"<>^`{|}", "%5Ba%5D%22%3C%3E%5E%60%7B%7C%7D"},
		{"a\x00\r\n\t\x7f", "a%00%0D%0A%09%7F"},
		{"...", "..."},
		{"%2e%2e%2e", "%252e%252e%252e"},
		{"%252e", "%25252e"},
		{".", ""},
		{"..", ""},
		{"%2e", ""},
		{"%2E", ""},
		{"%2e%2E", ""},
		{".%2e", ""},
		{"%2E.", ""},
		{"", ""},
		{"Builtin/x", "Builtin%2Fx"},
		{"a/builtin/x", "a%2Fbuiltin%2Fx"},
		{"builtin", "builtin"},
	}
	// Only Template methods keep the slash of the builtin/ prefix.
	builtins := []struct {
		id       string
		template string
		segment  string
	}{
		{"builtin/encode-hls-video", "builtin/encode-hls-video", "builtin%2Fencode-hls-video"},
		{"builtin/encode-hls-video@latest", "builtin/encode-hls-video@latest", "builtin%2Fencode-hls-video@latest"},
		{"builtin/encode-hls-video@0.0.1", "builtin/encode-hls-video@0.0.1", "builtin%2Fencode-hls-video@0.0.1"},
		{"builtin/../bill", "builtin/..%2Fbill", "builtin%2F..%2Fbill"},
		{"builtin/x/../../bill", "builtin/x%2F..%2F..%2Fbill", "builtin%2Fx%2F..%2F..%2Fbill"},
		{"builtin/x@..", "builtin/x@..", "builtin%2Fx@.."},
		{"builtin/x@1/../../bill", "builtin/x@1%2F..%2F..%2Fbill", "builtin%2Fx@1%2F..%2F..%2Fbill"},
		{"builtin//x", "builtin/%2Fx", "builtin%2F%2Fx"},
		{"builtin/builtin/x", "builtin/builtin%2Fx", "builtin%2Fbuiltin%2Fx"},
		{"builtin/x?a=b#c\n", "builtin/x%3Fa=b%23c%0A", "builtin%2Fx%3Fa=b%23c%0A"},
		{"builtin/", "", "builtin%2F"},
		{"builtin/.", "", "builtin%2F."},
		{"builtin/..", "", "builtin%2F.."},
		{"builtin/%2e%2E", "", "builtin%2F%252e%252E"},
	}

	for _, method := range methods {
		method := method
		t.Run(method.name, func(t *testing.T) {
			ids := ids[:len(ids):len(ids)]
			for _, tt := range builtins {
				segment := tt.segment
				if method.prefix == "/templates/" {
					segment = tt.template
				}
				ids = append(ids, struct{ id, segment string }{tt.id, segment})
			}
			for _, tt := range ids {
				var targets []string
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					// RequestURI is the raw request target, before any decoding.
					targets = append(targets, r.Method+" "+strings.SplitN(r.RequestURI, "?", 2)[0])
					_, _ = io.WriteString(w, `{}`)
				}))
				client := NewClient(Config{AuthKey: "test-key", AuthSecret: "test-secret", Endpoint: server.URL})
				err := method.call(&client, tt.id)
				server.Close()

				if tt.segment == "" {
					if err == nil || len(targets) != 0 {
						t.Errorf("ID %q: got error %v and requests %q, want an error and no request", tt.id, err, targets)
					}
					continue
				}
				want := method.method + " " + method.prefix + tt.segment + method.suffix
				if err != nil || len(targets) != 1 || targets[0] != want {
					t.Errorf("ID %q: got error %v and requests %q, want %q", tt.id, err, targets, want)
				}
			}
		})
	}
}
