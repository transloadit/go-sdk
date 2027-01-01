// Package transloadit provides a client to interact with the Transloadt API.
package transloadit

import (
	"bytes"
	"context"
	"crypto/hmac"
	cryptorand "crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/ioutil"
	"math/rand"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
)

// Config defines the configuration options for a client.
type Config struct {
	AuthKey    string
	AuthSecret string
	Endpoint   string

	// ClientName optionally identifies software that is built on this SDK, for
	// example "my-tool:1.2.3". It is sent before the SDK version in the
	// Transloadit-Client header.
	ClientName string

	// RateLimitRetries is how many times StartAssembly and StartAssemblyReplay
	// wait and try again when the API answers that the rate limit is reached.
	// Each wait takes as long as the API asks for, which can be minutes. End it
	// earlier with the context. DefaultConfig sets this to 3. The zero value
	// means no retries, so the error is returned at once.
	RateLimitRetries int
}

// DefaultConfig is the recommended base configuration.
var DefaultConfig = Config{
	Endpoint:         "https://api2.transloadit.com",
	RateLimitRetries: 3,
}

// Client provides an interface to the Transloadit REST API bound to a specific
// account.
type Client struct {
	config     Config
	httpClient *http.Client
	random     *rand.Rand
}

// ListOptions defines criteria used when a list is being retrieved. Details
// about each property can be found at https://transloadit.com/docs/api-docs#retrieve-assembly-list.
type ListOptions struct {
	Page       int        `json:"page,omitempty"`
	PageSize   int        `json:"pagesize,omitempty"`
	Sort       string     `json:"sort,omitempty"`
	Order      string     `json:"order,omitempty"`
	Fields     []string   `json:"fields,omitempty"`
	Type       string     `json:"type,omitempty"`
	Keywords   []string   `json:"keyword,omitempty"`
	AssemblyID string     `json:"assembly_id,omitempty"`
	FromDate   *time.Time `json:"fromdate,omitempty"`
	ToDate     *time.Time `json:"todate,omitempty"`
}

type authParams struct {
	Key     string `json:"key"`
	Expires string `json:"expires"`
}

type authListOptions struct {
	*ListOptions

	// For internal use only!
	Auth  authParams `json:"auth"`
	Nonce string     `json:"nonce"`
}

// RequestError represents an error returned by the Transloadit API alongside
// additional service-specific information.
type RequestError struct {
	Code    string `json:"error"`
	Message string `json:"message"`
}

// Error return a formatted message describing the error.
func (err RequestError) Error() string {
	return fmt.Sprintf("request failed due to %s: %s", err.Code, err.Message)
}

// NewClient creates a new client using the provided configuration struct.
// It will panic if no Config.AuthKey or Config.AuthSecret are empty.
func NewClient(config Config) Client {
	if config.AuthKey == "" {
		panic("failed to create Transloadit client: missing AuthKey")
	}

	if config.AuthSecret == "" {
		panic("failed to create Transloadit client: missing AuthSecret")
	}

	// Paths are appended with a leading slash.
	config.Endpoint = strings.TrimRight(config.Endpoint, "/")

	client := Client{
		config:     config,
		httpClient: &http.Client{},
		random:     rand.New(&lockedSource{source: rand.NewSource(time.Now().UnixNano())}),
	}

	return client
}

// lockedSource is a rand.Source that is safe for concurrent use, because a Client
// can be shared between goroutines.
type lockedSource struct {
	mutex  sync.Mutex
	source rand.Source
}

func (locked *lockedSource) Int63() int64 {
	locked.mutex.Lock()
	defer locked.mutex.Unlock()
	return locked.source.Int63()
}

func (locked *lockedSource) Seed(seed int64) {
	locked.mutex.Lock()
	defer locked.mutex.Unlock()
	locked.source.Seed(seed)
}

func (client *Client) hexHMAC(newHash func() hash.Hash, data []byte) string {
	mac := hmac.New(newHash, []byte(client.config.AuthSecret))
	mac.Write(data)
	return hex.EncodeToString(mac.Sum(nil))
}

