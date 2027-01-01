package transloadit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/ioutil"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var errRateLimit = RequestError{Code: "RATE_LIMIT_REACHED", Message: "slow down"}

func writeRateLimit(w http.ResponseWriter, status int, retryIn string) {
	w.WriteHeader(status)
	fmt.Fprintf(w, `{"error":"RATE_LIMIT_REACHED","message":"slow down","info":{"retryIn":%s}}`, retryIn)
}

// seekableUpload fails when it is used after Close. Closing it twice panics.
type seekableUpload struct {
	*testUpload
	seeker io.Seeker
}

func newSeekableUpload(file io.ReadSeeker) *seekableUpload {
	return &seekableUpload{testUpload: newTestUpload(file), seeker: file}
}

func (u *seekableUpload) isClosed() bool {
	select {
	case <-u.closed:
		return true
	default:
		return false
	}
}

func (u *seekableUpload) Read(p []byte) (int, error) {
	if u.isClosed() {
		return 0, errors.New("read after close")
	}
	return u.testUpload.Read(p)
}

func (u *seekableUpload) Seek(offset int64, whence int) (int64, error) {
	if u.isClosed() {
		return 0, errors.New("seek after close")
	}
	return u.seeker.Seek(offset, whence)
}

// endlessFile has unlimited content. The race detector reports when it is
// rewound during a read.
type endlessFile struct{ position int64 }

func (f *endlessFile) Read(p []byte) (int, error) {
	f.position += int64(len(p))
	return len(p), nil
}

func (f *endlessFile) Seek(offset int64, whence int) (int64, error) {
	if whence == io.SeekStart {
		f.position = offset
	}
	return f.position, nil
}

type seekFunc struct {
	io.Reader
	seek func(offset int64, whence int) (int64, error)
}

func (f seekFunc) Seek(offset int64, whence int) (int64, error) { return f.seek(offset, whence) }

func expectClosed(t *testing.T, files ...*testUpload) {
	t.Helper()
	for i, file := range files {
		select {
		case <-file.closed:
		case <-time.After(5 * time.Second):
			t.Errorf("file %d was not closed", i)
		}
	}
}

func newRateLimitClient(t *testing.T, retries int, handler http.HandlerFunc) Client {
	t.Helper()
	client := newUploadServer(t, false, handler)
	client.config.RateLimitRetries = retries
	return client
}

func TestRateLimitConfig(t *testing.T) {
	if DefaultConfig.RateLimitRetries != 3 {
		t.Errorf("expected 3 retries by default, got %d", DefaultConfig.RateLimitRetries)
	}
}

func TestStartAssemblyRateLimitRetry(t *testing.T) {
	t.Parallel()
	first, second := newSeekableUpload(strings.NewReader("skipped-first")), newSeekableUpload(strings.NewReader("second"))
	first.Seek(8, io.SeekStart)

	var requests int
	var lastExpires, lastSignature string
	var lastNonce json.Number
	client := newRateLimitClient(t, 2, func(w http.ResponseWriter, r *http.Request) {
		requests++
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Error(err)
			return
		}
		for field, want := range map[string]string{"first": "first", "second": "second"} {
			file, _, err := r.FormFile(field)
			if err != nil {
				t.Error(err)
				return
			}
			if got, _ := ioutil.ReadAll(file); string(got) != want {
				t.Errorf("request %d: got content %q, want %q", requests, got, want)
			}
		}
		var params struct {
			Auth  authParams
			Nonce json.Number
		}
		if err := json.Unmarshal([]byte(r.FormValue("params")), &params); err != nil {
			t.Error(err)
		}
		signature := r.FormValue("signature")
		if params.Auth.Expires == lastExpires || params.Nonce == lastNonce || signature == lastSignature {
			t.Errorf("request %d reuses the expiry, nonce or signature", requests)
		}
		lastExpires, lastNonce, lastSignature = params.Auth.Expires, params.Nonce, signature

		switch requests {
		case 1:
			writeRateLimit(w, 429, "0.5")
		case 2:
			writeRateLimit(w, 413, "0.5")
		default:
			io.WriteString(w, `{"ok":"ASSEMBLY_EXECUTING","assembly_id":"id"}`)
		}
	})
	assembly := NewAssembly()
	assembly.AddReader("first", "first.bin", first)
	assembly.AddReader("second", "second.bin", second)

	start := time.Now()
	info, err := client.StartAssembly(context.Background(), assembly)
	if err != nil {
		t.Fatal(err)
	}
	if info.AssemblyID != "id" || requests != 3 {
		t.Errorf("got assembly %q after %d requests", info.AssemblyID, requests)
	}
	if waited := time.Since(start); waited < 2*time.Second {
		t.Errorf("only waited %s", waited)
	}
	if !first.isClosed() || !second.isClosed() {
		t.Error("files should be closed when StartAssembly returns")
	}
}

