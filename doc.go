// Package duckpanel sends analytics events and error reports to Duckpanel.
//
// For a single user on a device, call Init once, record events with Track,
// and call Close at shutdown to flush pending events. Use New to manage
// independent clients with separate storage directories.
//
// For a service handling multiple users, share a ServerClient and call
// ServerClient.Context for each request to keep user identities separate.
// Call ServerClient.Shutdown when the service stops.
//
// Both clients use DefaultEndpoint unless configured with WithEndpoint.
// The examples use local HTTP servers to show the batch requests.
package duckpanel
