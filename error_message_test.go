package transloadit

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newAnswerClient(t *testing.T, status int, answer string) Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		io.WriteString(w, answer)
	}))
	t.Cleanup(server.Close)
	return NewClient(Config{Endpoint: server.URL, AuthKey: "test-key", AuthSecret: "test-secret"})
}

func TestErrorMessageTypes(t *testing.T) {
	t.Parallel()
	for message, want := range map[string]string{
		`"text"`: "text",
		`null`:   "",
		`{"b":"<x>", "a":{"n":12345678901234567890}}`: `{"a":{"n":12345678901234567890},"b":"<x>"}`,
		`["a", 1]`: `["a",1]`,
		`12`:       "12",
		`false`:    "false",
	} {
		answer := fmt.Sprintf(`{"message":%s,"error":"SOME_ERROR","assembly_id":"id"}`, message)

		client := newAnswerClient(t, 400, answer)
		for _, tt := range allCalls {
			if err := tt.call(context.Background(), &client); err != (RequestError{Code: "SOME_ERROR", Message: want}) {
				t.Errorf("%s with message %s: got error %v", tt.name, message, err)
			}
		}

		// An Assembly status with an error can have the HTTP status 200.
		client = newAnswerClient(t, 200, answer)
		info, err := client.GetAssembly(context.Background(), client.config.Endpoint+testAssemblyPath)
		if err != nil || info.Error != "SOME_ERROR" || info.Message != want || info.AssemblyID != "id" {
			t.Errorf("message %s: got error %v and status %+v", message, err, info)
		}
		info, err = client.StartAssembly(context.Background(), NewAssembly())
		if err == nil || info == nil || info.Error != "SOME_ERROR" || info.Message != want {
			t.Errorf("message %s: got error %v and status %+v from StartAssembly", message, err, info)
		}
	}
}

// Other fields with a wrong type are still reported.
func TestErrorCodeWithWrongType(t *testing.T) {
	t.Parallel()
	client := newAnswerClient(t, 400, `{"error":{"code":1},"message":"text"}`)
	_, err := client.GetTemplate(context.Background(), "id")
	if _, ok := err.(RequestError); ok || err == nil {
		t.Errorf("expected a decoding error, got: %v", err)
	}

	client = newAnswerClient(t, 200, `{"error":"SOME_ERROR","message":null,"files":{}}`)
	info, err := client.GetAssembly(context.Background(), client.config.Endpoint+testAssemblyPath)
	if err == nil || info.Message != "" {
		t.Errorf("got message %q and error %v", info.Message, err)
	}
}

func TestBearerTokenErrorObjectIsRedacted(t *testing.T) {
	t.Parallel()
	client := newAnswerClient(t, 401, `{"error":"DENIED","message":{"secret":"test\u002dsecret"}}`)
	_, err := client.CreateBearerToken(context.Background(), BearerTokenOptions{})
	reqErr, ok := err.(RequestError)
	if !ok || reqErr.Code != "DENIED" || strings.Contains(reqErr.Message, "secret\":\"test") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestParentErrorMessageTypes(t *testing.T) {
	t.Parallel()
	client := newAnswerClient(t, 200, `{"ok":"ASSEMBLY_COMPLETED","assembly_id":"id","parent_assembly_status":{"error":"SOME_ERROR","message":{"a":1}}}`)
	info, err := client.GetAssembly(context.Background(), client.config.Endpoint+testAssemblyPath)
	if err != nil {
		t.Fatal(err)
	}
	if parent := info.ParentAssemblyStatus; info.AssemblyID != "id" || parent == nil || parent.Error != "SOME_ERROR" || parent.Message != `{"a":1}` {
		t.Errorf("got status %+v and parent status %+v", info, parent)
	}
}
