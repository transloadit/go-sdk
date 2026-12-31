package transloadit

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/ioutil"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// allCalls lists every method that sends a request.
var allCalls = []struct {
	name string
	call func(ctx context.Context, client *Client) error
}{
	{"StartAssembly", func(ctx context.Context, client *Client) error {
		assembly := NewAssembly()
		assembly.AddReader("file", "file.bin", ioutil.NopCloser(strings.NewReader("content")))
		_, err := client.StartAssembly(ctx, assembly)
		return err
	}},
	{"StartAssemblyReplay", func(ctx context.Context, client *Client) error {
		_, err := client.StartAssemblyReplay(ctx, NewAssemblyReplay(client.config.Endpoint+testAssemblyPath))
		return err
	}},
	{"GetAssembly", func(ctx context.Context, client *Client) error {
		_, err := client.GetAssembly(ctx, client.config.Endpoint+testAssemblyPath)
		return err
	}},
	{"WaitForAssembly", func(ctx context.Context, client *Client) error {
		_, err := client.WaitForAssembly(ctx, &AssemblyInfo{AssemblySSLURL: client.config.Endpoint + testAssemblyPath})
		return err
	}},
	{"CancelAssembly", func(ctx context.Context, client *Client) error {
		_, err := client.CancelAssembly(ctx, client.config.Endpoint+testAssemblyPath)
		return err
	}},
	{"ListAssemblies", func(ctx context.Context, client *Client) error {
		_, err := client.ListAssemblies(ctx, &ListOptions{})
		return err
	}},
	{"ReplayNotification", func(ctx context.Context, client *Client) error {
		return client.ReplayNotification(ctx, "id", "")
	}},
	{"CreateTemplate", func(ctx context.Context, client *Client) error {
		_, err := client.CreateTemplate(ctx, NewTemplate())
		return err
	}},
	{"GetTemplate", func(ctx context.Context, client *Client) error {
		_, err := client.GetTemplate(ctx, "id")
		return err
	}},
	{"UpdateTemplate", func(ctx context.Context, client *Client) error {
		return client.UpdateTemplate(ctx, "id", NewTemplate())
	}},
	{"SetTemplateRequireSignatureAuth", func(ctx context.Context, client *Client) error {
		return client.SetTemplateRequireSignatureAuth(ctx, "id", true)
	}},
	{"DeleteTemplate", func(ctx context.Context, client *Client) error {
		return client.DeleteTemplate(ctx, "id")
	}},
	{"ListTemplates", func(ctx context.Context, client *Client) error {
		_, err := client.ListTemplates(ctx, &ListOptions{})
		return err
	}},
	{"CreateTemplateCredential", func(ctx context.Context, client *Client) error {
		_, err := client.CreateTemplateCredential(ctx, NewTemplateCredential())
		return err
	}},
	{"GetTemplateCredential", func(ctx context.Context, client *Client) error {
		_, err := client.GetTemplateCredential(ctx, "id")
		return err
	}},
	{"UpdateTemplateCredential", func(ctx context.Context, client *Client) error {
		return client.UpdateTemplateCredential(ctx, "id", NewTemplateCredential())
	}},
	{"DeleteTemplateCredential", func(ctx context.Context, client *Client) error {
		return client.DeleteTemplateCredential(ctx, "id")
	}},
	{"ListTemplateCredential", func(ctx context.Context, client *Client) error {
		_, err := client.ListTemplateCredential(ctx, &ListOptions{})
		return err
	}},
	{"CreateBearerToken", func(ctx context.Context, client *Client) error {
		_, err := client.CreateBearerToken(ctx, BearerTokenOptions{})
		return err
	}},
}

// expectNoURL checks the text of err and of every error it wraps.
func expectNoURL(t *testing.T, name string, err error) {
	t.Helper()
	if err == nil {
		t.Errorf("%s: expected an error", name)
	}
	for ; err != nil; err = errors.Unwrap(err) {
		for _, part := range []string{"://", "test-key", "signature=", "/assemblies", "/template", "/token", "moved"} {
			if strings.Contains(err.Error(), part) {
				t.Errorf("%s: error contains %q: %v", name, part, err)
			}
		}
	}
}

func TestNetworkErrorsHideURL(t *testing.T) {
	t.Parallel()
	var location atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(ioutil.Discard, r.Body)
		switch r.Header.Get("Transloadit-Client") {
		case "hang, go-sdk:" + Version:
			<-r.Context().Done()
		case "redirect, go-sdk:" + Version:
			w.Header().Set("Location", location.Load().(string))
			w.WriteHeader(http.StatusFound)
		default:
			panic(http.ErrAbortHandler)
		}
	}))
	defer server.Close()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	unreachable := "http://" + listener.Addr().String()
	listener.Close()

	newClient := func(endpoint, name string) Client {
		return NewClient(Config{Endpoint: endpoint, AuthKey: "test-key", AuthSecret: "test-secret", ClientName: name})
	}
	ctx := context.Background()
	for _, tt := range allCalls {
		client := newClient(server.URL, "")
		err := tt.call(ctx, &client)
		expectNoURL(t, tt.name+" with a closed connection", err)
		var urlErr *url.Error
		if !errors.As(err, &urlErr) || !errors.Is(err, io.EOF) {
			t.Errorf("%s: the cause of a closed connection is missing: %v", tt.name, err)
		}

		client = newClient(unreachable, "")
		err = tt.call(ctx, &client)
		expectNoURL(t, tt.name+" with a refused connection", err)
		var opErr *net.OpError
		if !errors.As(err, &opErr) || opErr.Op != "dial" {
			t.Errorf("%s: the cause of a refused connection is missing: %v", tt.name, err)
		}

		client = newClient(server.URL, "hang")
		short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
		err = tt.call(short, &client)
		cancel()
		expectNoURL(t, tt.name+" with a deadline", err)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s: expected an exceeded deadline, got: %v", tt.name, err)
		}

		client.httpClient.Timeout = 20 * time.Millisecond
		err = tt.call(ctx, &client)
		expectNoURL(t, tt.name+" with a client timeout", err)
		var netErr net.Error
		if !errors.As(err, &netErr) || !netErr.Timeout() {
			t.Errorf("%s: expected a timeout, got: %v", tt.name, err)
		}

		canceled, cancel := context.WithCancel(ctx)
		cancel()
		client = newClient(server.URL, "")
		err = tt.call(canceled, &client)
		expectNoURL(t, tt.name+" with a canceled context", err)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("%s: expected context cancellation, got: %v", tt.name, err)
		}

		for _, invalid := range []string{"https://a b/moved", "/moved%zz"} {
			location.Store(invalid)
			client = newClient(server.URL, "redirect")
			expectNoURL(t, tt.name+" with an invalid redirect", tt.call(ctx, &client))
		}

		client = newClient("http://invalid host", "")
		expectNoURL(t, tt.name+" with an invalid endpoint", tt.call(ctx, &client))
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestNestedNetworkErrorsHideURL(t *testing.T) {
	t.Parallel()
	client := NewClient(Config{Endpoint: "http://localhost", AuthKey: "test-key", AuthSecret: "test-secret"})
	client.httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		inner := &url.Error{Op: "Get", URL: req.URL.String(), Err: io.ErrUnexpectedEOF}
		wrapped := fmt.Errorf("proxy: %w", inner)
		return nil, &url.Error{Op: "Get", URL: req.URL.String(), Err: wrapped}
	})
	_, err := client.GetTemplate(context.Background(), "id")
	expectNoURL(t, "GetTemplate", err)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("the cause is missing: %v", err)
	}
}
