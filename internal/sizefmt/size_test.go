package sizefmt

import "testing"

func TestFormat(t *testing.T) {
	cases := []struct {
		bytes int64
		mag   float64
		unit  string
	}{
		{bytes: 0, mag: 0, unit: "MB"},
		{bytes: -5, mag: 0, unit: "MB"},
		{bytes: 5 * 1024 * 1024, mag: 5, unit: "MB"},
		{bytes: 1023 * 1024 * 1024, mag: 1023, unit: "MB"},
		{bytes: 1024 * 1024 * 1024, mag: 1, unit: "GB"},
		{bytes: 2 * 1024 * 1024 * 1024, mag: 2, unit: "GB"},
		{bytes: 1024*1024*1024 + 512*1024*1024, mag: 1.5, unit: "GB"},
	}
	for _, tc := range cases {
		mag, unit := Format(tc.bytes)
		if mag != tc.mag || unit != tc.unit {
			t.Fatalf("Format(%d) = %v %s, want %v %s", tc.bytes, mag, unit, tc.mag, tc.unit)
		}
	}
}