func (client *Client) sign(params map[string]interface{}) (string, string, error) {
	params["auth"] = authParams{
		Key:     client.config.AuthKey,
		Expires: getExpireString(),
	}
	// Add a random nonce to make signatures unique and prevent error about
	// signature reuse: https://github.com/transloadit/go-sdk/pull/35
	params["nonce"] = client.random.Int()
	contentToSign, err := json.Marshal(params)
	if err != nil {
		return "", "", fmt.Errorf("unable to create signature: %s", err)
	}

	signature := "sha384:" + client.hexHMAC(sha512.New384, contentToSign)

	return string(contentToSign), signature, nil
}

func (client *Client) clientHeader() string {
	header := "go-sdk:" + Version
	if name := strings.TrimSpace(client.config.ClientName); name != "" {
		header = name + ", " + header
	}
	return header
}

func isRedirect(status int) bool { return status >= 300 && status < 400 }

// redirectTransport replaces the address of a redirect. An http.Client parses it
// before it calls CheckRedirect. If it is missing or invalid, the client returns
// an error without the status, which can contain the address.
type redirectTransport struct {
	base http.RoundTripper // nil means http.DefaultTransport.
}

func (transport redirectTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := transport.base
	if base == nil {
		base = http.DefaultTransport
	}
	res, err := base.RoundTrip(req)
	if err != nil || !isRedirect(res.StatusCode) {
		return res, err
	}
	redirect := *res
	redirect.Header = make(http.Header, len(res.Header)+1)
	for name, values := range res.Header {
		redirect.Header[name] = values
	}
	redirect.Header.Set("Location", "/")
	return &redirect, nil
}

// CancelRequest forwards a timeout to transports that only support this
// deprecated method.
func (transport redirectTransport) CancelRequest(req *http.Request) {
	if base, ok := transport.base.(interface{ CancelRequest(*http.Request) }); ok {
		base.CancelRequest(req)
	}
}

func (client *Client) doRequest(req *http.Request, result interface{}) error {
	if response, ok := result.(*assemblyResponse); ok && response.start {
		return client.doStart(req, response)
	}
	return client.send(req, result, client.httpClient.Transport)
}

func (client *Client) send(req *http.Request, result interface{}, transport http.RoundTripper) error {
	req.Header.Set("Transloadit-Client", client.clientHeader())

	// Change a copy, because the original can be in use elsewhere.
	httpClient := *client.httpClient
	httpClient.Transport = redirectTransport{transport}
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	res, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("failed execute http request: %w", hideURL(err))
	}
	defer res.Body.Close()

	if isRedirect(res.StatusCode) {
		return fmt.Errorf("transloadit: unexpected redirect with HTTP status %d", res.StatusCode)
	}

	// Limit response to 128MB
	reader := io.LimitReader(res.Body, 128*1024*1024)
	body, err := ioutil.ReadAll(reader)
	if err != nil {
		return err
	}

	if !(res.StatusCode >= 200 && res.StatusCode < 300) {
		var reqErr RequestError
		if err := decodeResponse(body, &reqErr); err != nil {
			return fmt.Errorf("failed unmarshal http request: %s", err)
		}
		if response, ok := result.(*assemblyResponse); ok {
			response.retryIn = parseRetryIn(body)
			response.AssemblyInfo = client.refusalInfo(body)
		}

		return reqErr
	}

	if result != nil {
		if err := decodeResponse(body, result); err != nil {
			return fmt.Errorf("failed unmarshal http request: %s", err)
		}
	}

	return nil
}

// decodeResponse decodes the body of a response into result. If the message is not
// a string, for example an object with details, its JSON is used as the text, so
// that the error code next to it is not lost.
func decodeResponse(body []byte, result interface{}) error {
	err := json.Unmarshal(body, result)
	if _, ok := err.(*json.UnmarshalTypeError); !ok {
		return err
	}
	if body, ok := textMessages(body); ok {
		return json.Unmarshal(body, result)
	}
	return err // Another field has the wrong type.
}

// textMessages replaces a message that is not a string with its JSON as text, also
// in the status of a parent Assembly. It returns false if there is none.
func textMessages(body []byte) ([]byte, bool) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil {
		return nil, false
	}
	parent, changed := textMessages(fields["parent_assembly_status"])
	if changed {
		fields["parent_assembly_status"] = parent
	}
	if text := string(fields["message"]); text != "" && text != "null" && text[0] != '"' {
		// Decoding it first removes escape sequences, which could hide a credential
		// from the redaction in CreateBearerToken and ParseNotification.
		text, err := plainJSON(fields["message"])
		if err != nil {
			return nil, false
		}
		encoded, err := json.Marshal(text)
		if err != nil {
			return nil, false
		}
		fields["message"], changed = encoded, true
	}
	if !changed {
		return nil, false
	}
	body, err := json.Marshal(fields)
	return body, err == nil
}

