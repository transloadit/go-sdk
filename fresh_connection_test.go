package transloadit

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/ioutil"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	uncertainText = "the upload may or may not have reached us — check the Assembly status before starting another"
	startedAnswer = `{"ok":"ASSEMBLY_EXECUTING","assembly_id":"15a6b3701d3811e78d7bfba4db1b053e"}`
)

var startContent = strings.Repeat("0123456789abcdef", 1<<18) // 4 MB

// startCalls lists every method that starts an Assembly.
var startCalls = []struct {
	name string
	call func(ctx context.Context, t *testing.T, client *Client) (*AssemblyInfo, error)
}{
	{"StartAssembly", func(ctx context.Context, t *testing.T, client *Client) (*AssemblyInfo, error) {
		file := newSeekableUpload(strings.NewReader(startContent))
		assembly := NewAssembly()
		assembly.AddReader("file", "file.bin", file)
		info, err := client.StartAssembly(ctx, assembly)
		expectUploadsEnded(t, file.testUpload)
		return info, err
	}},
	{"StartAssemblyReplay", func(ctx context.Context, t *testing.T, client *Client) (*AssemblyInfo, error) {
		return client.StartAssemblyReplay(ctx, NewAssemblyReplay(client.config.Endpoint+testAssemblyPath))
	}},
}

// startServer counts connections and the requests that start an Assembly.
type startServer struct {
	net.Listener
	connections, starts int32
}

// newStartServer passes every connection with its number, from 1, to serve.
func newStartServer(t *testing.T, serve func(server *startServer, number int32, conn net.Conn, reader *bufio.Reader)) (*startServer, Client) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &startServer{Listener: listener}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			number := atomic.AddInt32(&server.connections, 1)
			go func() {
				defer conn.Close()
				serve(server, number, conn, bufio.NewReader(conn))
			}()
		}
	}()
	transport := &http.Transport{}
	t.Cleanup(transport.CloseIdleConnections)
	client := NewClient(Config{Endpoint: "http://" + listener.Addr().String(), AuthKey: "test-key", AuthSecret: "test-secret", RateLimitRetries: 3})
	client.httpClient = &http.Client{Transport: transport}
	return server, client
}

func (server *startServer) expect(t *testing.T, name string, connections, starts int32) {
	t.Helper()
	time.Sleep(20 * time.Millisecond) // A wrong second request could still arrive.
	if got := atomic.LoadInt32(&server.connections); got != connections {
		t.Errorf("%s: got %d connections, want %d", name, got, connections)
	}
	if got := atomic.LoadInt32(&server.starts); got != starts {
		t.Errorf("%s: got %d starts, want %d", name, got, starts)
	}
}

func answer(conn io.Writer, status int, body string) {
	fmt.Fprintf(conn, "HTTP/1.1 %d Status\r\nContent-Length: %d\r\n\r\n%s", status, len(body), body)
}

// fillPool leaves an idle connection behind, which the next request could use.
func fillPool(t *testing.T, client *Client) {
	t.Helper()
	if _, err := client.GetAssembly(context.Background(), client.config.Endpoint+testAssemblyPath); err != nil {
		t.Fatal(err)
	}
}

func expectUncertain(t *testing.T, name string, info *AssemblyInfo, err error) {
	t.Helper()
	if info != nil {
		t.Errorf("%s: got status %+v, want none", name, info)
	}
	if err == nil || !strings.Contains(err.Error(), uncertainText) || !strings.Contains(err.Error(), "Assembly list") {
		t.Errorf("%s: unexpected error: %v", name, err)
	}
}

func TestStartIgnoresDroppedIdleConnection(t *testing.T) {
	t.Parallel()
	for _, tt := range startCalls {
		for i := 0; i < 20; i++ {
			content := make(chan string, 1)
			server, client := newStartServer(t, func(server *startServer, number int32, conn net.Conn, reader *bufio.Reader) {
				req, err := http.ReadRequest(reader)
				if err != nil {
					return
				}
				if number == 1 {
					answer(conn, 200, startedAnswer)
					reader.Peek(1) // Drops the connection as soon as it is used again.
					return
				}
				atomic.AddInt32(&server.starts, 1)
				if tt.name == "StartAssembly" {
					file, _, err := req.FormFile("file")
					if err != nil {
						return
					}
					data, _ := ioutil.ReadAll(file)
					content <- string(data)
				} else {
					io.Copy(ioutil.Discard, req.Body)
					content <- startContent
				}
				answer(conn, 200, startedAnswer)
			})
			fillPool(t, &client)
			info, err := tt.call(context.Background(), t, &client)
			if err != nil || info.AssemblyID == "" {
				t.Fatalf("%s: got status %+v and error %v", tt.name, info, err)
			}
			if <-content != startContent {
				t.Errorf("%s: the file is incomplete", tt.name)
			}
			server.expect(t, tt.name, 2, 1)
		}
	}
}

