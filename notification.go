package transloadit

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"strings"
	"time"
)

// NotificationList contains a list of notifications.
type NotificationList struct {
	Notifications []Notification `json:"items"`
	Count         int            `json:"count"`
}

// Notification contains details about a notification.
type Notification struct {
	ID           string    `json:"id"`
	AssemblyID   string    `json:"assembly_id"`
	AccountID    string    `json:"account_id"`
	URL          string    `json:"url"`
	ResponseCode int       `json:"response_code"`
	ResponseData string    `json:"response_data"`
	Duration     float32   `json:"duration"`
	Created      time.Time `json:"created"`
	Error        string    `json:"error"`
}

// NotificationStatus holds the Assembly fields from a verified notification.
type NotificationStatus struct {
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

	ClientAgent   string
	ClientIp      string
	ClientReferer string

	ParentAssemblyStatus *NotificationStatus            `json:"parent_assembly_status"`
	Uploads              []*NotificationFile            `json:"uploads"`
	Results              map[string][]*NotificationFile `json:"results"`

	// Warnings is omitted from JSON when nil or empty.
	Warnings []AssemblyWarning `json:"warnings,omitempty"`
}

// NotificationFile uses OriginalID for a single source and OriginalIDs for
// an array, preserving null entries as nil. A non-nil OriginalIDs takes
// precedence when marshaling. A nil Cost means unknown.
type NotificationFile struct {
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

	OriginalIDs []*string `json:"-"`
	Cost        *float64  `json:"cost"`
}

// Omit the JSON methods so only original_id needs special handling.
type notificationFileFields NotificationFile

func (f *NotificationFile) UnmarshalJSON(data []byte) error {
	v := struct {
		*notificationFileFields
		OriginalID json.RawMessage `json:"original_id"`
	}{notificationFileFields: (*notificationFileFields)(f)}
	if err := json.Unmarshal(data, &v); err != nil || len(v.OriginalID) == 0 {
		return err
	}
	if v.OriginalID[0] == '[' {
		f.OriginalID = ""
		return json.Unmarshal(v.OriginalID, &f.OriginalIDs)
	}
	f.OriginalIDs = nil
	return json.Unmarshal(v.OriginalID, &f.OriginalID)
}

func (f NotificationFile) MarshalJSON() ([]byte, error) {
	if f.OriginalIDs == nil {
		return json.Marshal(notificationFileFields(f))
	}
	return json.Marshal(struct {
		notificationFileFields
		OriginalIDs []*string `json:"original_id"`
	}{notificationFileFields(f), f.OriginalIDs})
}

// ParseNotification verifies an Assembly Notification with the client's Auth
// Secret and returns its status. It reads only the POST form body and signature
// header. Check the returned Ok or Error for the Assembly outcome.
// Set requiredAlgorithm from trusted configuration to "sha256" or "sha384" to
// require that Transloadit-Signature header. With "", the header is optional
// but still verified when present. The SHA-1 form signature is always required.
func (client *Client) ParseNotification(r *http.Request, requiredAlgorithm string) (*NotificationStatus, error) {
	if r == nil || r.Method != http.MethodPost {
		return nil, errors.New("transloadit: expected a notification POST")
	}
	// ParseForm otherwise also parses (and can reject) unrelated URL parameters.
	post := *r
	post.URL = nil
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/x-www-form-urlencoded" || post.ParseForm() != nil {
		return nil, errors.New("transloadit: invalid notification form")
	}
	payloads, signatures := post.PostForm["transloadit"], post.PostForm["signature"]
	if len(post.PostForm) != 2 || len(payloads) != 1 || payloads[0] == "" || len(signatures) != 1 {
		return nil, errors.New("transloadit: expected one transloadit and one signature field")
	}

	// Both signatures cover the exact decoded field, including JSON whitespace.
	payload := []byte(payloads[0])
	if client.config.AuthSecret == "" ||
		!hmac.Equal([]byte(signatures[0]), []byte(client.hexHMAC(sha1.New, payload))) ||
		!client.validNotificationHeader(r.Header.Values("Transloadit-Signature"), requiredAlgorithm, payload) {
		return nil, errors.New("transloadit: invalid notification signature")
	}

	var info NotificationStatus
	err = json.Unmarshal(payload, &info)
	if err != nil {
		// The message can be an object. Its text must not repeat the Auth Secret.
		err = decodeResponse(payload, &info)
		for status := &info; status != nil; status = status.ParentAssemblyStatus {
			status.Message = strings.Replace(status.Message, client.config.AuthSecret, "[redacted]", -1)
		}
	}
	// A status must report exactly one of ok or error.
	if err != nil || (info.Ok == "") == (info.Error == "") {
		return nil, errors.New("transloadit: invalid notification status")
	}
	return &info, nil
}

func (client *Client) validNotificationHeader(values []string, required string, payload []byte) bool {
	if len(values) == 0 {
		return required == ""
	}
	if len(values) != 1 {
		return false
	}
	parts := strings.SplitN(values[0], ":", 2)
	if len(parts) != 2 || (required != "" && parts[0] != required) {
		return false
	}
	var expected string
	switch parts[0] {
	case "sha256":
		expected = client.hexHMAC(sha256.New, payload)
	case "sha384":
		expected = client.hexHMAC(sha512.New384, payload)
	default:
		return false
	}
	return hmac.Equal([]byte(parts[1]), []byte(expected))
}

// ListNotifications will return a list containing all notifications matching
// the criteria defined using the ListOptions structure.
//
// Deprecated: As of December 2021, the List Notifications API endpoint from
// Transloadit has been removed. This function will now always return an error.
func (client *Client) ListNotifications(ctx context.Context, options *ListOptions) (list NotificationList, err error) {
	return list, errors.New("transloadit: listing assembly notifications is no longer available")
}

// ReplayNotification instructs the endpoint to replay the notification
// corresponding to the provided assembly ID.
// If notifyURL is not empty it will override the notify URL used in the
// assembly instructions.
func (client *Client) ReplayNotification(ctx context.Context, assemblyID string, notifyURL string) error {
	segment, err := pathSegment(assemblyID)
	if err != nil {
		return err
	}
	params := make(map[string]interface{})

	if notifyURL != "" {
		params["notify_url"] = notifyURL
	}

	return client.request(ctx, "POST", "assembly_notifications/"+segment+"/replay", params, nil)
}
