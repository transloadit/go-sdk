package transloadit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Assembly contains instructions used for starting assemblies.
type Assembly struct {
	// NotifiyURL specifies a URL to which a request will be sent once the
	// assembly finishes.
	// See https://transloadit.com/docs#notifications
	NotifyURL string
	// TemplateID specifies a optional template from which the encoding
	// instructions will be fetched.
	// See https://transloadit.com/docs/topics/templates/
	TemplateID string
	// Fields specifies additional key-value pairs that can be accessed by
	// Assembly Instructions to allow customizing steps on a per-assembly basis.
	// See https://transloadit.com/docs/topics/assembly-instructions/#assembly-variables
	Fields map[string]interface{}

	steps   map[string]map[string]interface{}
	readers []*upload
}

type upload struct {
	Field  string
	Name   string
	Reader io.ReadCloser
}

// AssemblyReplay contains instructions used for replaying assemblies.
type AssemblyReplay struct {
	// NotifiyURL specifies a URL to which a request will be sent once the
	// assembly finishes. This overwrites the notify url from the original
	// assembly instructions.
	// See https://transloadit.com/docs#notifications.
	NotifyURL string
	// ReparseTemplate specifies whether the template should be fetched again
	// before the assembly is replayed. This can be used if the template has
	// changed since the original assembly was created.
	ReparseTemplate bool

	assemblyURL string
	steps       map[string]map[string]interface{}
}

// AssemblyList contains a list of assemblies.
type AssemblyList struct {
	Assemblies []*AssemblyListItem `json:"items"`
	Count      int                 `json:"count"`
}

// AssemblyListItem contains reduced details about an assembly.
type AssemblyListItem struct {
	Ok    string `json:"ok"`
	Error string `json:"error"`

	AssemblyID        string     `json:"id"`
	AccountID         string     `json:"account_id"`
	TemplateID        string     `json:"template_id"`
	Instance          string     `json:"instance"`
	NotifyURL         string     `json:"notify_url"`
	RedirectURL       string     `json:"redirect_url"`
	ExecutionDuration float32    `json:"execution_duration"`
	ExecutionStart    *time.Time `json:"execution_start"`
	Created           time.Time  `json:"created"`
	Files             string     `json:"files"`
}

// AssemblyInfo contains details about an assemblies current status. Details
// about each value can be found at https://transloadit.com/docs/api-docs/#assembly-status-response
type AssemblyInfo struct {
	Ok      string `json:"ok"`
	Error   string `json:"error"`
	Message string `json:"message"`

	AssemblyID             string                 `json:"assembly_id"`
	ParentID               string                 `json:"parent_id"`
	AssemblyURL            string                 `json:"assembly_url"`
	AssemblySSLURL         string                 `json:"assembly_ssl_url"`
	Region                 string                 `json:"region,omitempty"`
	UpdateStreamURL        string                 `json:"update_stream_url,omitempty"`
	WebSocketURL           string                 `json:"websocket_url,omitempty"`
	BytesReceived          int                    `json:"bytes_received"`
	BytesExpected          Integer                `json:"bytes_expected"`
	StartDate              string                 `json:"start_date"`
	IsInfinite             bool                   `json:"is_infinite"`
	HasDupeJobs            bool                   `json:"has_dupe_jobs"`
	UploadDuration         float32                `json:"upload_duration"`
	NotifyURL              string                 `json:"notify_url"`
	NotifyStart            string                 `json:"notify_start"`
	NotifyStatus           string                 `json:"notify_status"`
	NotifyDuation          float32                `json:"notify_duration"`
	LastJobCompleted       string                 `json:"last_job_completed"`
	ExecutionDuration      float32                `json:"execution_duration"`
	ExecutionStart         string                 `json:"execution_start"`
	Created                string                 `json:"created"`
	Files                  string                 `json:"files"`
	Fields                 map[string]interface{} `json:"fields"`
	BytesUsage             int                    `json:"bytes_usage"`
	FilesToStoreOnS3       int                    `json:"files_to_store_on_s3"`
	QueuedFilesToStoreOnS3 int                    `json:"queued_files_to_store_on_s3"`
	ExecutingJobs          []string               `json:"executing_jobs"`
	StartedJobs            []string               `json:"started_jobs"`
	ParentAssemblyStatus   *AssemblyInfo          `json:"parent_assembly_status"`
	Uploads                []*FileInfo            `json:"uploads"`
	Results                map[string][]*FileInfo `json:"results"`
	Params                 string                 `json:"params"`

	// Optional diagnostics. Reason can be any JSON value and Cmd can be
	// a string or an array of arguments. A nil ExitCode means unknown.
	BuildID      string          `json:"build_id,omitempty"`
	Step         string          `json:"step,omitempty"`
	PreviousStep string          `json:"previousStep,omitempty"`
	Reason       json.RawMessage `json:"reason,omitempty"`
	Cmd          json.RawMessage `json:"cmd,omitempty"`
	Stdout       string          `json:"stdout,omitempty"`
	Stderr       string          `json:"stderr,omitempty"`
	ExitCode     *float64        `json:"exitCode,omitempty"`
	ExitSignal   string          `json:"exitSignal,omitempty"`

	// Since 7 March 2018, the user agent, IP and referer are no longer
	// stored by Transloadit (see https://transloadit.com/blog/2018/03/gdpr/)
	// Therefore, these properties will always hold empty strings.
	ClientAgent   string
	ClientIp      string
	ClientReferer string

	// Warnings is omitted from JSON when nil or empty.
	Warnings []AssemblyWarning `json:"warnings,omitempty"`
}