func TestStartAssemblyReplayRateLimitRetry(t *testing.T) {
	t.Parallel()
	var expires []string
	client := newRateLimitClient(t, 1, func(w http.ResponseWriter, r *http.Request) {
		var params struct{ Auth authParams }
		if err := json.Unmarshal([]byte(r.FormValue("params")), &params); err != nil {
			t.Error(err)
		}
		expires = append(expires, params.Auth.Expires)
		if len(expires) == 1 {
			writeRateLimit(w, 429, "0.5")
			return
		}
		io.WriteString(w, `{"ok":"ASSEMBLY_REPLAYING","assembly_id":"id"}`)
	})
	replay := NewAssemblyReplay(client.config.Endpoint + "/assemblies/" + strings.Repeat("a", 32))
	info, err := client.StartAssemblyReplay(context.Background(), replay)
	if err != nil {
		t.Fatal(err)
	}
	if info.Ok != "ASSEMBLY_REPLAYING" || len(expires) != 2 || expires[0] == expires[1] {
		t.Errorf("got %q with expiries %q", info.Ok, expires)
	}
}

func TestRateLimitRetriesUsedUp(t *testing.T) {
	t.Parallel()
	var requests int32
	client := newRateLimitClient(t, 1, func(w http.ResponseWriter, r *http.Request) {
		io.Copy(ioutil.Discard, r.Body)
		atomic.AddInt32(&requests, 1)
		writeRateLimit(w, 429, "0")
	})
	file := newSeekableUpload(strings.NewReader("content"))
	assembly := NewAssembly()
	assembly.AddReader("file", "file.bin", file)
	info, err := client.StartAssembly(context.Background(), assembly)
	if info != nil || err != errRateLimit {
		t.Errorf("expected only the API error, got: %v, %v", info, err)
	}
	if got := atomic.LoadInt32(&requests); got != 2 {
		t.Errorf("got %d requests, want 2", got)
	}
	expectClosed(t, file.testUpload)

	replay := NewAssemblyReplay(client.config.Endpoint + "/assemblies/" + strings.Repeat("a", 32))
	if _, err := client.StartAssemblyReplay(context.Background(), replay); err != errRateLimit {
		t.Errorf("expected the API error, got: %v", err)
	}
	if got := atomic.LoadInt32(&requests); got != 4 {
		t.Errorf("got %d requests, want 4", got)
	}
}

func TestRateLimitNoRetry(t *testing.T) {
	t.Parallel()
	limit := `{"error":"RATE_LIMIT_REACHED","message":"slow down","info":{"retryIn":0}}`
	seekable := func() io.ReadSeeker { return strings.NewReader("content") }
	for name, tt := range map[string]struct {
		retries int
		body    string
		file    io.Reader
		code    string
	}{
		"turned off":       {0, limit, seekable(), "RATE_LIMIT_REACHED"},
		"negative retries": {-1, limit, seekable(), "RATE_LIMIT_REACHED"},
		"other error":      {3, `{"error":"MAX_SIZE_EXCEEDED","info":{"retryIn":0}}`, seekable(), "MAX_SIZE_EXCEEDED"},
		"status rate limit": {3, `{"error":"ASSEMBLY_STATUS_FETCHING_RATE_LIMIT_REACHED","info":{"retryIn":0}}`, seekable(),
			"ASSEMBLY_STATUS_FETCHING_RATE_LIMIT_REACHED"},
		"not JSON":     {3, `RATE_LIMIT_REACHED`, seekable(), ""},
		"not seekable": {3, limit, ioutil.NopCloser(strings.NewReader("content")), "RATE_LIMIT_REACHED"},
		"position unknown": {3, limit, seekFunc{strings.NewReader("content"), func(int64, int) (int64, error) {
			return 0, errors.New("cannot seek")
		}}, "RATE_LIMIT_REACHED"},
	} {
		tt := tt
		t.Run(name, func(t *testing.T) {
			var requests int32
			client := newRateLimitClient(t, tt.retries, func(w http.ResponseWriter, r *http.Request) {
				io.Copy(ioutil.Discard, r.Body)
				atomic.AddInt32(&requests, 1)
				w.WriteHeader(429)
				io.WriteString(w, tt.body)
			})
			assembly := NewAssembly()
			// This file can always be sent again.
			good := newSeekableUpload(strings.NewReader("good"))
			assembly.AddReader("good", "good.bin", good)
			plain := newTestUpload(tt.file)
			if file, ok := tt.file.(io.ReadSeeker); ok {
				assembly.AddReader("file", "file.bin", &seekableUpload{testUpload: plain, seeker: file})
			} else {
				assembly.AddReader("file", "file.bin", plain)
			}
			_, err := client.StartAssembly(context.Background(), assembly)
			reqErr, ok := err.(RequestError)
			if err == nil || ok != (tt.code != "") || reqErr.Code != tt.code {
				t.Errorf("unexpected error: %v", err)
			}
			if got := atomic.LoadInt32(&requests); got != 1 {
				t.Errorf("got %d requests, want 1", got)
			}
			expectClosed(t, good.testUpload, plain)
		})
	}
}

