// Package sizefmt expresses a registry byte size as MB or GB.
package sizefmt

import "math"

// Base is 1024, so the displayed MB/GB follow the byte counts Harbor reports.
const (
	mb = 1024 * 1024
	gb = 1024 * mb
)

// Format converts a byte count into a magnitude and a unit of MB or GB.
// Values of 1 GB and above use GB. Smaller values, including zero, use MB.
func Format(bytes int64) (magnitude float64, unit string) {
	if bytes < 0 {
		bytes = 0
	}
	if bytes >= gb {
		return round2(float64(bytes) / float64(gb)), "GB"
	}
	return round2(float64(bytes) / float64(mb)), "MB"
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