func TestStartWithoutAnswerIsNotRepeated(t *testing.T) {
	t.Parallel()
	for name, serve := range map[string]func(conn net.Conn, reader *bufio.Reader){
		"dropped after the start of the body": func(conn net.Conn, reader *bufio.Reader) {
			req, err := http.ReadRequest(reader)
			if err == nil {
				io.CopyN(ioutil.Discard, req.Body, 20)
			}
		},
		"dropped after the body": func(conn net.Conn, reader *bufio.Reader) { readRequest(reader) },
		"HTML error of a proxy":  func(conn net.Conn, reader *bufio.Reader) { readRequest(reader); answer(conn, 502, "<html>") },
		"JSON error of a proxy": func(conn net.Conn, reader *bufio.Reader) {
			readRequest(reader)
			answer(conn, 503, `{"message":"down"}`)
		},
		"404 that is not of the API": func(conn net.Conn, reader *bufio.Reader) { readRequest(reader); answer(conn, 404, "<html>") },
		"redirect":                   func(conn net.Conn, reader *bufio.Reader) { readRequest(reader); answer(conn, 302, "") },
		"HTML page":                  func(conn net.Conn, reader *bufio.Reader) { readRequest(reader); answer(conn, 200, "<html>") },
		"JSON error with a text": func(conn net.Conn, reader *bufio.Reader) {
			readRequest(reader)
			answer(conn, 502, `{"error":"Bad Gateway"}`)
		},
		"empty object":   func(conn net.Conn, reader *bufio.Reader) { readRequest(reader); answer(conn, 200, "{}") },
		"null":           func(conn net.Conn, reader *bufio.Reader) { readRequest(reader); answer(conn, 200, "null") },
		"only a message": func(conn net.Conn, reader *bufio.Reader) { readRequest(reader); answer(conn, 200, `{"message":"hi"}`) },
		"status without an ID": func(conn net.Conn, reader *bufio.Reader) {
			readRequest(reader)
			answer(conn, 200, `{"ok":"ASSEMBLY_EXECUTING"}`)
		},
		"cut off answer": func(conn net.Conn, reader *bufio.Reader) {
			readRequest(reader)
			fmt.Fprintf(conn, "HTTP/1.1 200 OK\r\nContent-Length: 1000\r\n\r\n%s", startedAnswer)
		},
	} {
		for _, tt := range startCalls {
			serve := serve
			server, client := newStartServer(t, func(server *startServer, number int32, conn net.Conn, reader *bufio.Reader) {
				atomic.AddInt32(&server.starts, 1)
				serve(conn, reader)
			})
			info, err := tt.call(context.Background(), t, &client)
			label := tt.name + ", " + name
			expectUncertain(t, label, info, err)
			expectNoURL(t, label, err)
			if name == "dropped after the body" && !errors.Is(err, io.EOF) {
				t.Errorf("%s: the cause is missing: %v", label, err)
			}
			server.expect(t, label, 1, 1)
		}
	}
}

func readRequest(reader *bufio.Reader) {
	if req, err := http.ReadRequest(reader); err == nil {
		io.Copy(ioutil.Discard, req.Body)
	}
}

func TestStartEndedByContext(t *testing.T) {
	t.Parallel()
	for _, tt := range startCalls {
		for _, want := range []error{context.Canceled, context.DeadlineExceeded} {
			received := make(chan struct{})
			server, client := newStartServer(t, func(server *startServer, number int32, conn net.Conn, reader *bufio.Reader) {
				atomic.AddInt32(&server.starts, 1)
				readRequest(reader)
				close(received)
				reader.ReadByte()
			})
			ctx, cancel := context.WithCancel(context.Background())
			if want == context.DeadlineExceeded {
				ctx, cancel = context.WithTimeout(context.Background(), 2*time.Second)
			} else {
				go func() {
					<-received
					cancel()
				}()
			}
			info, err := tt.call(ctx, t, &client)
			cancel()
			expectUncertain(t, tt.name, info, err)
			if !errors.Is(err, want) {
				t.Errorf("%s: got error %v, want %v", tt.name, err, want)
			}
			server.expect(t, tt.name, 1, 1)
		}
	}
}

