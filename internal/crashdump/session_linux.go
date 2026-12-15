package crashdump

// sessionOf is the header's session; Linux has no Windows sessions (#185).
func sessionOf(int) string { return "-" }
