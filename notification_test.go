package transloadit

import (
	"crypto/sha1"
	"crypto/sha512"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

// Fixed HMACs for test-secret. The leading and trailing spaces are signed.
const (
	notificationJSON = ` { "ok":"ASSEMBLY_COMPLETED", "assembly_id":"local", "fields":{"name":"a+b & 20% ü"}, "results":{"resize":[{"name":"small.jpg"}]} } `
	notificationSHA1 = "af3ec32f93739404922aacb549e2774dcc271b98"
	headerSHA256     = "sha256:3ed9ccdd534be5d20148bc8fa1683172393eb7105b6387356e5701e59e1dc9da"
	headerSHA384     = "sha384:7f44326d29b151abebd7719b4df5ce99913fb967565b9aef79d6562a6225c407b0b7a5da65034e353fe35912ca1a04f5"
)

func notificationRequest(body string, headers ...string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/notify", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=utf-8")
	for _, header := range headers {
		r.Header.Add("Transloadit-Signature", header)
	}
	return r
}

func TestParseNotification(t *testing.T) {
	client := NewClient(Config{AuthKey: "test-key", AuthSecret: "test-secret"})
	body := url.Values{"transloadit": {notificationJSON}, "signature": {notificationSHA1}}.Encode()
	for _, tt := range []struct {
		required string
		headers  []string
	}{
		{"", nil},
		{"", []string{headerSHA256}},
		{"sha256", []string{headerSHA256}},
		{"sha384", []string{headerSHA384}},
	} {
		r := notificationRequest(body, tt.headers...)
		r.URL.RawQuery = "transloadit=ignored&signature=ignored&bad=%zz"
		info, err := client.ParseNotification(r, tt.required)
		if err != nil {
			t.Fatal(err)
		}
		if info.AssemblyID != "local" || info.Ok != "ASSEMBLY_COMPLETED" || info.Fields["name"] != "a+b & 20% ü" ||
			len(info.Results["resize"]) != 1 || info.Results["resize"][0].Name != "small.jpg" {
			t.Error("incorrect notification status")
		}
	}

	failed := url.Values{"transloadit": {`{"error":"USER_COMMAND_ERROR","exitCode":7.0}`}, "signature": {"c3dfa8269c71566c2a19fd30207ee6b4a749bade"}}
	info, err := client.ParseNotification(notificationRequest(failed.Encode()), "")
	if err != nil || info.Error != "USER_COMMAND_ERROR" || info.ExitCode == nil || *info.ExitCode != 7 {
		t.Error("expected a verified Assembly failure")
	}
}

func TestParseNotificationMessageTypes(t *testing.T) {
	client := NewClient(Config{AuthKey: "test-key", AuthSecret: "test-secret"})
	for _, outcome := range []string{"ok", "error"} {
		for message, want := range map[string]string{
			`"text"`:            "text",
			`"{\"a\":\"<x>\"}"`: `{"a":"<x>"}`,
			`null`:              "",
			`{"b":"<x>","a":{"n":12345678901234567890}}`: `{"a":{"n":12345678901234567890},"b":"<x>"}`,
			`["a", 1]`: `["a",1]`,
			// The Auth Secret is removed, also if it is escaped.
			`{"secret":"test\u002dsecret"}`: `{"secret":"[redacted]"}`,
			// A text stays exactly as it was sent.
			`"about test-secret"`: "about test-secret",
		} {
			payload := `{"` + outcome + `":"SOME_CODE","message":` + message + `,"assembly_id":"id","uploads":[{"original_id":["a"]}]}`
			body := url.Values{"transloadit": {payload}, "signature": {client.hexHMAC(sha1.New, []byte(payload))}}
			header := "sha384:" + client.hexHMAC(sha512.New384, []byte(payload))
			info, err := client.ParseNotification(notificationRequest(body.Encode(), header), "sha384")
			if err != nil {
				t.Errorf("%s with message %s: %v", outcome, message, err)
				continue
			}
			code := info.Ok
			if outcome == "error" {
				code = info.Error
			}
			if code != "SOME_CODE" || info.Message != want || info.AssemblyID != "id" ||
				len(info.Uploads) != 1 || len(info.Uploads[0].OriginalIDs) != 1 {
				t.Errorf("%s with message %s: got status %+v", outcome, message, info)
			}
		}
	}
}

