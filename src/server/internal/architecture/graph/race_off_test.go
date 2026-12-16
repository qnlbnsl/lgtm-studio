//go:build !race

package graph

// raceEnabled is true when the tests run under the race detector, which makes every timing
// several times slower.
const raceEnabled = false
