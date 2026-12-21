package internal

import (
	"fmt"
	"os"
)

// DefaultLogger can be redirected at process startup, before even pre-init calls.
var DefaultLogger Logger = func(s string) { fmt.Fprintln(os.Stderr, s) }
