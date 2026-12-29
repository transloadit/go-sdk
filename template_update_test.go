package transloadit

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

// captureUpdateFields runs call against a local server and returns the fields
// of the single PUT request it sends, without auth and nonce.
func captureUpdateFields(t *testing.T, call func(*Client) error) map[string]interface{} {
	t.Helper()

	var requests []string
	var params string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.Path)
		params = r.FormValue("params")
		_, _ = io.WriteString(w, `{}`)
	}))
	defer server.Close()

	client := NewClient(Config{AuthKey: "test-key", AuthSecret: "test-secret", Endpoint: server.URL})
	if err := call(&client); err != nil {
		t.Fatal(err)
	}
	if want := []string{"PUT /templates/test-id"}; !reflect.DeepEqual(requests, want) {
		t.Fatalf("got requests %q, want %q", requests, want)
	}

	var fields map[string]interface{}
	if err := json.Unmarshal([]byte(params), &fields); err != nil {
		t.Fatal(err)
	}
	delete(fields, "auth")
	delete(fields, "nonce")
	return fields
}

func TestUpdateTemplateSendsOnlySetFields(t *testing.T) {
	t.Parallel()

	type object = map[string]interface{}
	renamed := NewTemplate()
	renamed.Name = "new-name"
	withStep := NewTemplate()
	withStep.AddStep("resize", object{"robot": "/image/resize"})
	complete := withStep
	complete.Name = "new-name"
	complete.RequireSignatureAuth = true
	steps := object{"resize": object{"robot": "/image/resize"}}

	tests := []struct {
		name     string
		template Template
		want     object
	}{
		{"only name", Template{Name: "new-name"}, object{"name": "new-name"}},
		{"only name with NewTemplate", renamed, object{"name": "new-name"}},
		{"only steps", withStep, object{"template": object{"steps": steps}}},
		{
			"only additional properties",
			Template{Content: TemplateContent{
				Steps:                object{},
				AdditionalProperties: object{"notify_url": "https://example.com"},
			}},
			object{"template": object{"steps": object{}, "notify_url": "https://example.com"}},
		},
		{"only signature auth", Template{RequireSignatureAuth: true}, object{"require_signature_auth": 1.0}},
		{"all fields", complete, object{
			"name":                   "new-name",
			"template":               object{"steps": steps},
			"require_signature_auth": 1.0,
		}},
		{"no fields", Template{}, object{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := captureUpdateFields(t, func(client *Client) error {
				return client.UpdateTemplate(ctx, "test-id", tt.template)
			})
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got fields %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSetTemplateRequireSignatureAuth(t *testing.T) {
	t.Parallel()

	for required, flag := range map[bool]float64{false: 0, true: 1} {
		got := captureUpdateFields(t, func(client *Client) error {
			return client.SetTemplateRequireSignatureAuth(ctx, "test-id", required)
		})
		want := map[string]interface{}{"require_signature_auth": flag}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("required %t: got fields %v, want %v", required, got, want)
		}
	}
}
