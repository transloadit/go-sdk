package transloadit

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

// newRefusalClient answers every start with the next body, and repeats the last one.
func newRefusalClient(t *testing.T, retries int, status int, bodies ...string) (*startServer, Client) {
	t.Helper()
	server, client := newStartServer(t, func(server *startServer, number int32, conn net.Conn, reader *bufio.Reader) {
		readRequest(reader)
		i := int(atomic.AddInt32(&server.starts, 1)) - 1
		if i >= len(bodies) {
			i = len(bodies) - 1
		}
		if strings.Contains(bodies[i], `"ok"`) {
			answer(conn, 200, bodies[i])
		} else {
			answer(conn, status, bodies[i])
		}
	})
	client.config.RateLimitRetries = retries
	return server, client
}

func rateLimitWithID(id string) string {
	return fmt.Sprintf(`{"error":"RATE_LIMIT_REACHED","message":"Slow down","assembly_id":"%s","assembly_ssl_url":"https://example.com/%s","info":{"retryIn":0}}`, id, id)
}

// The error must stay exactly the same, whether the API sends an ID or not.
func TestRefusalErrorIsUnchanged(t *testing.T) {
	t.Parallel()
	for _, tt := range startCalls {
		for _, test := range []struct {
			status        int
			body          string
			code, message string
		}{
			{429, rateLimitWithID("one"), "RATE_LIMIT_REACHED", "Slow down"},
			{429, `{"error":"RATE_LIMIT_REACHED","message":"Slow down"}`, "RATE_LIMIT_REACHED", "Slow down"},
			{400, `{"error":"INVALID_STEPS","message":{"b":1,"a":"<x>"},"assembly_id":"one"}`, "INVALID_STEPS", `{"a":"<x>","b":1}`},
			{500, `{"error":"SOME_ERROR","assembly_id":"one"}`, "SOME_ERROR", ""},
		} {
			_, client := newRefusalClient(t, 0, test.status, test.body)
			info, err := tt.call(context.Background(), t, &client)
			reqErr, ok := err.(RequestError) // Not wrapped.
			if !ok || reqErr != (RequestError{Code: test.code, Message: test.message}) {
				t.Errorf("%s with %s: got error %#v", tt.name, test.body, err)
			}
			if want := "request failed due to " + test.code + ": " + test.message; err == nil || err.Error() != want {
				t.Errorf("%s with %s: got error text %q, want %q", tt.name, test.body, err, want)
			}
			if !strings.Contains(test.body, "assembly_id") {
				if info != nil {
					t.Errorf("%s with %s: got status %+v, want none", tt.name, test.body, info)
				}
			} else if info == nil || info.AssemblyID != "one" || info.Error != test.code || info.Message != test.message {
				t.Errorf("%s with %s: got status %+v", tt.name, test.body, info)
			}
		}
	}
}

func TestRefusalIDOfLastAttempt(t *testing.T) {
	t.Parallel()
	for _, tt := range startCalls {
		for _, test := range []struct{ last, want string }{
			{rateLimitWithID("two"), "two"},
			{`{"error":"RATE_LIMIT_REACHED","message":"Slow down","info":{"retryIn":0}}`, ""},
		} {
			server, client := newRefusalClient(t, 1, 429, rateLimitWithID("one"), test.last)
			info, err := tt.call(context.Background(), t, &client)
			if err != (RequestError{Code: "RATE_LIMIT_REACHED", Message: "Slow down"}) {
				t.Errorf("%s: got error %#v", tt.name, err)
			}
			if (info == nil) != (test.want == "") || info != nil && info.AssemblyID != test.want {
				t.Errorf("%s: got status %+v, want ID %q", tt.name, info, test.want)
			}
			server.expect(t, tt.name, 2, 2)
		}
	}

	// The files can't be sent again, so the refusal is returned.
	server, client := newRefusalClient(t, 1, 429, rateLimitWithID("one"))
	file := newTestUpload(nil)
	assembly := NewAssembly()
	assembly.AddReader("file", "file.bin", struct {
		io.ReadSeeker
		io.Closer
	}{seekFunc{strings.NewReader("content"), func(_ int64, whence int) (int64, error) {
		if whence == io.SeekStart {
			return 0, errors.New("unable to rewind")
		}
		return 0, nil
	}}, file})
	info, err := client.StartAssembly(context.Background(), assembly)
	if err != (RequestError{Code: "RATE_LIMIT_REACHED", Message: "Slow down"}) || info == nil || info.AssemblyID != "one" {
		t.Errorf("got status %+v and error %#v", info, err)
	}
	server.expect(t, "unable to rewind", 1, 1)
}

