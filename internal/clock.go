package internal

import "time"

var start = time.Now()

// Clock returns monotonic elapsed time since package initialization.
var Clock = func() time.Duration { return time.Since(start) }
