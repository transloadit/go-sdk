package transloadit

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestWaitForAssembly(t *testing.T) {
	t.Parallel()

	client := setup(t)

	assembly := NewAssembly()

	assembly.AddStep("convert", map[string]interface{}{
		"robot": "/html/convert",
		"url":   "https://transloadit.com/",
	})

	info, err := client.StartAssembly(ctx, assembly)
	if err != nil {
		t.Fatal(err)
	}

	if info.AssemblyURL == "" {
		t.Fatal("response doesn't contain assembly_url")
	}

	finishedInfo, err := client.WaitForAssembly(ctx, info)
	if err != nil {
		t.Fatal(err)
	}

	// Assembly completed
	if finishedInfo.AssemblyID != info.AssemblyID {
		t.Fatal("unmatching assembly ids")
	}
}

func TestWaitForAssembly_Cancel(t *testing.T) {
	t.Parallel()
	client := setup(t)

	ctx, cancel := context.WithTimeout(ctx, 100*time.Nanosecond)
	defer cancel()

	_, err := client.WaitForAssembly(ctx, &AssemblyInfo{
		AssemblySSLURL: "https://api2.transloadit.com/assemblies/15a6b3701d3811e78d7bfba4db1b053e",
	})

	// Go 1.8 and Go 1.7 have different error messages if a request get canceled.
	// Therefore we test for both cases.
	// Sometimes, a "dial tcp: i/o timeout" error is thrown if the context times
	// out shortly before the dialing is started, see:
	// https://sourcegraph.com/github.com/golang/go@d6a27e8edcd992b36446c5021a3c7560d983e9a6/-/blob/src/net/dial.go#L123-125
	// Therefore we also accept i/o timeouts as errors here.
	if !strings.Contains(err.Error(), "context deadline exceeded") && !strings.Contains(err.Error(), "request canceled") && !strings.Contains(err.Error(), "i/o timeout") {
		t.Fatalf("operation's deadline should be exceeded: %s", err)
	}
}

func TestWaitForAssemblyIncompleteStatus(t *testing.T) {
	t.Parallel()
	for answer, valid := range map[string]bool{
		`null`:                         false,
		`{}`:                           false,
		`{"assembly_id":"id"}`:         false,
		`{"ok":"ASSEMBLY_COMPLETED"}`:  false,
		`{"ok":"","error":""}`:         false,
		`{"error":"ASSEMBLY_CRASHED"}`: true,
		`{"ok":"ASSEMBLY_COMPLETED","assembly_id":"id"}`: true,
		`{"ok":"ASSEMBLY_CANCELED","assembly_id":"id"}`:  true,
	} {
		answer, valid := answer, valid
		t.Run(answer, func(t *testing.T) {
			t.Parallel()
			requests := 0
			client := newUploadServer(t, false, func(w http.ResponseWriter, r *http.Request) {
				// The status can also become incomplete later on.
				if requests++; requests == 1 {
					io.WriteString(w, `{"ok":"ASSEMBLY_EXECUTING","assembly_id":"id"}`)
					return
				}
				io.WriteString(w, answer)
			})
			info, err := client.WaitForAssembly(context.Background(), &AssemblyInfo{AssemblySSLURL: client.config.Endpoint + testAssemblyPath})
			if (err == nil) != valid || (info != nil) != valid || requests != 2 {
				t.Errorf("got status %v and error %v after %d requests", info, err, requests)
			}
		})
	}
}
