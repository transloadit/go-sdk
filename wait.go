package transloadit

import (
	"context"
	"errors"
	"time"
)

// WaitForAssembly fetches continuously the assembly status until it has
// finished uploading and executing or until an assembly error occurs.
// If you want to end this loop prematurely, you can cancel the supplied context.
//
// If the rate limit is reached, WaitForAssembly waits as long as the API asks
// for and goes on. Only the context limits this, not Config.RateLimitRetries. If
// the context's deadline would pass before the wait ends, the error is returned
// at once.
func (client *Client) WaitForAssembly(ctx context.Context, assembly *AssemblyInfo) (*AssemblyInfo, error) {
	for {
		var response assemblyResponse
		res := &response.AssemblyInfo
		delay := time.Second
		err := client.assemblyRequest(ctx, "GET", assembly.AssemblySSLURL, "", nil, &response)
		if err != nil {
			if !isStatusRateLimit(err) {
				return nil, err
			}
			var ok bool
			if delay, ok = client.retryDelay(ctx, response.retryIn); !ok {
				return nil, err
			}
		} else {
			// Abort polling if the assembly has entered an error state
			if res.Error != "" {
				return res, nil
			}

			// An answer without a status must not be mistaken for a finished Assembly.
			if res.Ok == "" || res.AssemblyID == "" {
				return nil, errors.New("transloadit: the API answered without an Assembly status")
			}

			// The polling is done if the assembly is not uploading or executing anymore.
			if res.Ok != "ASSEMBLY_UPLOADING" && res.Ok != "ASSEMBLY_EXECUTING" {
				return res, nil
			}
		}

		if err := sleep(ctx, delay); err != nil {
			return nil, err
		}
	}
}

// isStatusRateLimit reports whether a status request failed due to a rate limit.
// The API has a separate code for too many status requests for one Assembly.
func isStatusRateLimit(err error) bool {
	reqErr, ok := err.(RequestError)
	return ok && (reqErr.Code == "RATE_LIMIT_REACHED" || reqErr.Code == "ASSEMBLY_STATUS_FETCHING_RATE_LIMIT_REACHED")
}