// The ID is in the status, but not in the error, because whoever knows it can
// cancel the Assembly.
func TestStartKeepsKnownID(t *testing.T) {
	t.Parallel()
	for _, tt := range startCalls {
		server, client := newStartServer(t, func(server *startServer, number int32, conn net.Conn, reader *bufio.Reader) {
			atomic.AddInt32(&server.starts, 1)
			readRequest(reader)
			answer(conn, 200, strings.Replace(startedAnswer, "{", `{"uploads":"invalid",`, 1))
		})
		info, err := tt.call(context.Background(), t, &client)
		const id = "15a6b3701d3811e78d7bfba4db1b053e"
		if info == nil || info.AssemblyID != id {
			t.Errorf("%s: got status %+v", tt.name, info)
		}
		if err == nil || !strings.Contains(err.Error(), uncertainText) || strings.Contains(err.Error(), id) || strings.Contains(err.Error(), "Assembly list") {
			t.Errorf("%s: unexpected error: %v", tt.name, err)
		}
		server.expect(t, tt.name, 1, 1)
	}
}

func TestStartWithKnownOutcome(t *testing.T) {
	t.Parallel()
	expectCertain := func(name string, err error) {
		t.Helper()
		if err == nil || strings.Contains(err.Error(), "may or may not") {
			t.Errorf("%s: unexpected error: %v", name, err)
		}
	}
	for _, tt := range startCalls {
		_, client := newStartServer(t, nil)
		closed, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		closed.Close()
		client.config.Endpoint = "http://" + closed.Addr().String()
		_, err = tt.call(context.Background(), t, &client)
		expectCertain(tt.name+" with a refused connection", err)

		untrusted := httptest.NewUnstartedServer(nil)
		untrusted.Config.ErrorLog = log.New(ioutil.Discard, "", 0)
		untrusted.StartTLS()
		client.config.Endpoint = untrusted.URL
		_, err = tt.call(context.Background(), t, &client)
		untrusted.Close()
		expectCertain(tt.name+" with an untrusted certificate", err)

		for _, status := range []int{400, 404, 500} {
			server, client := newStartServer(t, func(server *startServer, number int32, conn net.Conn, reader *bufio.Reader) {
				atomic.AddInt32(&server.starts, 1)
				readRequest(reader)
				answer(conn, status, `{"error":"SOME_ERROR","message":"text"}`)
			})
			_, err = tt.call(context.Background(), t, &client)
			if err != (RequestError{Code: "SOME_ERROR", Message: "text"}) {
				t.Errorf("%s with status %d: unexpected error: %v", tt.name, status, err)
			}
			server.expect(t, tt.name, 1, 1)
		}
	}

	server, client := newStartServer(t, func(server *startServer, number int32, conn net.Conn, reader *bufio.Reader) {
		readRequest(reader)
	})
	unreadable := errors.New("unreadable")
	file := newTestUpload(io.MultiReader(strings.NewReader(startContent), readerFunc(func([]byte) (int, error) { return 0, unreadable })))
	assembly := NewAssembly()
	assembly.AddReader("file", "file.bin", file)
	_, err := client.StartAssembly(context.Background(), assembly)
	expectCertain("unreadable file", err)
	if !errors.Is(err, unreadable) {
		t.Errorf("the cause is missing: %v", err)
	}
	expectUploadsEnded(t, file)
	server.expect(t, "unreadable file", 1, 0)
}

func TestStartConnectionsAreClosed(t *testing.T) {
	t.Parallel()
	for name, http2 := range map[string]bool{"HTTP/1.1": false, "HTTP/2": true} {
		for _, tt := range startCalls {
			var mutex sync.Mutex
			open := make(map[net.Conn]bool)
			var starts []string
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(ioutil.Discard, r.Body)
				if r.Method == "POST" {
					mutex.Lock()
					starts = append(starts, r.RemoteAddr)
					mutex.Unlock()
				}
				if (r.ProtoMajor == 2) != http2 {
					t.Errorf("unexpected protocol %s", r.Proto)
				}
				io.WriteString(w, startedAnswer)
			}))
			server.EnableHTTP2 = http2
			server.Config.ConnState = func(conn net.Conn, state http.ConnState) {
				mutex.Lock()
				defer mutex.Unlock()
				if state == http.StateNew {
					open[conn] = true
				} else if state == http.StateClosed {
					delete(open, conn)
				}
			}
			server.StartTLS()
			client := NewClient(Config{Endpoint: server.URL, AuthKey: "test-key", AuthSecret: "test-secret"})
			client.httpClient = server.Client()
			fillPool(t, &client)
			for i := 0; i < 3; i++ {
				if _, err := tt.call(context.Background(), t, &client); err != nil {
					t.Fatal(err)
				}
				fillPool(t, &client)
			}

			left := 0
			for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
				mutex.Lock()
				left = len(open)
				mutex.Unlock()
				if left == 1 {
					break
				}
			}
			if left != 1 { // The one of fillPool.
				t.Errorf("%s with %s: %d connections are still open, want 1", tt.name, name, left)
			}
			if len(starts) != 3 || starts[0] == starts[1] || starts[1] == starts[2] || starts[0] == starts[2] {
				t.Errorf("%s with %s: the starts share a connection: %v", tt.name, name, starts)
			}
			server.Close()
		}
	}
}