// AssemblyWarning describes a notice or warning about an Assembly.
// Level and Code may gain new values. Use Code to identify warnings
// without parsing Message. For empty or unknown codes, display Message.
type AssemblyWarning struct {
	Level   string `json:"level"`
	Code    string `json:"code,omitempty"`
	Message string `json:"msg"`

	// MediaTrimDurationSeconds is the plan limit in positive whole seconds.
	// Older notices omit it. A float64 reads 60, 60.0 and 6e1 equally and
	// represents every integer in the API's safe range exactly.
	MediaTrimDurationSeconds *float64        `json:"media_trim_duration_seconds,omitempty"`
	Action                   json.RawMessage `json:"action,omitempty"`
}

// FileInfo contains details about a file which was either uploaded or is the
// result of an executed assembly.
type FileInfo struct {
	ID               string                 `json:"id"`
	Name             string                 `json:"name"`
	Basename         string                 `json:"basename"`
	Ext              string                 `json:"ext"`
	Size             int                    `json:"size"`
	Mime             string                 `json:"mime"`
	Type             string                 `json:"type"`
	Field            string                 `json:"field"`
	Md5Hash          string                 `json:"md5hash"`
	OriginalMd5Hash  string                 `json:"original_md5hash"`
	OriginalID       string                 `json:"original_id"`
	OriginalBasename string                 `json:"original_basename"`
	URL              string                 `json:"url"`
	SSLURL           string                 `json:"ssl_url"`
	Meta             map[string]interface{} `json:"meta"`
	Cost             int                    `json:"cost"`
}

// Integer is a warpper around a normal int but has softer JSON parsing requirements.
// It can be used in situations where a JSON value is not always a number. Then parsing
// will not fail and a default value of 0 will be returned.
// For more details see: https://github.com/transloadit/go-sdk/issues/26
type Integer int

func (i *Integer) UnmarshalJSON(text []byte) error {
	// Try parsing as an integer and default to 0, if it fails.
	n, err := strconv.Atoi(string(text))
	if err != nil {
		*i = 0
	}

	*i = Integer(n)
	return nil
}

// NewAssembly will create a new Assembly struct which can be used to start
// an assembly using Client.StartAssembly.
func NewAssembly() Assembly {
	return Assembly{
		Fields:  make(map[string]interface{}),
		steps:   make(map[string]map[string]interface{}),
		readers: make([]*upload, 0),
	}
}

// AddReader will add the provided io.Reader to the list which will be uploaded
// once Client.StartAssembly is invoked. The corresponding field name can be
// used to reference the file in the assembly instructions.
func (assembly *Assembly) AddReader(fieldname, filename string, reader io.ReadCloser) {
	assembly.readers = append(assembly.readers, &upload{
		Field:  fieldname,
		Name:   filename,
		Reader: reader,
	})
}

// AddFile will open the provided file path and add it to the list which will be
// uploaded once Client.StartAssembly is invoked. The corresponding field name
// can be used to reference the file in the assembly instructions.
func (assembly *Assembly) AddFile(fieldname, filepath string) error {
	file, err := os.Open(filepath)
	if err != nil {
		return err
	}

	assembly.AddReader(fieldname, filepath, file)
	return nil
}

