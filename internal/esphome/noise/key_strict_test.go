package noise

import "testing"

func TestDecodeKeyIsStrict(t *testing.T) {
	const good = "AQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyA="
	b, err := DecodeKey(good)
	if err != nil || len(b) != KeySize || b[0] != 1 || b[31] != 32 {
		t.Fatalf("a good key: %x, %v", b, err)
	}
	for name, bad := range map[string]string{
		"spare bits set":   "AQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyB=",
		"line break inside": "AQIDBAUGBwgJCgsMDQ4P\nBESExQVFhcYGRobHB0eHyA=",
		"trailing newline": good + "\n",
		"trailing return":  good + "\r",
		"leading space":    " " + good[:43],
		"missing padding":  good[:43],
		"extra padding":    good + "=",
		"two keys":         good + good,
	} {
		if _, err := DecodeKey(bad); err != ErrBadKey {
			t.Errorf("%s: got %v, want ErrBadKey", name, err)
		}
	}
}
