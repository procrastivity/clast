package llm

import (
	"context"
	"time"
)

// SetTimeouts overrides the first-byte, idle and total limits so tests
// need not wait out the 30s and 5m production values.
func SetTimeouts(c *Client, firstByte, idle, total time.Duration) {
	c.firstByte, c.idle, c.max = firstByte, idle, total
	c.buildHTTP()
}

// SetRetryHooks replaces the retry wait and the jitter source so tests
// never sleep for real backoff. A nil argument keeps the current one.
func SetRetryHooks(c *Client, sleep func(context.Context, time.Duration) error, jitter func(time.Duration) time.Duration) {
	if sleep != nil {
		c.sleep = sleep
	}
	if jitter != nil {
		c.jitter = jitter
	}
}