// AddStep will add the provided step to the assembly instructions. Details
// about possible values can be found at https://transloadit.com/docs/topics/assembly-instructions/
func (assembly *Assembly) AddStep(name string, details map[string]interface{}) {
	assembly.steps[name] = details
}

// StartAssembly will upload all provided files and instruct the endpoint to
// start executing it. The function will return after all uploads complete and
// the remote server received the instructions (or the provided context times
// out). It won't wait until the execution has finished and results are
// available, which can be achieved using WaitForAssembly.
//
// If the rate limit is reached, StartAssembly waits and tries again, up to
// Config.RateLimitRetries times. This is only possible if all files implement
// io.Seeker and can be rewound to their initial position, as files on disk can.
// All files get closed, also when an error is returned. A nil reader is an error.
//
// If the connection fails before the API answers, the Assembly may have started
// or not. StartAssembly never uploads again in this case. The error asks to check
// the Assembly status before starting another one. AssemblyInfo is only returned
// if the ID of the Assembly is known. Otherwise, look in your Assembly list.
//
// If the API refuses the Assembly, the error is a RequestError. AssemblyInfo is
// then also returned if the API sent the ID of an Assembly.
//
// When an error is returned you should also check AssemblyInfo.Error for more
// information about the error sent by the Transloadit API:
//
//	info, err := assembly.Upload()
//	if err != nil {
//		if info != nil && info.Error != "" {
//			// See info.Error
//		}
//		panic(err)
//	}
func (client *Client) StartAssembly(ctx context.Context, assembly Assembly) (*AssemblyInfo, error) {
	for _, reader := range assembly.readers {
		if reader.Reader == nil {
			assembly.closeFiles()
			return nil, fmt.Errorf("transloadit: the reader for field %q is nil", reader.Field)
		}
	}

	retries := client.config.RateLimitRetries
	var positions []int64
	if retries > 0 {
		var ok bool
		if positions, ok = assembly.filePositions(); !ok {
			retries = 0
		}
	}

	for ; retries > 0; retries-- {
		info, retryIn, written, err := client.uploadAssembly(ctx, &assembly, true)
		if written == nil {
			return nil, err
		}
		delay, ok := client.rateLimitDelay(ctx, err, retryIn)
		if !ok {
			assembly.closeFilesAfter(written)
			return info, err
		}
		if waitErr := assembly.waitForRetry(ctx, delay, written, positions, err); waitErr != nil {
			assembly.closeFilesAfter(written)
			if waitErr != err {
				info = nil // The status belongs to the refusal.
			}
			return info, waitErr
		}
	}

	info, _, _, err := client.uploadAssembly(ctx, &assembly, false)
	return info, err
}

// uploadAssembly makes one attempt to start the assembly. If keepFiles is true,
// the files stay open and the caller must close them after the returned
// bodyWrite is done. The bodyWrite is nil if the request can't be created. The
// files are always closed in this case.
func (client *Client) uploadAssembly(ctx context.Context, assembly *Assembly, keepFiles bool) (*AssemblyInfo, time.Duration, *bodyWrite, error) {
	req, written, err := assembly.makeRequest(ctx, client, keepFiles)
	if err != nil {
		assembly.closeFiles()
		return nil, 0, nil, fmt.Errorf("failed to create assembly request: %w", err)
	}
	// Ensures that the goroutine writing the body can't stay blocked.
	defer req.Body.Close()

	response := assemblyResponse{start: true}
	info := &response.AssemblyInfo
	// TODO: add context.Context
	if err = client.doRequest(req, &response); err != nil {
		return response.knownInfo(), response.retryIn, written, err
	}

	if info.Error != "" {
		return info, 0, written, fmt.Errorf("failed to create assembly: %s", info.Error)
	}

	// The API can respond before it received the entire body. The remainder of
	// the files is not sent in this case. Closing the body ends a pending write,
	// so the result is available as soon as the current read returns.
	req.Body.Close()
	select {
	case <-written.done:
		err = written.err
	case <-ctx.Done():
		err = ctx.Err()
	}
	if errors.Is(err, io.ErrClosedPipe) {
		return info, 0, written, errors.New("received a response before all files were uploaded")
	}
	return info, 0, written, err
}

// bodyWrite is the result of writing the entire request body, including the
// closing boundary. err must only be read after done is closed.
type bodyWrite struct {
	done chan struct{}
	err  error
}

