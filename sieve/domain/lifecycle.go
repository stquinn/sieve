package domain

// Lifecycle is a service with state that runs while its library is open: the provider built over
// the library starts it once the library's services are wired, and stops it before the library's
// store is closed.
type Lifecycle interface {
	// Start begins what the service runs. It is called once.
	Start() error
	// Stop ends what the service runs and returns once nothing it began can write the library any
	// more. It is called once, and only after a Start that succeeded.
	Stop()
}
