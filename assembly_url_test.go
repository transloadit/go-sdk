package transloadit

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const testAssemblyPath = "/assemblies/15a6b3701d3811e78d7bfba4db1b053e"

var assemblyURLMethods = []struct {
	name   string
	method string
	suffix string
	call   func(*Client, string) error
}{
	{"GetAssembly", "GET", "", func(client *Client, assemblyURL string) error {
		_, err := client.GetAssembly(context.Background(), assemblyURL)
		return err
	}},
	{"CancelAssembly", "DELETE", "", func(client *Client, assemblyURL string) error {
		_, err := client.CancelAssembly(context.Background(), assemblyURL)
		return err
	}},
	{"StartAssemblyReplay", "POST", "/replay", func(client *Client, assemblyURL string) error {
		_, err := client.StartAssemblyReplay(context.Background(), NewAssemblyReplay(assemblyURL))
		return err
	}},
	{"WaitForAssembly", "GET", "", func(client *Client, assemblyURL string) error {
		_, err := client.WaitForAssembly(context.Background(), &AssemblyInfo{AssemblySSLURL: assemblyURL})
		return err
	}},
}

// recordRequests returns a handler that records each raw request target,
// without its query, and optionally redirects the first request.
func recordRequests(targets *[]string, redirect *string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scheme := "http://"
		if r.TLS != nil {
			scheme = "https://"
		}
		*targets = append(*targets, r.Method+" "+scheme+r.Host+strings.SplitN(r.RequestURI, "?", 2)[0])
		if redirect != nil && len(*targets) == 1 {
			w.Header().Set("Location", *redirect)
			w.WriteHeader(http.StatusTemporaryRedirect)
		}
		_, _ = io.WriteString(w, `{"ok":"ASSEMBLY_COMPLETED","assembly_id":"id"}`)
	})
}

// newAssemblyURLClient returns a client that connects to server for every host.
func newAssemblyURLClient(server *httptest.Server, endpoint string) Client {
	client := NewClient(Config{AuthKey: "test-key", AuthSecret: "test-secret", Endpoint: endpoint})
	client.httpClient.Transport = &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
		},
		DisableKeepAlives: true,
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true},
	}
	return client
}

