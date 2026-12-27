//go:build race

package netpane

// The race detector multiplies the host CPU cost of each request, so
// TestEstimateVsMeasure logs timings under it rather than gating them.
const raceEnabled = true
