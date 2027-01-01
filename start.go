package transloadit

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

var apiErrorCode = regexp.MustCompile(`\A[A-Z][A-Z0-9_]*\z`)

// doStart sends a request that starts an Assembly. It must never be sent again
// without an answer, because that could start, and bill, a second Assembly. A
// server can close an idle connection at the moment when it is used again, so the
// request gets a new connection.
func (client *Client) doStart(req *http.Request, response *assemblyResponse) error {
	// With GetBody, net/http can repeat a request that the server received.
	req.GetBody = nil
	response.AssemblyInfo = AssemblyInfo{} // It can be from an earlier attempt.
	body := &startBody{ReadCloser: req.Body}
	req.Body = body

	err := client.send(req, response, newConnectionTransport(client.httpClient.Transport))
	if err == nil && response.Error == "" && (response.Ok == "" || response.AssemblyID == "") {
		err = errors.New("the API answered without an Assembly status")
	}
	if err == nil || body.keepsError(err) {
		return err
	}
	// An error without a code of the API is from something in between, like a proxy.
	if reqErr, ok := err.(RequestError); ok && apiErrorCode.MatchString(reqErr.Code) {
		return err
	}

	hint := ""
	if response.AssemblyID == "" {
		hint = " (its ID is unknown, so look in your Assembly list)"
	}
	return fmt.Errorf("the upload may or may not have reached us — check the Assembly status before starting another%s: %w", hint, err)
}

// refusalInfo returns the status in the body of an error. An Assembly can exist
// although the API refused to start it. The Auth Secret is removed from all fields.
func (client *Client) refusalInfo(body []byte) AssemblyInfo {
	var info AssemblyInfo
	text, err := plainJSON(body)
	if err != nil {
		return info
	}
	secret, err := json.Marshal(client.config.AuthSecret)
	if err != nil {
		return info
	}
	plainSecret, err := plainJSON(secret)
	if err != nil {
		return info
	}
	plainSecret = plainSecret[1 : len(plainSecret)-1] // Without the quotes.
	// If a field has the wrong type, the others are still useful.
	_ = decodeResponse([]byte(strings.Replace(text, plainSecret, "[redacted]", -1)), &info)
	return info
}

// knownInfo returns the status after an error, or nil if it does not even tell
// which Assembly it belongs to.
func (response *assemblyResponse) knownInfo() *AssemblyInfo {
	if response.AssemblyID == "" {
		return nil
	}
	return &response.AssemblyInfo
}

// newConnectionTransport returns a copy of the transport that opens a connection
// for every request and closes it afterwards. Another type than *http.Transport
// can't be copied and is returned as it is. MaxConnsPerHost does not limit how
// many Assemblies start at the same time, because every copy counts on its own.
func newConnectionTransport(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	original, ok := base.(*http.Transport)
	if !ok {
		return base
	}
	transport := original.Clone()
	transport.DisableKeepAlives = true
	// If a request is canceled while it connects, net/http still opens the HTTP/2
	// connection and only closes it after this time.
	transport.IdleConnTimeout = 5 * time.Second
	// HTTP/2 must be set up again. The function of golang.org/x/net/http2 uses the
	// connections of the original. Without one, the copy can offer HTTP/2 to the
	// server without supporting it. Clone made it safe to read this field.
	if _, ok := original.TLSNextProto["h2"]; ok {
		transport.TLSNextProto = nil
		transport.ForceAttemptHTTP2 = true
	}
	return transport
}

// startBody is the body of a request that starts an Assembly. It records whether
// any of it can have been sent.
type startBody struct {
	io.ReadCloser

	mutex sync.Mutex
	read  bool
	err   error // Why the files can't be read.
}

func (body *startBody) Read(p []byte) (int, error) {
	n, err := body.ReadCloser.Read(p)
	body.mutex.Lock()
	defer body.mutex.Unlock()
	if n > 0 {
		body.read = true
	}
	// A request that ended closes the pipe of the body.
	if err != nil && err != io.EOF && err != io.ErrClosedPipe {
		body.err = err
	}
	return n, err
}

// keepsError reports whether err does not leave open if the API got the request:
// nothing of the body was read, or the SDK aborted it because of a file.
func (body *startBody) keepsError(err error) bool {
	body.mutex.Lock()
	defer body.mutex.Unlock()
	return !body.read || body.err != nil && errors.Is(err, body.err)
}