func TestCheckAssemblyURLs(t *testing.T) {
	t.Parallel()

	const production = "https://api2.transloadit.com"
	const local = "http://localhost:8080"
	const proxy = "https://proxy.example/api"
	tests := []struct {
		endpoint string
		url      string
		want     string // Empty means that no request may be sent.
	}{
		{production, production + testAssemblyPath, production + testAssemblyPath},
		{production, "https://api2-amberly.transloadit.com" + testAssemblyPath, "https://api2-amberly.transloadit.com" + testAssemblyPath},
		{production, "https://api2.eu-west-1.transloadit.com" + testAssemblyPath, "https://api2-eu-west-1.transloadit.com" + testAssemblyPath},
		{production, "http://api2.amberly.transloadit.com" + testAssemblyPath, "https://api2-amberly.transloadit.com" + testAssemblyPath},
		{production, "http://api2.transloadit.com" + testAssemblyPath, production + testAssemblyPath},
		{"http://api2.amberly.transloadit.com", "http://api2.amberly.transloadit.com" + testAssemblyPath, "https://api2-amberly.transloadit.com" + testAssemblyPath},
		{production, "http://api2-amberly.transloadit.com" + testAssemblyPath, "https://api2-amberly.transloadit.com" + testAssemblyPath},
		{"http://api2.transloadit.com", "http://api2.transloadit.com" + testAssemblyPath, production + testAssemblyPath},
		{local, production + testAssemblyPath, production + testAssemblyPath},
		{local, local + testAssemblyPath, local + testAssemblyPath},
		{local + "/", local + testAssemblyPath, local + testAssemblyPath},
		{proxy, proxy + testAssemblyPath, proxy + testAssemblyPath},
		{proxy + "/", proxy + testAssemblyPath, proxy + testAssemblyPath},
		{proxy, "https://proxy.example" + testAssemblyPath, "https://proxy.example" + testAssemblyPath},

		{production, "", ""},
		{production, testAssemblyPath[1:], ""},
		{production, "//api2.transloadit.com" + testAssemblyPath, ""},
		{production, "ftp://api2.transloadit.com" + testAssemblyPath, ""},
		{production, "https://example.com" + testAssemblyPath, ""},
		{production, "https://transloadit.com" + testAssemblyPath, ""},
		{production, "https://api2.transloadit.com.example.com" + testAssemblyPath, ""},
		{production, "https://api2xtransloadit.com" + testAssemblyPath, ""},
		{production, "https://api2.a.b.transloadit.com" + testAssemblyPath, ""},
		{production, "https://api2-.a.transloadit.com" + testAssemblyPath, ""},
		{production, "https://user:pass@api2.transloadit.com" + testAssemblyPath, ""},
		{production, "https://api2.transloadit.com:443" + testAssemblyPath, ""},
		{production, production + testAssemblyPath + "?a=b", ""},
		{production, production + testAssemblyPath + "#a", ""},
		{production, production + testAssemblyPath + "/", ""},
		{production, production + testAssemblyPath + "/replay", ""},
		{production, production + testAssemblyPath + "\n", ""},
		{production, " " + production + testAssemblyPath, ""},
		{production, production + testAssemblyPath + "0", ""},
		{production, production + "/assemblies/foo", ""},
		{production, production + strings.ToUpper(testAssemblyPath), ""},
		{production, production + "/x/.." + testAssemblyPath, ""},
		{production, local + testAssemblyPath, ""},
		{local, "https://localhost:8080" + testAssemblyPath, ""},
		{local, "http://localhost:8081" + testAssemblyPath, ""},
		{local, "http://localhost" + testAssemblyPath, ""},
		{local, "http://user@localhost:8080" + testAssemblyPath, ""},
		{local, local + testAssemblyPath + "?a=b", ""},
		{local, local + testAssemblyPath + "\n", ""},
		{proxy, "https://proxy.example/other" + testAssemblyPath, ""},
		{proxy, "https://proxy.example/api2" + testAssemblyPath, ""},
		{proxy, "https://proxy.example/API" + testAssemblyPath, ""},
		{proxy, proxy + "/api" + testAssemblyPath, ""},
		{proxy, proxy + "/.." + testAssemblyPath, ""},
		{proxy, proxy + "/" + testAssemblyPath, ""},
		{proxy, "http://proxy.example/api" + testAssemblyPath, ""},
		{proxy, "https://proxy.example:444/api" + testAssemblyPath, ""},
		{proxy, "https://user@proxy.example/api" + testAssemblyPath, ""},
		{"https://user@proxy.example/api", "https://user@proxy.example/api" + testAssemblyPath, ""},
		{proxy, proxy + testAssemblyPath + "?a=b", ""},
		{proxy, proxy + testAssemblyPath + "/", ""},
		{proxy, proxy + testAssemblyPath + "\n", ""},
		{local, local + "/api" + testAssemblyPath, ""},
		{"", testAssemblyPath, ""},
	}

	for _, method := range assemblyURLMethods {
		method := method
		t.Run(method.name, func(t *testing.T) {
			for _, tt := range tests {
				var targets []string
				server := httptest.NewUnstartedServer(recordRequests(&targets, nil))
				if strings.HasPrefix(tt.want, "https:") {
					server.StartTLS()
				} else {
					server.Start()
				}
				client := newAssemblyURLClient(server, tt.endpoint)
				err := method.call(&client, tt.url)
				server.Close()

				if tt.want == "" {
					if err == nil || !strings.Contains(err.Error(), "invalid Assembly URL") || len(targets) != 0 {
						t.Errorf("URL %q with endpoint %q: got error %v and requests %q, want an invalid Assembly URL error and no request", tt.url, tt.endpoint, err, targets)
					}
					continue
				}
				want := method.method + " " + tt.want + method.suffix
				if err != nil || len(targets) != 1 || targets[0] != want {
					t.Errorf("URL %q with endpoint %q: got error %v and requests %q, want %q", tt.url, tt.endpoint, err, targets, want)
				}
			}
		})
	}
}

func TestCheckAssemblyURLsRedirects(t *testing.T) {
	t.Parallel()

	const host = "https://api2-amberly.transloadit.com"
	for _, method := range assemblyURLMethods {
		method := method
		t.Run(method.name, func(t *testing.T) {
			for location, requests := range map[string]int{
				host + "/moved":                          2,
				"/moved":                                 2,
				"https://example.com" + testAssemblyPath: 1,
				"https://api2.transloadit.com" + testAssemblyPath:    1,
				"http://api2-amberly.transloadit.com/moved":          1,
				"https://api2-amberly.transloadit.com:444/elsewhere": 1,
			} {
				location := location
				var targets []string
				server := httptest.NewTLSServer(recordRequests(&targets, &location))
				client := newAssemblyURLClient(server, DefaultConfig.Endpoint)
				err := method.call(&client, host+testAssemblyPath)
				server.Close()

				// The error text shows that the client did not try to follow the redirect.
				refused := err != nil && strings.Contains(err.Error(), "Assembly URL redirects to another host")
				if len(targets) != requests || refused != (requests == 1) || (err != nil) != refused {
					t.Errorf("redirect to %q: got error %v and requests %q, want %d requests", location, err, targets, requests)
				}
			}
		})
	}
}
