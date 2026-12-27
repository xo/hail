//go:build !unix || tinygo

package proc

// tellIgnored returns attr as it is. A build by TinyGo sees the ignored
// signals itself, and another system has none (D128).
func tellIgnored(_ string, attr *Attr) *Attr {
	return attr
}