// net/http repeats an HTTP/2 request after this error if it has GetBody, although
// the server received all of it.
func TestStartIsNotRepeatedByHTTP2(t *testing.T) {
	t.Parallel()
	certificate := httptest.NewUnstartedServer(nil)
	certificate.StartTLS()
	defer certificate.Close()
	config := &tls.Config{Certificates: certificate.TLS.Certificates, NextProtos: []string{"h2"}}

	for _, tt := range startCalls {
		const settings, data, reset = 4, 0, 3
		server, client := newStartServer(t, func(server *startServer, number int32, conn net.Conn, _ *bufio.Reader) {
			secure := tls.Server(conn, config)
			io.CopyN(ioutil.Discard, secure, int64(len("PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n")))
			secure.Write([]byte{0, 0, 0, settings, 0, 0, 0, 0, 0})
			for {
				var header [9]byte
				if _, err := io.ReadFull(secure, header[:]); err != nil {
					return
				}
				io.CopyN(ioutil.Discard, secure, int64(binary.BigEndian.Uint32(append([]byte{0}, header[:3]...))))
				if header[3] == data && (header[4]&1 != 0 || tt.name == "StartAssembly") {
					atomic.AddInt32(&server.starts, 1)
					const protocolError = 1
					secure.Write(append(append([]byte{0, 0, 4, reset, 0}, header[5:]...), 0, 0, 0, protocolError))
					reader := bufio.NewReader(secure)
					reader.WriteTo(ioutil.Discard)
					return
				}
			}
		})
		client.config.Endpoint = strings.Replace(client.config.Endpoint, "http:", "https:", 1)
		client.httpClient.Transport = &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, ForceAttemptHTTP2: true}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second) // It would repeat the request for longer.
		info, err := tt.call(ctx, t, &client)
		cancel()
		expectUncertain(t, tt.name, info, err)
		server.expect(t, tt.name, 1, 1)
	}
}

// The settings of the transport must also apply to the new connection.
func TestStartUsesProxyAndTLSSettings(t *testing.T) {
	t.Parallel()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(ioutil.Discard, r.Body)
		io.WriteString(w, startedAnswer)
	}))
	defer server.Close()
	for _, tt := range startCalls {
		proxy, client := newStartServer(t, func(proxy *startServer, number int32, conn net.Conn, reader *bufio.Reader) {
			req, err := http.ReadRequest(reader)
			if err != nil || req.Method != "CONNECT" {
				return
			}
			target, err := net.Dial("tcp", req.Host)
			if err != nil {
				return
			}
			defer target.Close()
			io.WriteString(conn, "HTTP/1.1 200 OK\r\n\r\n")
			go io.Copy(target, reader)
			io.Copy(conn, target)
		})
		proxyURL, err := url.Parse(client.config.Endpoint)
		if err != nil {
			t.Fatal(err)
		}
		transport := client.httpClient.Transport.(*http.Transport)
		transport.Proxy = http.ProxyURL(proxyURL)
		transport.TLSClientConfig = server.Client().Transport.(*http.Transport).TLSClientConfig
		client.config.Endpoint = server.URL
		fillPool(t, &client)
		if _, err := tt.call(context.Background(), t, &client); err != nil {
			t.Errorf("%s: %v", tt.name, err)
		}
		proxy.expect(t, tt.name, 2, 0)
		if transport.DisableKeepAlives {
			t.Errorf("%s: the original transport was changed", tt.name)
		}
	}
}

