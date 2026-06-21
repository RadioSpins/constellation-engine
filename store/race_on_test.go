//go:build race

package store

// raceEnabled is true when the test binary is built with -race. The race detector
// adds ~10-20x runtime overhead, which invalidates wall-clock latency assertions,
// so latency guards skip under it (correctness is still exercised via the
// non-timed tests, which DO run under -race to catch data races).
const raceEnabled = true
