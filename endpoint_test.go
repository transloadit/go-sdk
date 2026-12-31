package transloadit

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEndpointTrailingSlash(t *testing.T) {
	t.Parallel()
	for _, endpoint := range []string{"", "/", "//", "/base", "/base/"} {
		base := strings.TrimRight(endpoint, "/")
		for _, tt := range allCalls {
			var path string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path = strings.SplitN(r.RequestURI, "?", 2)[0]
				w.WriteHeader(http.StatusBadRequest)
				io.WriteString(w, `{"error":"TEST"}`)
			}))
			client := NewClient(Config{Endpoint: server.URL + endpoint, AuthKey: "test-key", AuthSecret: "test-secret"})
			err := tt.call(context.Background(), &client)
			server.Close()
			if reqErr, ok := err.(RequestError); !ok || reqErr.Code != "TEST" {
				t.Errorf("%s with %q: got error %v", tt.name, endpoint, err)
			}
			if !strings.HasPrefix(path, base+"/") || strings.Contains(path, "//") {
				t.Errorf("%s with %q: got path %q", tt.name, endpoint, path)
			}
		}
	}
}
