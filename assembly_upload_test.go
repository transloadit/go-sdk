package transloadit

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/ioutil"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"
)

// testUpload is a file whose content comes from Reader. closed is closed once
// the SDK closes the file.
type testUpload struct {
	io.Reader
	closed chan struct{}
}

func newTestUpload(reader io.Reader) *testUpload {
	return &testUpload{Reader: reader, closed: make(chan struct{})}
}

func (u *testUpload) Close() error {
	close(u.closed)
	return nil
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

func newUploadServer(t *testing.T, http2 bool, handler http.HandlerFunc) Client {
	t.Helper()
	server := httptest.NewUnstartedServer(handler)
	server.EnableHTTP2 = http2
	if http2 {
		server.StartTLS()
	} else {
		server.Start()
	}
	t.Cleanup(server.Close)
	client := NewClient(Config{Endpoint: server.URL, AuthKey: "test-key", AuthSecret: "test-secret"})
	client.httpClient = server.Client()
	return client
}

// expectUploadsEnded checks that all files get closed and that the goroutine
// which writes the request body ends.
func expectUploadsEnded(t *testing.T, uploads ...*testUpload) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for i, upload := range uploads {
		select {
		case <-upload.closed:
		case <-time.After(time.Until(deadline)):
			t.Errorf("file %d was not closed", i)
		}
	}
	stacks := make([]byte, 1<<20)
	for strings.Contains(string(stacks[:runtime.Stack(stacks, true)]), ").makeRequest") {
		if time.Now().After(deadline) {
			t.Fatal("goroutine writing the request body is still running")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestStartAssemblyUpload(t *testing.T) {
	for name, http2 := range map[string]bool{"HTTP/1.1": false, "HTTP/2": true} {
		for _, size := range []int{10, 1 << 20} {
			t.Run(name, func(t *testing.T) {
				content := bytes.Repeat([]byte("x"), size)
				client := newUploadServer(t, http2, func(w http.ResponseWriter, r *http.Request) {
					if err := r.ParseMultipartForm(1 << 22); err != nil {
						t.Error(err)
						return
					}
					for _, field := range []string{"first", "second"} {
						file, _, err := r.FormFile(field)
						if err != nil {
							t.Error(err)
							return
						}
						if got, err := ioutil.ReadAll(file); err != nil || !bytes.Equal(got, content) {
							t.Errorf("%s: incorrect content, error: %v", field, err)
						}
					}
					io.WriteString(w, `{"ok":"ASSEMBLY_EXECUTING","assembly_id":"id"}`)
				})
				first, second := newTestUpload(bytes.NewReader(content)), newTestUpload(bytes.NewReader(content))
				assembly := NewAssembly()
				assembly.AddReader("first", "first.bin", first)
				assembly.AddReader("second", "second.bin", second)
				if _, err := client.StartAssembly(context.Background(), assembly); err != nil {
					t.Fatal(err)
				}
				expectUploadsEnded(t, first, second)
			})
		}
	}
}

func TestStartAssemblyReadError(t *testing.T) {
	errRead := errors.New("disk failure")
	for name, http2 := range map[string]bool{"HTTP/1.1": false, "HTTP/2": true} {
		// The small file fits in the buffers of the HTTP client, the large does not.
		for _, size := range []int{0, 10, 1 << 20} {
			t.Run(name, func(t *testing.T) {
				expectNoStdout(t)
				requests := make(chan string, 1)
				client := newUploadServer(t, http2, func(w http.ResponseWriter, r *http.Request) {
					body, err := ioutil.ReadAll(r.Body)
					boundary := strings.TrimPrefix(r.Header.Get("Content-Type"), "multipart/form-data; boundary=")
					switch {
					case err == nil:
						requests <- "the request body ended normally"
					case bytes.Contains(body, []byte("--"+boundary+"--")):
						requests <- "the request body has a closing boundary"
					default:
						requests <- ""
					}
					io.WriteString(w, `{"ok":"ASSEMBLY_EXECUTING","assembly_id":"id"}`)
				})
				failing := newTestUpload(io.MultiReader(
					bytes.NewReader(make([]byte, size)),
					readerFunc(func([]byte) (int, error) { return 0, errRead }),
				))
				next := newTestUpload(strings.NewReader("next"))
				assembly := NewAssembly()
				assembly.AddReader("failing", "failing.bin", failing)
				assembly.AddReader("next", "next.bin", next)

				info, err := client.StartAssembly(context.Background(), assembly)
				if !errors.Is(err, errRead) {
					t.Errorf("expected an error wrapping the read error, got: %v", err)
				}
				if info != nil {
					t.Error("expected no assembly info")
				}
				expectUploadsEnded(t, failing, next)
				select {
				case problem := <-requests:
					if problem != "" {
						t.Error(problem)
					}
				case <-time.After(100 * time.Millisecond):
					// The request may be aborted before it reaches the handler.
				}
			})
		}
	}
}

// A response can arrive while a file is still being read. The rest of the file
// is then never sent.
func TestStartAssemblyEarlyResponse(t *testing.T) {
	expectNoStdout(t)
	client := newUploadServer(t, false, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"ok":"ASSEMBLY_EXECUTING","assembly_id":"early"}`)
	})
	endless := newTestUpload(readerFunc(func(p []byte) (int, error) { return len(p), nil }))
	assembly := NewAssembly()
	assembly.AddReader("endless", "endless.bin", endless)

	if _, err := client.StartAssembly(context.Background(), assembly); err == nil {
		t.Error("expected an error for the incomplete upload")
	}
	expectUploadsEnded(t, endless)
}

func TestStartAssemblyCanceled(t *testing.T) {
	for name, http2 := range map[string]bool{"HTTP/1.1": false, "HTTP/2": true} {
		t.Run(name, func(t *testing.T) {
			expectNoStdout(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			client := newUploadServer(t, http2, func(w http.ResponseWriter, r *http.Request) {
				io.CopyN(ioutil.Discard, r.Body, 1<<20)
				cancel()
				io.Copy(ioutil.Discard, r.Body)
			})
			endless := newTestUpload(readerFunc(func(p []byte) (int, error) { return len(p), nil }))
			assembly := NewAssembly()
			assembly.AddReader("endless", "endless.bin", endless)

			if _, err := client.StartAssembly(ctx, assembly); !errors.Is(err, context.Canceled) {
				t.Errorf("expected context cancellation, got: %v", err)
			}
			expectUploadsEnded(t, endless)
		})
	}
}

func TestStartAssemblyInvalidEndpoint(t *testing.T) {
	expectNoStdout(t)
	client := NewClient(Config{Endpoint: "http://invalid host", AuthKey: "test-key", AuthSecret: "test-secret"})
	file := newTestUpload(strings.NewReader("content"))
	assembly := NewAssembly()
	assembly.AddReader("file", "file.bin", file)
	if _, err := client.StartAssembly(context.Background(), assembly); err == nil {
		t.Error("expected an error")
	}
	expectUploadsEnded(t, file)
}

func TestStartAssemblyInvalidField(t *testing.T) {
	client := NewClient(Config{AuthKey: "test-key", AuthSecret: "test-secret"})
	file := newTestUpload(strings.NewReader("content"))
	assembly := NewAssembly()
	assembly.Fields = map[string]interface{}{"invalid": func() {}}
	assembly.AddReader("file", "file.bin", file)
	if _, err := client.StartAssembly(context.Background(), assembly); err == nil {
		t.Error("expected an error")
	}
	expectUploadsEnded(t, file)
}

// The server answers and disconnects while the last file is still being read.
func TestStartAssemblyResponseBeforeEnd(t *testing.T) {
	client := newUploadServer(t, false, func(w http.ResponseWriter, r *http.Request) {
		// Unlike a normal response, this does not wait for a small body.
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		body := `{"ok":"ASSEMBLY_EXECUTING","assembly_id":"id"}`
		fmt.Fprintf(conn, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(body), body)
	})
	release := make(chan struct{})
	time.AfterFunc(200*time.Millisecond, func() { close(release) })
	slow := newTestUpload(io.MultiReader(strings.NewReader("content"), readerFunc(func([]byte) (int, error) {
		<-release
		return 0, io.EOF
	})))
	assembly := NewAssembly()
	assembly.AddReader("slow", "slow.bin", slow)
	if _, err := client.StartAssembly(context.Background(), assembly); err == nil {
		t.Error("expected an error for the incomplete upload")
	}
	expectUploadsEnded(t, slow)
}
