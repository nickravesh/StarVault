package domain

import "strconv"

// HumanBytes formats a size for sentences, e.g. "9 GB" or "340 MB".
func HumanBytes(n int64) string {
	const unit = 1000
	if n < unit {
		return strconv.FormatInt(n, 10) + " bytes"
	}
	units := []string{"KB", "MB", "GB", "TB"}
	f := float64(n)
	i := -1
	for f >= unit && i < len(units)-1 {
		f /= unit
		i++
	}
	if f >= 10 {
		return strconv.FormatInt(int64(f+0.5), 10) + " " + units[i]
	}
	return strconv.FormatFloat(float64(int64(f*10+0.5))/10, 'f', -1, 64) + " " + units[i]
}