// golang.org/x/net/http2 registers its connection pool like this. A copy of the
// transport would use the same pool.
func TestStartAvoidsSharedHTTP2Pool(t *testing.T) {
	t.Parallel()
	for _, tt := range startCalls {
		client := newUploadServer(t, true, func(w http.ResponseWriter, r *http.Request) {
			io.Copy(ioutil.Discard, r.Body)
			io.WriteString(w, startedAnswer)
		})
		transport := client.httpClient.Transport.(*http.Transport).Clone()
		transport.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{
			"h2": func(string, *tls.Conn) http.RoundTripper {
				return roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, errors.New("shared pool") })
			},
		}
		client.httpClient = &http.Client{Transport: transport}
		if _, err := tt.call(context.Background(), t, &client); err != nil {
			t.Errorf("%s: %v", tt.name, err)
		}
	}
}

func TestStartWithCustomTransport(t *testing.T) {
	t.Parallel()
	for _, tt := range startCalls {
		_, client := newStartServer(t, nil)
		requests := 0
		client.httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
			requests++
			if req.GetBody != nil {
				t.Errorf("%s: the transport could send the body again", tt.name)
			}
			io.Copy(ioutil.Discard, req.Body)
			req.Body.Close()
			return nil, io.ErrUnexpectedEOF
		})
		info, err := tt.call(context.Background(), t, &client)
		expectUncertain(t, tt.name, info, err)
		if !errors.Is(err, io.ErrUnexpectedEOF) || requests != 1 {
			t.Errorf("%s: got %d requests and error %v", tt.name, requests, err)
		}
	}
}

func TestRateLimitRetryUsesNewConnection(t *testing.T) {
	t.Parallel()
	for _, tt := range startCalls {
		server, client := newStartServer(t, func(server *startServer, number int32, conn net.Conn, reader *bufio.Reader) {
			for {
				req, err := http.ReadRequest(reader)
				if err != nil {
					return
				}
				body, _ := ioutil.ReadAll(req.Body)
				if tt.name == "StartAssembly" && !bytes.Contains(body, []byte(startContent)) {
					t.Errorf("%s: the file is incomplete", tt.name)
				}
				if atomic.AddInt32(&server.starts, 1) == 1 {
					answer(conn, 429, `{"error":"RATE_LIMIT_REACHED","info":{"retryIn":0}}`)
				} else {
					answer(conn, 200, startedAnswer)
				}
			}
		})
		if _, err := tt.call(context.Background(), t, &client); err != nil {
			t.Errorf("%s: %v", tt.name, err)
		}
		server.expect(t, tt.name, 2, 2)
	}
}

// A copy of a transport that already used HTTP/2 offers it to the server, but
// does not support it unless ForceAttemptHTTP2 is set.
func TestStartWithHTTP2OfUsedTransport(t *testing.T) {
	t.Parallel()
	for _, tt := range startCalls {
		client := newUploadServer(t, true, func(w http.ResponseWriter, r *http.Request) {
			io.Copy(ioutil.Discard, r.Body)
			if r.ProtoMajor != 2 {
				t.Errorf("%s: unexpected protocol %s", tt.name, r.Proto)
			}
			io.WriteString(w, startedAnswer)
		})
		transport := &http.Transport{}
		client.httpClient = &http.Client{Transport: transport}
		// The first request sets up HTTP/2. It fails, because of the certificate.
		if _, err := client.GetAssembly(context.Background(), client.config.Endpoint+testAssemblyPath); err == nil {
			t.Fatal("expected an error")
		}
		transport.TLSClientConfig.InsecureSkipVerify = true
		fillPool(t, &client)
		if _, err := tt.call(context.Background(), t, &client); err != nil {
			t.Errorf("%s: %v", tt.name, err)
		}
	}
}

// net/http finishes opening a connection even if its request was canceled.
func TestStartCanceledWhileConnecting(t *testing.T) {
	t.Parallel()
	for _, tt := range startCalls {
		client := newUploadServer(t, true, nil)
		transport := client.httpClient.Transport.(*http.Transport)
		ctx, cancel := context.WithCancel(context.Background())
		release, closed := make(chan struct{}), make(chan struct{})
		transport.DialContext = func(_ context.Context, network, address string) (net.Conn, error) {
			cancel()
			<-release
			conn, err := net.Dial(network, address)
			return &closeConn{Conn: conn, closed: closed}, err
		}
		_, err := tt.call(ctx, t, &client)
		if !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "may or may not") {
			t.Errorf("%s: unexpected error: %v", tt.name, err)
		}
		close(release)
		select {
		case <-closed:
		case <-time.After(10 * time.Second):
			t.Errorf("%s: the connection stays open", tt.name)
		}
	}
}

type closeConn struct {
	net.Conn
	once   sync.Once
	closed chan struct{}
}

func (conn *closeConn) Close() error {
	conn.once.Do(func() { close(conn.closed) })
	return conn.Conn.Close()
}