func TestParseNotificationParentMessageTypes(t *testing.T) {
	client := NewClient(Config{AuthKey: "test-key", AuthSecret: "test-secret"})
	for _, tt := range []struct{ message, parent, grandparent, want, wantParent, wantGrandparent string }{
		{`"text"`, `{"b":1,"a":"<x>"}`, `"old"`, "text", `{"a":"<x>","b":1}`, "old"},
		{`{"a":1}`, `["a", 1]`, `null`, `{"a":1}`, `["a",1]`, ""},
		{`null`, `"text"`, `{"secret":"test\u002dsecret"}`, "", "text", `{"secret":"[redacted]"}`},
	} {
		payload := `{"error":"SOME_ERROR","message":` + tt.message + `,"parent_assembly_status":{"ok":"PARENT","assembly_id":"parent","message":` + tt.parent +
			`,"parent_assembly_status":{"error":"GRANDPARENT","message":` + tt.grandparent + `,"parent_assembly_status":null}}}`
		body := url.Values{"transloadit": {payload}, "signature": {client.hexHMAC(sha1.New, []byte(payload))}}
		info, err := client.ParseNotification(notificationRequest(body.Encode()), "")
		if err != nil {
			t.Errorf("%s: %v", payload, err)
			continue
		}
		if info.Error != "SOME_ERROR" || info.Message != tt.want {
			t.Errorf("%s: got status %+v", payload, info)
		}
		parent := info.ParentAssemblyStatus
		if parent == nil || parent.Ok != "PARENT" || parent.AssemblyID != "parent" || parent.Message != tt.wantParent {
			t.Fatalf("%s: got parent status %+v", payload, parent)
		}
		if old := parent.ParentAssemblyStatus; old == nil || old.Error != "GRANDPARENT" || old.Message != tt.wantGrandparent || old.ParentAssemblyStatus != nil {
			t.Errorf("%s: got status %+v of the parent of the parent", payload, old)
		}
	}

	// Other fields with a wrong type are still reported.
	payload := `{"ok":"OK","parent_assembly_status":{"ok":1,"message":{"a":1}}}`
	body := url.Values{"transloadit": {payload}, "signature": {client.hexHMAC(sha1.New, []byte(payload))}}
	if _, err := client.ParseNotification(notificationRequest(body.Encode()), ""); err == nil {
		t.Error("expected an error")
	}
}

