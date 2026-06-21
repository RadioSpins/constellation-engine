//go:build !race

package store

// raceEnabled is false in normal (non-race) builds; latency guards run.
const raceEnabled = false
