package ui

import "fmt"

// FormatBytes formats a size in decimal units, as Finder does: "8.1 GB",
// "590 kB", "12 bytes".
func FormatBytes(n int64) string {
	const unit = 1000
	if n < unit {
		return fmt.Sprintf("%d bytes", n)
	}
	units := []string{"kB", "MB", "GB", "TB", "PB", "EB"}
	v := float64(n) / unit
	i := 0
	for v >= unit-0.5 && i < len(units)-1 { // so 999.6 kB shows as 1.0 MB
		v /= unit
		i++
	}
	if v < 9.95 {
		return fmt.Sprintf("%.1f %s", v, units[i])
	}
	return fmt.Sprintf("%.0f %s", v, units[i])
}