func TestParseNotificationFiles(t *testing.T) {
	const payload = `{
		"ok":"ASSEMBLY_COMPLETED",
		"uploads":[{"original_id":["a",null],"cost":0}],
		"results":{"merge":[{"original_id":"a","cost":null},{"name":"out","original_id":["a",null,"b"],"cost":0.125}]},
		"parent_assembly_status":{"assembly_id":"parent","results":{"join":[{"original_id":[]}]}}
	}`
	body := url.Values{"transloadit": {payload}, "signature": {"57b060fb58e783f9323562a47e03f3dc4a553871"}}
	client := NewClient(Config{AuthKey: "test-key", AuthSecret: "test-secret"})
	info, err := client.ParseNotification(notificationRequest(body.Encode()), "")
	if err != nil {
		t.Fatal(err)
	}
	a, b := "a", "b"
	if len(info.Uploads) != 1 || !reflect.DeepEqual(info.Uploads[0].OriginalIDs, []*string{&a, nil}) ||
		info.Uploads[0].Cost == nil || *info.Uploads[0].Cost != 0 {
		t.Error("expected upload IDs and a known zero cost")
	}
	files := info.Results["merge"]
	if len(files) != 2 {
		t.Fatal("expected two results")
	}
	if f := files[0]; f.OriginalID != "a" || f.OriginalIDs != nil || f.Cost != nil {
		t.Error("expected a single source and unknown cost")
	}
	if f := files[1]; f.Name != "out" || f.OriginalID != "" || !reflect.DeepEqual(f.OriginalIDs, []*string{&a, nil, &b}) ||
		f.Cost == nil || *f.Cost != 0.125 {
		t.Error("expected ordered source IDs including null and fractional cost")
	}
	if p := info.ParentAssemblyStatus; p == nil || p.AssemblyID != "parent" || len(p.Results["join"]) != 1 ||
		!reflect.DeepEqual(p.Results["join"][0].OriginalIDs, []*string{}) {
		t.Error("expected an empty source array in the parent result")
	}
	data, err := json.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"original_id":"a"`, `"original_id":["a",null,"b"]`, `"original_id":[]`, `"cost":0.125`} {
		if !strings.Contains(string(data), field) {
			t.Errorf("missing %s after marshaling", field)
		}
	}
}

func TestParseNotificationRejectsInvalidInput(t *testing.T) {
	client := NewClient(Config{AuthKey: "test-key", AuthSecret: "test-secret"})
	payload := "transloadit=" + url.QueryEscape(notificationJSON)
	signature := "signature=" + notificationSHA1
	body := payload + "&" + signature
	malformed := "transloadit=" + url.QueryEscape(`{"access":"private-example"`)
	invalidID := "transloadit=" + url.QueryEscape(`{"ok":"ASSEMBLY_COMPLETED","uploads":[{"original_id":[1]}]}`)
	for _, tt := range []struct {
		name, body string
		headers    []string
		required   string
		want       string
	}{
		{"query only", "", nil, "", "field"},
		{"query signature", payload, nil, "", "field"},
		{"query payload", signature, nil, "", "field"},
		{"duplicate payload", body + "&" + payload, nil, "", "field"},
		{"duplicate signature", body + "&" + signature, nil, "", "field"},
		{"malformed form", body + "&bad=%zz", nil, "", "form"},
		{"changed whitespace", "transloadit=" + url.QueryEscape(strings.TrimSpace(notificationJSON)) + "&" + signature, nil, "", "signature"},
		{"invalid legacy", payload + "&signature=" + strings.ToUpper(notificationSHA1), []string{headerSHA256}, "sha256", "signature"},
		{"missing header", body, nil, "sha384", "signature"},
		{"wrong algorithm", body, []string{headerSHA256}, "sha384", "signature"},
		{"unknown algorithm", body, []string{"sha1:" + notificationSHA1}, "sha1", "signature"},
		{"incorrect digest", body, []string{headerSHA384[:len(headerSHA384)-2] + "00"}, "sha384", "signature"},
		{"invalid optional header", body, []string{"invalid"}, "", "signature"},
		{"duplicate header", body, []string{headerSHA256, headerSHA256}, "sha256", "signature"},
		{"signature before JSON", malformed + "&" + signature, nil, "", "signature"},
		{"signed malformed JSON", malformed + "&signature=87190d0088caa5692769f43fa9a6177232ccd7ab", nil, "", "status"},
		{"invalid source ID", invalidID + "&signature=89948c8810d876b1501b3a4ca710087f0ca198f3", nil, "", "status"},
		{"missing outcome", "transloadit=%7B%7D&signature=45b69307d5ca2b1a575b812ff4728043d69c5351", nil, "", "status"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := notificationRequest(tt.body, tt.headers...)
			r.URL.RawQuery = body // A valid query must never supply missing or invalid body fields.
			info, err := client.ParseNotification(r, tt.required)
			if info != nil || err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("expected a notification %s error", tt.want)
			}
			if strings.Contains(err.Error(), "test-secret") || strings.Contains(err.Error(), "private-example") {
				t.Error("notification error contained sensitive data")
			}
		})
	}
	r := notificationRequest(body)
	r.Method = http.MethodPut
	if _, err := client.ParseNotification(r, ""); err == nil {
		t.Fatal("accepted a non-POST notification")
	}
	r = notificationRequest(body)
	r.Header.Set("Content-Type", "application/json")
	if _, err := client.ParseNotification(r, ""); err == nil {
		t.Fatal("accepted the wrong content type")
	}
}

func TestListNotifications(t *testing.T) {
	t.Parallel()

	client := setup(t)
	_, err := client.ListNotifications(ctx, &ListOptions{
		PageSize: 3,
	})

	if err == nil {
		t.Fatal("expected an error but got nil")
	}

	if !strings.Contains(err.Error(), "no longer available") {
		t.Fatalf("unexpected error message: %v", err)
	}
}

func TestReplayNotification(t *testing.T) {
	t.Parallel()

	client := setup(t)

	// Create a Assembly to later replay its notifications
	assembly := NewAssembly()
	assembly.AddFile("image", "./fixtures/lol_cat.jpg")
	assembly.AddStep("resize", map[string]interface{}{
		"robot":  "/image/resize",
		"width":  75,
		"height": 75,
	})
	assembly.NotifyURL = "https://transloadit.com/notify-url/"

	info, err := client.StartAssembly(ctx, assembly)
	if err != nil {
		t.Fatal(err)
	}

	info, err = client.WaitForAssembly(ctx, info)
	if err != nil {
		t.Fatal(err)
	}

	// Test replay notification with custom notify URL
	if err = client.ReplayNotification(ctx, info.AssemblyID, "https://transloadit.com/custom-notify"); err != nil {
		t.Fatal(err)
	}
}
