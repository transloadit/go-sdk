# go-sdk

A **Go** Integration for [Transloadit](https://transloadit.com)'s file uploading and encoding service

## Intro

[Transloadit](https://transloadit.com) is a service that helps you handle file uploads, resize, crop and watermark your images, make GIFs, transcode your videos, extract thumbnails, generate audio waveforms, and so much more. In short, [Transloadit](https://transloadit.com) is the Swiss Army Knife for your files.

This is a **Go** SDK to make it easy to talk to the [Transloadit](https://transloadit.com) REST API.

## Install

```bash
go get github.com/transloadit/go-sdk
```

The Go SDK is confirmed to work with Go 1.15 or higher.

## Usage

```go
package main

import (
	"context"
	"fmt"

	"github.com/transloadit/go-sdk"
)

func main() {
	// Create client
	options := transloadit.DefaultConfig
	options.AuthKey = "YOUR_TRANSLOADIT_KEY"
	options.AuthSecret = "YOUR_TRANSLOADIT_SECRET"
	client := transloadit.NewClient(options)

	// Initialize new assembly
	assembly := transloadit.NewAssembly()

	// Add a file to upload
	if err := assembly.AddFile("image", "/PATH/TO/FILE.jpg"); err != nil {
		panic(err)
	}

	// Add Instructions, e.g. resize image to 75x75px
	assembly.AddStep("resize", map[string]interface{}{
		"robot":           "/image/resize",
		"width":           75,
		"height":          75,
		"resize_strategy": "pad",
		"background":      "#000000",
	})

	// Start the upload
	info, err := client.StartAssembly(context.Background(), assembly)
	if err != nil {
		panic(err)
	}

	// All files have now been uploaded and the assembly has started but no
	// results are available yet since the conversion has not finished.
	// WaitForAssembly provides functionality for polling until the assembly
	// has ended.
	info, err = client.WaitForAssembly(context.Background(), info)
	if err != nil {
		panic(err)
	}

	fmt.Printf("You can view the result at: %s\n", info.Results["resize"][0].SSLURL)
}
```

### Rate limits

If creating or replaying an Assembly hits the [rate limit](https://transloadit.com/docs/api/rate-limiting/), the SDK waits as long as the API asks for and tries again, up to 3 times. This often takes up to a minute per attempt. Use a context with a deadline to limit this, or turn retries off:

```go
options := transloadit.DefaultConfig
options.RateLimitRetries = 0
```

A `Config` that is not based on `DefaultConfig` has no retries unless you set `RateLimitRetries`.

`WaitForAssembly` also waits as long as the API asks for, but as often as needed. Use a context with a deadline to limit this.

Files are only uploaded again if the SDK can rewind all of them. This works for `AddFile`, and for `AddReader` if the reader implements `io.Seeker`. Otherwise, you get the error at once.

## Example

For fully working examples on how to use templates, non-blocking processing and more, take a look at [`examples/`](https://github.com/transloadit/go-sdk/tree/main/examples).

## Documentation

See <a href="https://pkg.go.dev/github.com/transloadit/go-sdk">Godoc</a> for full API documentation.

## License

[MIT Licensed](LICENSE)
