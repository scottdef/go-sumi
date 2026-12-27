//go:build race

package netpane

// The race detector multiplies the host CPU cost of each request; see
// TestEstimateVsMeasure.
const raceEnabled = true
