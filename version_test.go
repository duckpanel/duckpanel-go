package duckpanel

import "testing"

func TestSDKMetadata(t *testing.T) {
	if SDKName != "go" || Version != "0.1.0" {
		t.Fatalf("unexpected SDK metadata %q %q", SDKName, Version)
	}
}
