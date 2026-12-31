package transloadit

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

var assemblyURL string

func TestAssemblyInfoStatus(t *testing.T) {
	const status = `{
		"error":"USER_COMMAND_ERROR", "region":"eu-west-1",
		"update_stream_url":"https://example.test/events", "websocket_url":"https://example.test/ws",
		"build_id":"build-1", "step":"encode", "previousStep":"upload",
		"reason":{"detail":"failed"}, "cmd":["encode",2],
		"stdout":"output", "stderr":"diagnostic", "exitCode":0, "exitSignal":null
	}`
	var info AssemblyInfo
	if err := json.Unmarshal([]byte(status), &info); err != nil {
		t.Fatal(err)
	}
	if info.Region != "eu-west-1" || info.UpdateStreamURL != "https://example.test/events" || info.WebSocketURL != "https://example.test/ws" {
		t.Error("missing region or stream URLs")
	}
	if info.BuildID != "build-1" || info.Step != "encode" || info.PreviousStep != "upload" ||
		string(info.Reason) != `{"detail":"failed"}` || string(info.Cmd) != `["encode",2]` ||
		info.Stdout != "output" || info.Stderr != "diagnostic" || info.ExitCode == nil || *info.ExitCode != 0 {
		t.Error("incorrect command diagnostics")
	}
	const stopped = `{"exitCode":null,"exitSignal":"SIGTERM","cmd":"encode","reason":"stopped"}`
	if err := json.Unmarshal([]byte(stopped), &info); err != nil {
		t.Fatal(err)
	}
	if info.ExitCode != nil || info.ExitSignal != "SIGTERM" || string(info.Cmd) != `"encode"` || string(info.Reason) != `"stopped"` {
		t.Error("incorrect diagnostics for termination by signal")
	}
}

func TestAssemblyInfoLegacyKeys(t *testing.T) {
	var info AssemblyInfo
	if err := json.Unmarshal([]byte(`{"client_agent":null,"client_ip":null,"client_referer":null}`), &info); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"ClientAgent", "ClientIp", "ClientReferer"} {
		if string(fields[key]) != `""` {
			t.Errorf("legacy key %s changed", key)
		}
	}
	for _, key := range []string{"client_agent", "client_ip", "client_referer", "exitCode"} {
		if _, ok := fields[key]; ok {
			t.Errorf("unexpected key %s", key)
		}
	}
}

func TestStartAssembly_Success(t *testing.T) {
	client := setup(t)
	assembly := NewAssembly()

	file, err := os.Open("./fixtures/lol_cat.jpg")
	if err != nil {
		t.Fatal(err)
	}

	assembly.AddReader("image", "lol_cat.jpg", file)
	assembly.AddFile("image2", "./fixtures/mona_lisa.jpg")

	assembly.AddStep("resize", map[string]interface{}{
		"robot":             "/image/resize",
		"width":             75,
		"height":            75,
		"resize_strategy":   "pad",
		"background":        "#000000",
		"imagemagick_stack": "v3.0.0",
	})

	assembly.NotifyURL = "https://example.com/"
	assembly.Fields["string_test"] = "foo"
	assembly.Fields["number_test"] = 100

	info, err := client.StartAssembly(ctx, assembly)
	if err != nil {
		t.Fatal(err)
	}

	if info.AssemblyID == "" {
		t.Fatal("response doesn't contain assembly_id")
	}

	if info.NotifyURL != "https://example.com/" {
		t.Fatal("wrong notify url")
	}

	if info.Fields["string_test"] != "foo" {
		t.Fatal("wrong field string_test")
	}

	// Go's JSON package parses numbers as a float by default, so we
	// need 100 to be a float for comparison.
	if info.Fields["number_test"] != float64(100) {
		t.Fatal("wrong field number_test")
	}

	if len(info.Uploads) != 2 {
		t.Fatal("wrong number of uploads")
	}

	if info.Uploads[0].Name == "lol_cat.jpg" {
		if info.Uploads[0].Field != "image" {
			t.Fatal("wrong field name")
		}
	} else if info.Uploads[1].Name == "lol_cat.jpg" {
		if info.Uploads[1].Field != "image" {
			t.Fatal("wrong field name")
		}
	} else {
		t.Fatal("lol_cat.jpg not found in uploads")
	}

	assemblyURL = info.AssemblyURL
}

func TestGetAssembly(t *testing.T) {
	client := setup(t)
	assembly, err := client.GetAssembly(ctx, assemblyURL)
	if err != nil {
		t.Fatal(err)
	}

	if assembly.AssemblyID == "" {
		t.Fatal("assembly id not contained")
	}

	if assembly.AssemblyURL != assemblyURL {
		t.Fatal("assembly urls don't match")
	}
}