// plainJSON returns the same JSON without unnecessary escape sequences.
func plainJSON(data []byte) (string, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value interface{}
	if err := decoder.Decode(&value); err != nil {
		return "", err
	}
	var text bytes.Buffer
	encoder := json.NewEncoder(&text)
	encoder.SetEscapeHTML(false)
	err := encoder.Encode(value)
	return strings.TrimSpace(text.String()), err
}

// hideURL removes the address from an error of net/http or net/url, because it can
// contain the Auth Key, a signature or an Assembly URL. The cause stays available
// for errors.Is and errors.As.
func hideURL(err error) error {
	urlErr, ok := err.(*url.Error)
	if !ok {
		return err
	}
	cause := urlErr.Err
	// A transport can return such an error itself, also wrapped in another one. The
	// text of the wrapper is dropped, because it can repeat the address.
	for nested := (*url.Error)(nil); errors.As(cause, &nested); {
		cause = nested.Err
	}
	return &url.Error{Op: urlErr.Op, URL: "[hidden]", Err: cause}
}

// pathSegment escapes an ID so that it is sent as exactly one segment of a
// request path. The API matches the raw path, so every character that RFC 3986
// allows in a segment is kept as it is, unlike with url.PathEscape. HTTP clients
// normalize "." and "..", also when they are percent-encoded, so these cannot be
// sent as an ID.
func pathSegment(id string) (string, error) {
	switch strings.Replace(strings.ToLower(id), "%2e", ".", -1) {
	case "", ".", "..":
		return "", fmt.Errorf("transloadit: invalid ID %q", id)
	}

	return percentEncode(id, "-._~!$&'()*+,;=:@"), nil
}

// percentEncode escapes every byte of s, except for ASCII letters, digits and the
// characters in keep.
func percentEncode(s string, keep string) string {
	var encoded strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte(keep, c) >= 0 {
			encoded.WriteByte(c)
		} else {
			fmt.Fprintf(&encoded, "%%%02X", c)
		}
	}
	return encoded.String()
}

func (client *Client) request(ctx context.Context, method string, path string, content map[string]interface{}, result interface{}) error {
	uri := path
	// Don't add host for absolute urls
	if u, err := url.Parse(path); err == nil && u.Scheme == "" {
		uri = client.config.Endpoint + "/" + path
	}

	// Ensure content is a map
	if content == nil {
		content = make(map[string]interface{})
	}

	// Create signature
	params, signature, err := client.sign(content)
	if err != nil {
		return fmt.Errorf("request: %s", err)
	}

	v := url.Values{}
	v.Set("params", params)
	v.Set("signature", signature)

	var body io.Reader
	if method == "GET" {
		uri += "?" + v.Encode()
	} else {
		body = strings.NewReader(v.Encode())
	}
	req, err := http.NewRequest(method, uri, body)
	if err != nil {
		return fmt.Errorf("request: %w", hideURL(err))
	}
	req = req.WithContext(ctx)

	if method != "GET" {
		// Add content type header
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}

	return client.doRequest(req, result)
}

func (client *Client) listRequest(ctx context.Context, path string, listOptions *ListOptions, result interface{}) error {
	uri := client.config.Endpoint + "/" + path

	// Identical list filters and expiry would otherwise reuse the same signature.
	var nonce [16]byte
	if _, err := cryptorand.Read(nonce[:]); err != nil {
		return fmt.Errorf("unable to create list request nonce: %w", err)
	}
	options := authListOptions{
		ListOptions: listOptions,
		Auth: authParams{
			Key:     client.config.AuthKey,
			Expires: getExpireString(),
		},
		Nonce: hex.EncodeToString(nonce[:]),
	}

	b, err := json.Marshal(options)
	if err != nil {
		return fmt.Errorf("unable to create signature: %s", err)
	}

	params := string(b)
	signature := "sha384:" + client.hexHMAC(sha512.New384, b)

	v := url.Values{}
	v.Set("params", params)
	v.Set("signature", signature)

	uri += "?" + v.Encode()

	req, err := http.NewRequest("GET", uri, nil)
	if err != nil {
		return fmt.Errorf("request: %w", hideURL(err))
	}
	req = req.WithContext(ctx)

	return client.doRequest(req, result)
}

