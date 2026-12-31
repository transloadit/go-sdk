package transloadit

import (
	"context"
	"sync"
	"testing"
	"time"
)

// Run with -race. One Client may be shared between goroutines.
func TestSharedClientRandomness(t *testing.T) {
	client := NewClient(Config{AuthKey: "test-key", AuthSecret: "test-secret"})
	var group sync.WaitGroup
	for i := 0; i < 8; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			for j := 0; j < 100; j++ {
				if _, _, err := client.sign(map[string]interface{}{}); err != nil {
					t.Error(err)
				}
				if _, ok := client.rateLimitDelay(context.Background(), errRateLimit, time.Second); !ok {
					t.Error("expected a delay")
				}
			}
		}()
	}
	group.Wait()
}
