//go:build !race

package cmd

// withRace is true with the race detector, which makes the largest cases ten times slower.
const withRace = false