// Rewinding fails or ends up at another position. The error must not be delayed.
func TestStartAssemblyRateLimitRewindFails(t *testing.T) {
	t.Parallel()
	for name, seek := range map[string]func(int64, int) (int64, error){
		"error": func(_ int64, whence int) (int64, error) {
			if whence == io.SeekStart {
				return 0, errors.New("cannot seek")
			}
			return 0, nil
		},
		"wrong position": func(offset int64, whence int) (int64, error) {
			if whence == io.SeekStart {
				return offset + 1, nil
			}
			return 0, nil
		},
	} {
		seek := seek
		t.Run(name, func(t *testing.T) {
			client := newRateLimitClient(t, 3, func(w http.ResponseWriter, r *http.Request) {
				io.Copy(ioutil.Discard, r.Body)
				writeRateLimit(w, 429, "3000")
			})
			file := newSeekableUpload(seekFunc{strings.NewReader("content"), seek})
			assembly := NewAssembly()
			assembly.AddReader("file", "file.bin", file)
			// Ends a wrong wait. A deadline would hide it, because the error is
			// then returned before rewinding.
			ctx, cancel := context.WithCancel(context.Background())
			defer time.AfterFunc(10*time.Second, cancel).Stop()
			defer cancel()
			if _, err := client.StartAssembly(ctx, assembly); err != errRateLimit {
				t.Errorf("expected the API error, got: %v", err)
			}
			expectClosed(t, file.testUpload)
		})
	}
}

func TestRateLimitContext(t *testing.T) {
	t.Parallel()
	client := newRateLimitClient(t, 3, func(w http.ResponseWriter, r *http.Request) {
		io.Copy(ioutil.Discard, r.Body)
		writeRateLimit(w, 429, "3000")
	})
	start := func(ctx context.Context) error {
		file := newSeekableUpload(strings.NewReader("content"))
		assembly := NewAssembly()
		assembly.AddReader("file", "file.bin", file)
		_, err := client.StartAssembly(ctx, assembly)
		expectClosed(t, file.testUpload)
		return err
	}
	replay := func(ctx context.Context) error {
		_, err := client.StartAssemblyReplay(ctx, NewAssemblyReplay(client.config.Endpoint+"/assemblies/"+strings.Repeat("a", 32)))
		return err
	}
	for name, call := range map[string]func(context.Context) error{"create": start, "replay": replay} {
		// The wait ends when the context is canceled.
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(300*time.Millisecond, cancel)
		if err := call(ctx); !errors.Is(err, context.Canceled) {
			t.Errorf("%s: expected context cancellation, got: %v", name, err)
		}

		// There is no wait when the deadline would pass before its end.
		ctx, cancel = context.WithTimeout(context.Background(), time.Minute)
		began := time.Now()
		if err := call(ctx); err != errRateLimit {
			t.Errorf("%s: expected the API error, got: %v", name, err)
		}
		if waited := time.Since(began); waited > 10*time.Second {
			t.Errorf("%s: waited %s", name, waited)
		}
		cancel()
	}
}