func (assembly *Assembly) makeRequest(ctx context.Context, client *Client, keepFiles bool) (*http.Request, *bodyWrite, error) {
	// TODO: test with huge files
	// Without redirect=false, the API answers with a redirect instead of the status
	// if the Assembly Instructions or the Template contain a redirect_url.
	url := client.config.Endpoint + "/assemblies?redirect=false"
	bodyReader, bodyWriter := io.Pipe()
	multiWriter := multipart.NewWriter(bodyWriter)

	options := make(map[string]interface{})

	if len(assembly.steps) != 0 {
		options["steps"] = assembly.steps
	}

	if len(assembly.Fields) != 0 {
		options["fields"] = assembly.Fields
	}

	if assembly.TemplateID != "" {
		options["template_id"] = assembly.TemplateID
	}

	if assembly.NotifyURL != "" {
		options["notify_url"] = assembly.NotifyURL
	}

	params, signature, err := client.sign(options)
	if err != nil {
		return nil, nil, fmt.Errorf("unable to create upload request: %s", err)
	}

	// Create HTTP request
	req, err := http.NewRequest("POST", url, bodyReader)
	if err != nil {
		return nil, nil, fmt.Errorf("unable to create upload request: %w", hideURL(err))
	}

	req = req.WithContext(ctx)
	req.Header.Set("Content-Type", multiWriter.FormDataContentType())

	written := &bodyWrite{done: make(chan struct{})}

	// All writes to the multipart.Writer multiWriter _must_ happen inside this
	// goroutine because the writer is connected to the HTTP requst using an
	// in-memory pipe. Therefore a write to the multipart.Writer will block until
	// a corresponding read is happening from the HTTP request. The gist is that
	// the writes and reads must not occur sequentially but in parallel.
	go func() {
		err := assembly.writeBody(multiWriter, params, signature, keepFiles)
		if err == nil {
			err = multiWriter.Close()
		}
		written.err = err
		close(written.done)
		// A non-nil error aborts the HTTP request, so the server can't mistake
		// the body for a complete one.
		bodyWriter.CloseWithError(err)
	}()

	return req, written, nil
}

// writeBody writes the fields and files, but not the closing boundary. It
// closes all files, even if an error occurs, unless keepFiles is true.
func (assembly *Assembly) writeBody(multiWriter *multipart.Writer, params, signature string, keepFiles bool) error {
	if !keepFiles {
		defer assembly.closeFiles()
	}

	// Add additional keys and values
	if err := multiWriter.WriteField("params", params); err != nil {
		return fmt.Errorf("unable to write params field: %w", err)
	}
	if err := multiWriter.WriteField("signature", signature); err != nil {
		return fmt.Errorf("unable to write signature field: %w", err)
	}

	// Add files to upload
	for _, reader := range assembly.readers {
		part, err := multiWriter.CreateFormFile(reader.Field, reader.Name)
		if err != nil {
			return fmt.Errorf("unable to create form field: %w", err)
		}

		if _, err := io.Copy(part, reader.Reader); err != nil {
			return fmt.Errorf("unable to upload file %q: %w", reader.Name, err)
		}
	}

	return nil
}

var (
	transloaditAssemblyURL = regexp.MustCompile(`\Ahttps?://api2(?:[-.]([a-z0-9-]+))?\.transloadit\.com(/assemblies/[a-z0-9]{32})\z`)
	assemblyPath           = regexp.MustCompile(`\A/assemblies/[a-z0-9]{32}\z`)
)

// checkAssemblyURL returns the address to use for an Assembly URL. It accepts
// Assemblies on Transloadit's API hosts, always using HTTPS, and on the scheme,
// host and port of the configured endpoint, with or without its base path.
func (client *Client) checkAssemblyURL(assemblyURL string) (string, error) {
	if match := transloaditAssemblyURL.FindStringSubmatch(assemblyURL); match != nil {
		host := "api2"
		if name := match[1]; name != "" {
			// The certificate covers api2-<name>, but not api2.<name>.
			host += "-" + name
		}
		return "https://" + host + ".transloadit.com" + match[2], nil
	}

	endpoint, err := url.Parse(client.config.Endpoint)
	if err == nil && endpoint.Scheme != "" && endpoint.Host != "" {
		origin := endpoint.Scheme + "://" + endpoint.Host
		for _, base := range []string{origin, origin + strings.TrimRight(endpoint.EscapedPath(), "/")} {
			path := strings.TrimPrefix(assemblyURL, base)
			if path != assemblyURL && assemblyPath.MatchString(path) {
				return base + path, nil
			}
		}
	}

	return "", errors.New("transloadit: invalid Assembly URL")
}

