package transloadit

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientName(t *testing.T) {
	t.Parallel()

	sdk := "go-sdk:" + Version
	for name, want := range map[string]string{
		"":                  sdk,
		" ":                 sdk,
		"my-tool:1.2.3":     "my-tool:1.2.3, " + sdk,
		" my-tool:1.2.3 \n": "my-tool:1.2.3, " + sdk,
	} {
		var headers []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			headers = append(headers, r.Header.Get("Transloadit-Client"))
			_, _ = w.Write([]byte(`{"ok":"TEMPLATE_FOUND","items":[],"count":0}`))
		}))

		client := NewClient(Config{
			AuthKey:    "key",
			AuthSecret: "secret",
			Endpoint:   server.URL,
			ClientName: name,
		})
		if _, err := client.GetTemplate(context.Background(), "id"); err != nil {
			t.Error(err)
		}
		if _, err := client.ListTemplates(context.Background(), nil); err != nil {
			t.Error(err)
		}
		server.Close()

		if len(headers) != 2 || headers[0] != want || headers[1] != want {
			t.Errorf("ClientName %q: got headers %q, want %q twice", name, headers, want)
		}
	}
}