// The API can answer while a file is still being read. The next attempt must
// not start before this read ends. With HTTP/2, the server can do this without
// closing the connection.
func TestStartAssemblyRateLimitEarlyResponse(t *testing.T) {
	t.Parallel()
	var requests int32
	client := newUploadServer(t, true, func(w http.ResponseWriter, r *http.Request) {
		io.CopyN(ioutil.Discard, r.Body, 1<<16)
		atomic.AddInt32(&requests, 1)
		writeRateLimit(w, 429, "0")
	})
	client.config.RateLimitRetries = 1
	file := newSeekableUpload(&endlessFile{})
	assembly := NewAssembly()
	assembly.AddReader("file", "file.bin", file)
	if _, err := client.StartAssembly(context.Background(), assembly); err != errRateLimit {
		t.Errorf("expected the API error, got: %v", err)
	}
	if got := atomic.LoadInt32(&requests); got != 2 {
		t.Errorf("got %d requests, want 2", got)
	}
	expectClosed(t, file.testUpload)
}

// A read that does not end must neither block the caller nor be interrupted by
// rewinding or closing the file.
func TestStartAssemblyRateLimitBlockedRead(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	client := newRateLimitClient(t, 1, func(w http.ResponseWriter, r *http.Request) {
		// Unread data would reset the connection.
		var received []byte
		for !strings.HasSuffix(string(received), "content") {
			chunk := make([]byte, 1024)
			n, err := r.Body.Read(chunk)
			if err != nil {
				t.Error(err)
				return
			}
			received = append(received, chunk[:n]...)
		}
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		body := `{"error":"RATE_LIMIT_REACHED","message":"slow down","info":{"retryIn":0}}`
		fmt.Fprintf(conn, "HTTP/1.1 429 Too Many Requests\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(body), body)
	})
	file := newSeekableUpload(seekFunc{
		io.MultiReader(strings.NewReader("content"), readerFunc(func([]byte) (int, error) {
			<-release
			return 0, io.EOF
		})),
		func(offset int64, whence int) (int64, error) {
			if whence == io.SeekStart {
				t.Error("rewound during a read")
			}
			return 0, nil
		},
	})
	assembly := NewAssembly()
	assembly.AddReader("file", "file.bin", file)
	if _, err := client.StartAssembly(context.Background(), assembly); err != errRateLimit {
		t.Errorf("expected the API error, got: %v", err)
	}
	if file.isClosed() {
		t.Error("file was closed during a read")
	}
	close(release)
	expectClosed(t, file.testUpload)
}

func TestStartAssemblyNetworkErrorNoRetry(t *testing.T) {
	t.Parallel()
	var requests int32
	client := newRateLimitClient(t, 3, func(w http.ResponseWriter, r *http.Request) {
		io.Copy(ioutil.Discard, r.Body)
		if atomic.AddInt32(&requests, 1) == 1 {
			writeRateLimit(w, 429, "0")
			return
		}
		panic(http.ErrAbortHandler)
	})
	file := newSeekableUpload(strings.NewReader("content"))
	assembly := NewAssembly()
	assembly.AddReader("file", "file.bin", file)
	_, err := client.StartAssembly(context.Background(), assembly)
	if _, ok := err.(RequestError); ok || err == nil {
		t.Errorf("expected a network error, got: %v", err)
	}
	if got := atomic.LoadInt32(&requests); got != 2 {
		t.Errorf("got %d requests, want 2", got)
	}
	expectClosed(t, file.testUpload)
}

func TestRateLimitDelay(t *testing.T) {
	client := NewClient(Config{AuthKey: "test-key", AuthSecret: "test-secret"})
	for body, seconds := range map[string]float64{
		`{"info":{"retryIn":41}}`:      41,
		`{"info":{"retryIn":0.25}}`:    0.25,
		`{"info":{"retryIn":0}}`:       0,
		`{"info":{"retryIn":3600}}`:    3600,
		`{"info":{"retryIn":3600.1}}`:  60,
		`{"info":{"retryIn":1e999}}`:   60,
		`{"info":{"retryIn":-1}}`:      60,
		`{"info":{"retryIn":null}}`:    60,
		`{"info":{"retryIn":"later"}}`: 60,
		`{"info":"text"}`:              60,
		`{}`:                           60,
	} {
		min := time.Duration(seconds*1000+500) * time.Millisecond
		for i := 0; i < 100; i++ {
			delay, ok := client.rateLimitDelay(context.Background(), errRateLimit, parseRetryIn([]byte(body)))
			if !ok || delay < min || delay >= min+time.Second {
				t.Fatalf("%s: got a delay of %s, want %s and up to 1s more", body, delay, min)
			}
		}
	}
}