func getExpireString() string {
	// Expires in 1 hour
	expires := time.Now().UTC().Add(time.Hour)
	expiresStr := fmt.Sprintf("%04d/%02d/%02d %02d:%02d:%02d+00:00", expires.Year(), expires.Month(), expires.Day(), expires.Hour(), expires.Minute(), expires.Second())
	return string(expiresStr)
}

// SignedSmartCDNUrlOptions contains options for creating a signed Smart CDN URL
type SignedSmartCDNUrlOptions struct {
	// Workspace slug
	Workspace string
	// Template slug or template ID
	Template string
	// Input value that is provided as `${fields.input}` in the template
	Input string
	// Additional parameters for the URL query string. Can be nil.
	URLParams url.Values
	// Expiration timestamp of the signature. Defaults to 1 hour from now if left unset.
	ExpiresAt time.Time
}

// smartCDNPathPart escapes a path part like encodeURIComponent in JavaScript.
func smartCDNPathPart(s string) string {
	return percentEncode(s, "-_.!~*'()")
}

var smartCDNQueryReplacer = strings.NewReplacer("~", "%7E", "%2A", "*")

// smartCDNQueryPart escapes a query key or value like URLSearchParams in
// JavaScript, which differs from url.QueryEscape for "~" and "*".
func smartCDNQueryPart(s string) string {
	return smartCDNQueryReplacer.Replace(url.QueryEscape(s))
}

// lessUTF16 compares strings by their UTF-16 code units, which is the sort order
// of URLSearchParams in JavaScript.
func lessUTF16(a, b string) bool {
	x, y := utf16.Encode([]rune(a)), utf16.Encode([]rune(b))
	for i := 0; i < len(x) && i < len(y); i++ {
		if x[i] != y[i] {
			return x[i] < y[i]
		}
	}
	if len(x) != len(y) {
		return len(x) < len(y)
	}
	// Invalid UTF-8 can encode to the same units. Compare the bytes to keep the order stable.
	return a < b
}

// CreateSignedSmartCDNUrl constructs a signed Smart CDN URL.
// See https://transloadit.com/docs/topics/signature-authentication/#smart-cdn
func (client *Client) CreateSignedSmartCDNUrl(opts SignedSmartCDNUrlOptions) string {
	workspaceSlug := smartCDNPathPart(opts.Workspace)
	templateSlug := smartCDNPathPart(opts.Template)
	inputField := smartCDNPathPart(opts.Input)

	var expiresAt int64
	if !opts.ExpiresAt.IsZero() {
		expiresAt = opts.ExpiresAt.Unix() * 1000
	} else {
		expiresAt = time.Now().Add(time.Hour).Unix() * 1000 // 1 hour
	}

	queryParams := make(url.Values, len(opts.URLParams)+2)
	for key, values := range opts.URLParams {
		queryParams[key] = values
	}

	queryParams.Set("auth_key", client.config.AuthKey)
	queryParams.Set("exp", strconv.FormatInt(expiresAt, 10))
	queryParams.Del("sig") // Added below.

	// Build query string with sorted keys
	queryParamsKeys := make([]string, 0, len(queryParams))
	for k := range queryParams {
		queryParamsKeys = append(queryParamsKeys, k)
	}
	sort.Slice(queryParamsKeys, func(i, j int) bool {
		return lessUTF16(queryParamsKeys[i], queryParamsKeys[j])
	})

	var queryParts []string
	for _, k := range queryParamsKeys {
		for _, v := range queryParams[k] {
			queryParts = append(queryParts, smartCDNQueryPart(k)+"="+smartCDNQueryPart(v))
		}
	}
	queryString := strings.Join(queryParts, "&")

	stringToSign := fmt.Sprintf("%s/%s/%s?%s", workspaceSlug, templateSlug, inputField, queryString)

	// Smart CDN signatures intentionally remain SHA-256; API request signatures use SHA-384.
	signature := url.QueryEscape("sha256:" + client.hexHMAC(sha256.New, []byte(stringToSign)))

	signedURL := fmt.Sprintf("https://%s.tlcdn.com/%s/%s?%s&sig=%s",
		workspaceSlug, templateSlug, inputField, queryString, signature)

	return signedURL
}