func TestSuccessIsUnchanged(t *testing.T) {
	t.Parallel()
	const success = `{"ok":"ASSEMBLY_EXECUTING","assembly_id":"two","message":"about test-secret","bytes_expected":7,"fields":{"a":"test-secret"}}`
	var want AssemblyInfo
	if err := json.Unmarshal([]byte(success), &want); err != nil {
		t.Fatal(err)
	}
	for _, tt := range startCalls {
		for _, bodies := range [][]string{{success}, {rateLimitWithID("one"), success}} {
			_, client := newRefusalClient(t, 1, 429, bodies...)
			info, err := tt.call(context.Background(), t, &client)
			if err != nil || !reflect.DeepEqual(info, &want) {
				t.Errorf("%s after %d refusals: got status %+v and error %v", tt.name, len(bodies)-1, info, err)
			}
		}
	}
}

func TestRefusalStatusHasNoAuthSecret(t *testing.T) {
	t.Parallel()
	for _, secret := range []string{"test-secret", `a"b\c<d>é`} {
		encoded, err := json.Marshal(secret) // Escapes some characters that the SDK does not.
		if err != nil {
			t.Fatal(err)
		}
		text := strings.Replace(string(encoded[1:len(encoded)-1]), "-", `\u002d`, -1)
		for _, message := range []string{`"about SECRET"`, `{"SECRET":["SECRET"]}`} {
			body := strings.Replace(`{"error":"RATE_LIMIT_REACHED","message":`+message+`,"assembly_id":"one","notify_url":"https://u:SECRET@example.com",
				"fields":{"SECRET":{"a":["x SECRET y"]}},"params":"SECRET","reason":{"a":"SECRET"},"cmd":["SECRET"],"stdout":"SECRET","stderr":"SECRET",
				"executing_jobs":["SECRET"],"uploads":[{"name":"SECRET","meta":{"a":"SECRET"}}],"results":{"SECRET":[{"url":"SECRET"}]},
				"ClientAgent":"SECRET","warnings":[{"msg":"SECRET","action":{"a":"SECRET"}}],
				"parent_assembly_status":{"message":{"a":"SECRET"},"stdout":"SECRET"}}`, "SECRET", text, -1)
			for _, tt := range startCalls {
				_, client := newRefusalClient(t, 0, 429, body)
				client.config.AuthSecret = secret
				info, err := tt.call(context.Background(), t, &client)
				if _, ok := err.(RequestError); !ok || info == nil || info.AssemblyID != "one" || info.Stdout != "[redacted]" ||
					len(info.Uploads) != 1 || info.ParentAssemblyStatus == nil || !strings.Contains(info.Message, "[redacted]") {
					t.Errorf("%s: got status %+v and error %v", tt.name, info, err)
					continue
				}
				data, err := json.Marshal(info)
				if err != nil {
					t.Fatal(err)
				}
				var fields interface{}
				if err := json.Unmarshal(data, &fields); err != nil {
					t.Fatal(err)
				}
				// The texts of Message can contain JSON, in which the secret would be escaped.
				escaped, _ := json.Marshal(secret)
				for _, form := range []string{secret, string(escaped[1 : len(escaped)-1]), strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(secret)} {
					if all := fmt.Sprintf("%v", fields); strings.Contains(all, form) {
						t.Errorf("%s: the status contains the Auth Secret: %s", tt.name, all)
					}
				}
			}
		}
	}
}
