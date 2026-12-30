package sizes

import "testing"

func TestMiB(t *testing.T) {
	for in, want := range map[string]int64{"512M": 512, "2G": 2048, "1T": 1 << 20, "9999999T": 9999999 << 20} {
		if got, ok := MiB(in); !ok || got != want {
			t.Errorf("MiB(%q) = %d, %v; want %d", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "0G", "02G", "2", "2g", "2GB", "2 G", "1.5G", "-1G", "10000000G", "2G\n"} {
		if got, ok := MiB(in); ok {
			t.Errorf("MiB(%q) = %d; want it refused", in, got)
		}
	}
}

func TestCompare(t *testing.T) {
	if !Equal("1024M", "1G") || !Equal("1024G", "1T") || Equal("1000M", "1G") || Equal("x", "1G") || !Equal("x", "x") {
		t.Error("Equal compares by amount")
	}
	if !Less("1023M", "1G") || Less("1024M", "1G") || Less("2G", "1G") || Less("x", "1G") {
		t.Error("Less compares by amount")
	}
}
