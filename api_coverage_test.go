//go:build apicoverage
// +build apicoverage

// This check compares the requests the SDK really sends with the public API
// document. See "Contributing" in README.md for how to run it.
package transloadit_test

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"io/ioutil"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	transloadit "github.com/transloadit/go-sdk"
)

const (
	coverageBaseline = "fixtures/api_coverage.txt"
	coverageServer   = "https://api2.transloadit.com"
	coverageID       = "0123456789abcdef0123456789abcdef"
	coverageAssembly = coverageServer + "/assemblies/" + coverageID
	resumablePath    = "/resumable/files"
)

// supportedPath accepts segments that are either text or one parameter.
var supportedPath = regexp.MustCompile(`^(/([^{}/]*|\{[^{}/]+\}))+$`)

var updateCoverage = flag.Bool("update", false, "rewrite "+coverageBaseline)

// coverageSamples holds valid arguments, after the context, for each Client
// method that sends requests. The check calls the method by its name here.
var coverageSamples = map[string][]interface{}{
	"Client.CancelAssembly":           {coverageAssembly},
	"Client.CreateBearerToken":        {transloadit.BearerTokenOptions{}},
	"Client.CreateTemplate":           {transloadit.NewTemplate()},
	"Client.CreateTemplateCredential": {transloadit.NewTemplateCredential()},
	"Client.DeleteTemplate":           {coverageID},
	"Client.DeleteTemplateCredential": {coverageID},
	"Client.GetAssembly":              {coverageAssembly},
	"Client.GetTemplate":              {coverageID},
	"Client.GetTemplateCredential":    {coverageID},
	"Client.ListAssemblies":           {&transloadit.ListOptions{}},
	"Client.ListTemplateCredential":   {&transloadit.ListOptions{}},
	"Client.ListTemplates":            {&transloadit.ListOptions{}},
	"Client.ReplayNotification":       {coverageID, "https://example.com/notify"},
	"Client.StartAssembly":            {transloadit.NewAssembly()},
	"Client.StartAssemblyReplay":      {transloadit.NewAssemblyReplay(coverageAssembly)},
	"Client.UpdateTemplate":           {coverageID, transloadit.NewTemplate()},
	"Client.UpdateTemplateCredential": {coverageID, transloadit.NewTemplateCredential()},
	"Client.WaitForAssembly":          {&transloadit.AssemblyInfo{AssemblySSLURL: coverageAssembly}},
}

// sendsNoRequest lists, by reason, the public functions that need no sample.
var sendsNoRequest = map[string][]string{
	"constructor":                       {"NewAssembly", "NewAssemblyReplay", "NewClient", "NewTemplate", "NewTemplateCredential"},
	"collects input for a request":      {"Assembly.AddFile", "Assembly.AddReader", "Assembly.AddStep", "AssemblyReplay.AddStep", "Template.AddStep"},
	"JSON encoding":                     {"NotificationFile.MarshalJSON", "Template.MarshalJSON", "TemplateContent.MarshalJSON"},
	"JSON decoding":                     {"Integer.UnmarshalJSON", "NotificationFile.UnmarshalJSON", "Template.UnmarshalJSON", "TemplateContent.UnmarshalJSON"},
	"formats an error":                  {"RequestError.Error"},
	"signs a URL locally":               {"Client.CreateSignedSmartCDNUrl"},
	"verifies an incoming request":      {"Client.ParseNotification"},
	"deprecated, only returns an error": {"Client.ListNotifications"},
}

type apiOperation struct{ id, method, path string }