// assemblyRequest sends a request to a checked Assembly URL, followed by the
// given suffix.
func (client *Client) assemblyRequest(ctx context.Context, method string, assemblyURL string, suffix string, content map[string]interface{}, result interface{}) error {
	checkedURL, err := client.checkAssemblyURL(assemblyURL)
	if err != nil {
		return err
	}

	return client.request(ctx, method, checkedURL+suffix, content, result)
}

// GetAssembly fetches the full assembly status from the provided URL.
// The assembly URL must be absolute, for example:
// https://api2-amberly.transloadit.com/assemblies/15a6b3701d3811e78d7bfba4db1b053e
func (client *Client) GetAssembly(ctx context.Context, assemblyURL string) (*AssemblyInfo, error) {
	var info AssemblyInfo
	err := client.assemblyRequest(ctx, "GET", assemblyURL, "", nil, &info)

	return &info, err
}

// CancelAssembly cancels an assembly which will result in all corresponding
// uploads and encoding jobs to be aborted. Finally, the updated assembly
// information after the cancellation will be returned.
// The assembly URL must be absolute, for example:
// https://api2-amberly.transloadit.com/assemblies/15a6b3701d3811e78d7bfba4db1b053e
func (client *Client) CancelAssembly(ctx context.Context, assemblyURL string) (*AssemblyInfo, error) {
	var info AssemblyInfo
	err := client.assemblyRequest(ctx, "DELETE", assemblyURL, "", nil, &info)

	return &info, err
}

// NewAssemblyReplay will create a new AssemblyReplay struct which can be used
// to replay an assemblie's execution using Client.StartAssemblyReplay.
// The assembly URL must be absolute, for example:
// https://api2-amberly.transloadit.com/assemblies/15a6b3701d3811e78d7bfba4db1b053e
func NewAssemblyReplay(assemblyURL string) AssemblyReplay {
	return AssemblyReplay{
		steps:       make(map[string]map[string]interface{}),
		assemblyURL: assemblyURL,
	}
}

// AddStep will add the provided step to the new assembly instructions. When the
// assembly is replayed, those new steps will be used instead of the original
// ones. Details about possible values can be found at
// https://transloadit.com/docs/topics/assembly-instructions/.
func (assembly *AssemblyReplay) AddStep(name string, details map[string]interface{}) {
	assembly.steps[name] = details
}

// StartAssemblyReplay will instruct the endpoint to replay the entire assembly
// execution. If the rate limit is reached, it waits and tries again, up to
// Config.RateLimitRetries times. If the connection fails before the API answers,
// it does not try again and returns the same error as StartAssembly.
//
// If the API refuses the replay, AssemblyInfo is also returned if the API sent an
// ID. This can be the ID of the original Assembly.
func (client *Client) StartAssemblyReplay(ctx context.Context, assembly AssemblyReplay) (*AssemblyInfo, error) {
	options := map[string]interface{}{
		"steps": assembly.steps,
	}

	if assembly.ReparseTemplate {
		options["reparse_template"] = 1
	}

	if assembly.NotifyURL != "" {
		options["notify_url"] = assembly.NotifyURL
	}

	response := assemblyResponse{start: true}
	info := &response.AssemblyInfo
	for retries := client.config.RateLimitRetries; ; retries-- {
		err := client.assemblyRequest(ctx, "POST", assembly.assemblyURL, "/replay", options, &response)
		if err == nil {
			break
		}
		if retries <= 0 {
			return response.knownInfo(), err
		}
		delay, ok := client.rateLimitDelay(ctx, err, response.retryIn)
		if !ok {
			return response.knownInfo(), err
		}
		if err := sleep(ctx, delay); err != nil {
			return nil, err
		}
	}

	if info.Error != "" {
		return info, fmt.Errorf("failed to start assembly replay: %s", info.Error)
	}

	return info, nil
}

// ListAssemblies will fetch all assemblies matching the provided criteria.
func (client *Client) ListAssemblies(ctx context.Context, options *ListOptions) (AssemblyList, error) {
	var assemblies AssemblyList
	err := client.listRequest(ctx, "assemblies", options, &assemblies)

	return assemblies, err
}
