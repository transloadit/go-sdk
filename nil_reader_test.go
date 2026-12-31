package transloadit

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

func TestStartAssemblyNilReader(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		reader   io.ReadCloser
		requests bool
	}{
		"nil reader": {nil, false},
		// The os package reports this one itself.
		"nil file": {(*os.File)(nil), true},
	} {
		name, tt := name, tt
		for _, retries := range []int{0, 3} {
			client := newRateLimitClient(t, retries, func(w http.ResponseWriter, r *http.Request) {
				if !tt.requests {
					t.Errorf("%s: unexpected request", name)
				}
				r.ParseMultipartForm(1 << 20)
			})
			good := newTestUpload(strings.NewReader("content"))
			assembly := NewAssembly()
			assembly.AddReader("bad", "bad.bin", tt.reader)
			assembly.AddReader("good", "good.bin", good)
			if info, err := client.StartAssembly(context.Background(), assembly); err == nil || info != nil {
				t.Errorf("%s with %d retries: got status %v and error %v", name, retries, info, err)
			}
			expectClosed(t, good)
		}
	}
}
