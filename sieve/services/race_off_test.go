//go:build !race

package services

// raceDetector is whether this test binary was built with the race detector,
// which slows every call several times over.
const raceDetector = false
