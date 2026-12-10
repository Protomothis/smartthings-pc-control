package wolscan

// queryWoL has no WoL reader on Linux yet (#185, P1: /sys/class/net and
// ethtool): the adapters are listed without a WoL state, with a warning.
func queryWoL() (output []byte, warning string) {
	return nil, "WoL status unavailable on this OS"
}
