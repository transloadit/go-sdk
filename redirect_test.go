package transloadit

import (
	"context"
	"errors"
	"io"
	"io/ioutil"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRedirectsAreNotFollowed(t *testing.T) {
	t.Parallel()
	var requests, followed int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&followed, 1)
	}))
	defer target.Close()

	for _, status := range []int{301, 302, 303, 307, 308} {
		for name, location := range map[string]string{
			"other host": target.URL + "/moved",
			"same host":  "/moved",
			"invalid":    "https://a b/moved",
			"missing":    "",
		} {
			status, location := status, location
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(ioutil.Discard, r.Body)
				atomic.AddInt32(&requests, 1)
				if location != "" {
					w.Header().Set("Location", location)
				}
				w.WriteHeader(status)
				// Must not be used as the result or the error.
				io.WriteString(w, `{"ok":"ASSEMBLY_COMPLETED","assembly_id":"id","error":"moved","message":"moved"}`)
			}))
			for _, tt := range allCalls {
				client := NewClient(Config{Endpoint: server.URL, AuthKey: "test-key", AuthSecret: "test-secret"})
				atomic.StoreInt32(&requests, 0)
				err := tt.call(context.Background(), &client)
				label := tt.name + " with status " + strconv.Itoa(status) + " and location " + name
				expectNoURL(t, label, err)
				if err != nil && !strings.Contains(err.Error(), strconv.Itoa(status)) {
					t.Errorf("%s: the status is missing in the error: %v", label, err)
				}
				if got := atomic.LoadInt32(&requests); got != 1 {
					t.Errorf("%s: got %d requests, want 1", label, got)
				}
			}
			server.Close()
		}
	}
	if got := atomic.LoadInt32(&followed); got != 0 {
		t.Errorf("the target of the redirects got %d requests", got)
	}
}

// countingTransport is a custom transport of an app.
type countingTransport struct{ requests int32 }

func (transport *countingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	atomic.AddInt32(&transport.requests, 1)
	return http.DefaultTransport.RoundTrip(req)
}

func TestCustomHTTPClientIsKept(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/plain" {
			return
		}
		if r.URL.Path != "/templates/id" {
			http.Redirect(w, r, "/plain", http.StatusFound)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "session", Value: "value", Path: "/"})
		io.WriteString(w, `{"id":"id"}`)
	}))
	defer server.Close()

	transport := &countingTransport{}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	checks := 0
	custom := &http.Client{
		Transport: transport,
		Jar:       jar,
		Timeout:   time.Minute,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			checks++
			return nil
		},
	}
	client := NewClient(Config{Endpoint: server.URL, AuthKey: "test-key", AuthSecret: "test-secret"})
	client.httpClient = custom

	if template, err := client.GetTemplate(context.Background(), "id"); err != nil || template.ID != "id" {
		t.Errorf("got template %+v and error %v", template, err)
	}
	if _, err := client.GetTemplate(context.Background(), "other"); err == nil {
		t.Error("expected an error for the redirect")
	}
	if transport.requests != 2 || checks != 0 {
		t.Errorf("got %d requests and %d redirect checks, want 2 and 0", transport.requests, checks)
	}
	address, _ := url.Parse(server.URL)
	if len(jar.Cookies(address)) != 1 {
		t.Error("the cookie jar was not used")
	}

	// The app's own requests still follow redirects.
	if client.httpClient != custom || custom.Transport != http.RoundTripper(transport) || custom.Timeout != time.Minute {
		t.Error("the custom client was changed")
	}
	res, err := custom.Get(server.URL + "/redirect")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK || checks != 1 {
		t.Errorf("got status %d after %d redirect checks", res.StatusCode, checks)
	}
}

// legacyTransport can only be canceled with the deprecated CancelRequest method.
type legacyTransport struct{ canceled chan *http.Request }

func (transport legacyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	select {
	case canceled := <-transport.canceled:
		if canceled != req {
			return nil, errors.New("another request was canceled")
		}
		return nil, errors.New("canceled by the client")
	case <-time.After(5 * time.Second):
		return nil, errors.New("not canceled")
	}
}

func (transport legacyTransport) CancelRequest(req *http.Request) { transport.canceled <- req }

func TestLegacyTransportIsCanceled(t *testing.T) {
	t.Parallel()
	client := NewClient(Config{Endpoint: "http://localhost", AuthKey: "test-key", AuthSecret: "test-secret"})
	client.httpClient = &http.Client{Transport: legacyTransport{make(chan *http.Request, 1)}, Timeout: 50 * time.Millisecond}
	if _, err := client.GetTemplate(context.Background(), "id"); err == nil || !strings.Contains(err.Error(), "canceled by the client") {
		t.Errorf("expected the client to cancel the request, got: %v", err)
	}
}

// The API answers with a redirect if the Assembly has a redirect_url, unless the
// query of the request contains redirect=false.
func TestStartAssemblyWithRedirectURL(t *testing.T) {
	t.Parallel()
	var requests int32
	client := newRateLimitClient(t, 1, func(w http.ResponseWriter, r *http.Request) {
		io.Copy(ioutil.Discard, r.Body)
		// Every attempt needs the query, also after a rate limit.
		first := atomic.AddInt32(&requests, 1) == 1
		if r.URL.Path != "/assemblies" || r.URL.RawQuery != "redirect=false" {
			w.Header().Set("Location", "https://example.com/?assembly_id=id")
			w.WriteHeader(http.StatusFound)
		} else if first {
			writeRateLimit(w, 413, "0")
			return
		}
		io.WriteString(w, `{"ok":"ASSEMBLY_EXECUTING","assembly_id":"id"}`)
	})
	info, err := client.StartAssembly(context.Background(), NewAssembly())
	if err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt32(&requests); info.AssemblyID != "id" || got != 2 {
		t.Errorf("got Assembly %q after %d requests", info.AssemblyID, got)
	}
}