func TestStartAssembly_Failure(t *testing.T) {
	t.Parallel()

	config := DefaultConfig
	config.AuthKey = "does not exist"
	config.AuthSecret = "does not matter"

	client := NewClient(config)

	assembly := NewAssembly()

	file, err := os.Open("./fixtures/lol_cat.jpg")
	if err != nil {
		t.Fatal(err)
	}

	assembly.AddReader("image", "lol_cat.jpg", file)

	assembly.AddStep("resize", map[string]interface{}{
		"robot":             "/image/resize",
		"width":             75,
		"height":            75,
		"resize_strategy":   "pad",
		"background":        "#000000",
		"imagemagick_stack": "v3.0.0",
	})

	_, err = client.StartAssembly(ctx, assembly)
	reqErr := err.(RequestError)
	if reqErr.Code != "GET_ACCOUNT_UNKNOWN_AUTH_KEY" {
		t.Fatal("wrong error code in response")
	}
	if reqErr.Message == "" {
		t.Fatal("error message should not be empty")
	}
}

func TestStartAssembly_Template(t *testing.T) {
	setupTemplates(t)
	// Delete Template
	defer tearDownTemplate(t)
	client := setup(t)
	assembly := NewAssembly()

	assembly.TemplateID = templateIDOptimizeResize

	info, err := client.StartAssembly(ctx, assembly)
	if err != nil {
		t.Fatal(err)
	}

	if info.AssemblyID == "" {
		t.Fatalf("response doesn't contain assembly_id. %s", info.Error)
	}

	if !strings.Contains(info.Params, templateIDOptimizeResize) {
		t.Fatal("template id not as parameter submitted")
	}
}

func TestStartAssembly_TemplateWithRedirectURL(t *testing.T) {
	t.Parallel()
	client := setup(t)

	template := NewTemplate()
	template.Name = generateTemplateName()
	template.AddStep("optimize", map[string]interface{}{
		"robot": "/image/optimize",
		"use":   ":original",
	})
	template.Content.AdditionalProperties["redirect_url"] = "https://example.com/"
	id, err := client.CreateTemplate(ctx, template)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := client.DeleteTemplate(ctx, id); err != nil {
			t.Errorf("error deleting template %s: %s", id, err)
		}
	}()

	assembly := NewAssembly()
	assembly.TemplateID = id
	info, err := client.StartAssembly(ctx, assembly)
	if err != nil {
		t.Fatal(err)
	}
	if info.AssemblyID == "" {
		t.Fatal("response doesn't contain assembly_id")
	}
}

func TestStartAssemblyReplay(t *testing.T) {
	t.Parallel()

	client := setup(t)
	assembly := NewAssemblyReplay(assemblyURL)

	assembly.NotifyURL = "https://example.com/"
	assembly.ReparseTemplate = true

	assembly.AddStep("convert", map[string]interface{}{
		"robot": "/html/convert",
		"url":   "https://transloadit.com/",
	})

	info, err := client.StartAssemblyReplay(ctx, assembly)
	if err != nil {
		t.Fatal(err)
	}

	if info.Ok != "ASSEMBLY_REPLAYING" {
		t.Fatal("wrong status code returned")
	}

	if info.NotifyURL != "https://example.com/" {
		t.Fatal("wrong notify url")
	}
}

func TestCancelAssembly(t *testing.T) {
	t.Parallel()

	client := setup(t)
	assembly := NewAssembly()

	assembly.AddStep("convert", map[string]interface{}{
		"robot": "/html/convert",
		"url":   "https://transloadit.com/",
	})

	info, err := client.StartAssembly(ctx, assembly)
	if err != nil {
		t.Fatal(err)
	}

	if info.AssemblyURL == "" {
		t.Fatal("response doesn't contain assembly_url")
	}

	info, err = client.CancelAssembly(ctx, info.AssemblyURL)
	if err != nil {
		t.Fatal(err)
	}

	if info.Ok != "ASSEMBLY_CANCELED" {
		t.Fatal("incorrect assembly status")
	}
}

func TestListAssemblies(t *testing.T) {
	t.Parallel()

	client := setup(t)

	assemblies, err := client.ListAssemblies(ctx, &ListOptions{
		PageSize: 3,
	})
	if err != nil {
		t.Fatal(err)
	}

	if len(assemblies.Assemblies) < 3 {
		t.Fatal("wrong number of assemblies")
	}

	if assemblies.Count == 0 {
		t.Fatal("wrong count")
	}

	if assemblies.Assemblies[0].AssemblyID == "" {
		t.Fatal("wrong template name")
	}
}

func TestInteger_MarshalJSON(t *testing.T) {
	var info AssemblyInfo
	err := json.Unmarshal([]byte(`{"bytes_expected":55}`), &info)
	if err != nil {
		t.Fatal(err)
	}

	if info.BytesExpected != 55 {
		t.Fatal("wrong integer parsed")
	}

	err = json.Unmarshal([]byte(`{"bytes_expected":null}`), &info)
	if err != nil {
		t.Fatal(err)
	}

	if info.BytesExpected != 0 {
		t.Fatal("wrong default value for null")
	}

	err = json.Unmarshal([]byte(`{"bytes_expected":""}`), &info)
	if err != nil {
		t.Fatal(err)
	}

	if info.BytesExpected != 0 {
		t.Fatal("wrong default value for string")
	}
}