func TestAPICoverage(t *testing.T) {
	operations := loadOperations(t)
	public := publicFunctions(t)
	unlisted := publicFunctions(t) // A copy to cross off.
	for _, names := range sendsNoRequest {
		for _, name := range names {
			if !public[name] {
				t.Errorf("%s no longer exists: remove it from sendsNoRequest", name)
			}
			delete(unlisted, name)
		}
	}
	for name := range unlisted {
		if _, ok := coverageSamples[name]; !ok {
			t.Errorf("%s has no recorded call: add it to coverageSamples or sendsNoRequest", name)
		}
	}

	callers := map[string][]string{} // Operation ID to SDK methods.
	var baseline []string
	for name, args := range coverageSamples {
		if !public[name] {
			t.Errorf("%s no longer exists: remove it from coverageSamples", name)
			continue
		}
		for _, request := range recordRequests(t, name, args) {
			if id := matchOperation(operations, request); id != "" {
				callers[id] = append(callers[id], name)
			} else {
				baseline = append(baseline, fmt.Sprintf("outside %s %s (%s)", request.method, request.path, name))
			}
		}
	}
	if t.Failed() {
		return
	}

	for _, op := range operations {
		line := "supported " + op.id
		if op.path == resumablePath || strings.HasPrefix(op.path, resumablePath+"/") {
			line = "resumable " + op.id // The SDK has no tus library: it uploads with multipart.
		} else if len(callers[op.id]) == 0 {
			line = "missing " + op.id
		}
		if len(callers[op.id]) > 0 {
			sort.Strings(callers[op.id])
			line += " <- " + strings.Join(callers[op.id], ", ")
		}
		baseline = append(baseline, line)
	}
	sort.Strings(baseline)
	for _, kind := range []string{"missing", "outside", "resumable", "supported"} {
		t.Logf("%s: %d", kind, strings.Count("\n"+strings.Join(baseline, "\n"), "\n"+kind+" "))
	}
	t.Logf("\n%s", strings.Join(baseline, "\n"))

	if *updateCoverage {
		if err := ioutil.WriteFile(coverageBaseline, []byte(strings.Join(baseline, "\n")+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		return
	}
	compareBaseline(t, baseline)
}

func compareBaseline(t *testing.T, want []string) {
	content, err := ioutil.ReadFile(coverageBaseline)
	if err != nil {
		t.Fatal(err)
	}
	report := func(action string, lines, other []string) {
		for _, line := range lines {
			if line != "" && !strings.Contains("\n"+strings.Join(other, "\n")+"\n", "\n"+line+"\n") {
				t.Errorf("%s this line in %s, or run `make update-api-coverage`: %s", action, coverageBaseline, line)
			}
		}
	}
	have := strings.Split(strings.ReplaceAll(string(content), "\r\n", "\n"), "\n")
	report("add", want, have)
	report("remove", have, want)
}

// loadOperations reads the API document, sorted by path and method.
func loadOperations(t *testing.T) (operations []apiOperation) {
	var source io.Reader
	if path := os.Getenv("TRANSLOADIT_OPENAPI"); path != "" {
		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		source = file
	} else {
		res, err := (&http.Client{Timeout: 30 * time.Second}).Get(coverageServer + "/openapi.json")
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		source = res.Body
		if res.StatusCode != http.StatusOK {
			t.Fatalf("downloading the API document: %s", res.Status)
		}
	}

	var document struct {
		Paths map[string]map[string]json.RawMessage
	}
	if err := json.NewDecoder(source).Decode(&document); err != nil {
		t.Fatal(err)
	}
	for path, item := range document.Paths {
		if _, ok := item["$ref"]; ok || !supportedPath.MatchString(path) {
			t.Fatalf("this check does not support path %s: it uses $ref or mixes text and a parameter in one segment", path)
		}
		for key, raw := range item {
			if !strings.Contains(" get put post delete options head patch trace ", " "+key+" ") {
				continue // Such as "parameters" or "summary".
			}
			var operation struct{ OperationID string }
			if err := json.Unmarshal(raw, &operation); err != nil || operation.OperationID == "" {
				t.Fatalf("%s %s has no valid operationId: %v", key, path, err)
			}
			operations = append(operations, apiOperation{operation.OperationID, strings.ToUpper(key), path})
		}
	}
	if len(operations) == 0 {
		t.Fatal("the API document has no operations")
	}
	sort.Slice(operations, func(i, j int) bool {
		a, b := operations[i], operations[j]
		return a.path+" "+a.method < b.path+" "+b.method
	})
	return operations
}

// publicFunctions parses the source because reflection can only list methods
// of types it is given. It cannot find new types or package-level functions.
func publicFunctions(t *testing.T) map[string]bool {
	files, _ := filepath.Glob("*.go") // Only fails for a bad pattern.
	public := map[string]bool{}
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.IsExported() {
				name := fn.Name.Name
				if fn.Recv != nil {
					name = strings.TrimPrefix(types.ExprString(fn.Recv.List[0].Type), "*") + "." + name
				}
				public[name] = true
			}
		}
	}
	return public
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// recordRequests calls a Client method while a fake default transport answers
// every request, so nothing reaches the network.
func recordRequests(t *testing.T, name string, args []interface{}) (requests []apiOperation) {
	original := http.DefaultTransport
	defer func() { http.DefaultTransport = original }()
	http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Body != nil {
			defer req.Body.Close()
			io.Copy(ioutil.Discard, req.Body)
		}
		// A request to another host keeps its host and so matches no path.
		path := strings.TrimPrefix(req.URL.Scheme+"://"+req.URL.Host+req.URL.EscapedPath(), coverageServer)
		requests = append(requests, apiOperation{method: req.Method, path: path})
		body := `{"ok":"ASSEMBLY_COMPLETED","access_token":"fake","token_type":"Bearer","expires_in":1,"scope":"fake"}`
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: ioutil.NopCloser(strings.NewReader(body)), Request: req}, nil
	})

	client := transloadit.NewClient(transloadit.Config{Endpoint: coverageServer, AuthKey: "fake-key", AuthSecret: "fake-secret"})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	values := []reflect.Value{reflect.ValueOf(ctx)}
	for _, arg := range args {
		values = append(values, reflect.ValueOf(arg))
	}
	results := reflect.ValueOf(&client).MethodByName(strings.TrimPrefix(name, "Client.")).Call(values)
	if err, ok := results[len(results)-1].Interface().(error); ok {
		t.Errorf("%s failed with its sample arguments: %s", name, err)
	}
	if len(requests) == 0 {
		t.Errorf("%s sent no request", name)
	}
	return requests
}

// matchOperation returns the ID of the documented operation, or "". A literal
// path wins because "{" sorts after letters: the first matching path is final.
func matchOperation(operations []apiOperation, request apiOperation) string {
	matched := ""
	for _, op := range operations {
		if matched == "" && matchPath(op.path, request.path) {
			matched = op.path
		}
		if op.path == matched && op.method == request.method {
			return op.id
		}
	}
	return ""
}

func matchPath(template, path string) bool {
	want, have := strings.Split(template, "/"), strings.Split(path, "/")
	if len(want) != len(have) {
		return false
	}
	for i := range want {
		if want[i] != have[i] && (have[i] == "" || !strings.HasPrefix(want[i], "{")) {
			return false
		}
	}
	return true
}
