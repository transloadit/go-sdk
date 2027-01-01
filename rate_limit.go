package transloadit

import (
	"context"
	"encoding/json"
	"io"
	"time"
)

// assemblyResponse receives the status of an Assembly.
type assemblyResponse struct {
	AssemblyInfo

	// start is set by the caller if the request starts an Assembly.
	start bool

	// retryIn is set if the API returned an error.
	retryIn time.Duration
}

// parseRetryIn returns how long the API asks to wait in the body of an error.
func parseRetryIn(body []byte) time.Duration {
	var limit struct {
		Info struct {
			RetryIn float64 `json:"retryIn"`
		} `json:"info"`
	}
	limit.Info.RetryIn = -1
	// A missing or invalid value is left unchanged.
	_ = json.Unmarshal(body, &limit)

	seconds := limit.Info.RetryIn
	if seconds < 0 || seconds > 3600 {
		seconds = 60
	}
	return time.Duration(seconds * float64(time.Second))
}

// rateLimitDelay returns how long to wait before sending a request again after
// it failed with err. It returns false if err has another cause than the rate
// limit, or if the context ends before the wait does.
func (client *Client) rateLimitDelay(ctx context.Context, err error, retryIn time.Duration) (time.Duration, bool) {
	if reqErr, ok := err.(RequestError); !ok || reqErr.Code != "RATE_LIMIT_REACHED" {
		return 0, false
	}
	return client.retryDelay(ctx, retryIn)
}

// retryDelay returns how long to wait if the API asks to wait for retryIn. It
// returns false if the context ends before the wait does.
func (client *Client) retryDelay(ctx context.Context, retryIn time.Duration) (time.Duration, bool) {
	// The API rounds the time, so it can be half a second too short. The random
	// part keeps multiple clients from trying again at the same moment.
	delay := retryIn + 500*time.Millisecond + time.Duration(client.random.Int63n(int64(time.Second)))
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < delay {
		return 0, false
	}
	return delay, true
}

// sleep waits for the delay. It returns the error of the context if that ends first.
func sleep(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// waitForRetry waits until the assembly can be uploaded again and rewinds its
// files. It returns uploadErr, the error of the previous attempt, if the files
// can't be sent again.
func (assembly *Assembly) waitForRetry(ctx context.Context, delay time.Duration, written *bodyWrite, positions []int64, uploadErr error) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()

	// The previous attempt may still be reading from a file.
	select {
	case <-written.done:
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return uploadErr
	}

	for i, position := range positions {
		current, err := assembly.readers[i].Reader.(io.Seeker).Seek(position, io.SeekStart)
		if err != nil || current != position {
			return uploadErr
		}
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// filePositions returns the current position of every file. It returns false if
// a file can't be rewound.
func (assembly *Assembly) filePositions() ([]int64, bool) {
	positions := make([]int64, len(assembly.readers))
	for i, reader := range assembly.readers {
		seeker, ok := reader.Reader.(io.Seeker)
		if !ok {
			return nil, false
		}
		position, err := seeker.Seek(0, io.SeekCurrent)
		if err != nil {
			return nil, false
		}
		positions[i] = position
	}
	return positions, true
}

func (assembly *Assembly) closeFiles() {
	for _, reader := range assembly.readers {
		if reader.Reader != nil {
			reader.Reader.Close()
		}
	}
}

// closeFilesAfter closes all files once nothing reads from them anymore. It
// does not wait for a read which is still in progress.
func (assembly *Assembly) closeFilesAfter(written *bodyWrite) {
	select {
	case <-written.done:
		assembly.closeFiles()
	default:
		go func() {
			<-written.done
			assembly.closeFiles()
		}()
	}
}
