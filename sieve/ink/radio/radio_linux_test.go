//go:build linux

package radio

import (
	"errors"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestParseHardwareAddress(t *testing.T) {
	tests := []struct {
		name    string
		text    string
		want    hardwareAddress
		wantErr bool
	}{
		{"upper case", "AA:BB:CC:DD:EE:FF", hardwareAddress{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff}, false},
		{"lower case", "01:02:03:0a:0b:0c", hardwareAddress{1, 2, 3, 0x0a, 0x0b, 0x0c}, false},
		{"too few parts", "AA:BB:CC:DD:EE", hardwareAddress{}, true},
		{"too many parts", "AA:BB:CC:DD:EE:FF:00", hardwareAddress{}, true},
		{"not hex", "AA:BB:CC:DD:EE:GG", hardwareAddress{}, true},
		{"short part", "A:BB:CC:DD:EE:FF", hardwareAddress{}, true},
		{"empty", "", hardwareAddress{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseHardwareAddress(tt.text)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

// A write the peer takes nothing of fails once the socket's write limit has
// passed, where an unbounded socket would hold its caller for as long as the
// peer stayed connected and silent.
func TestL2CAPSocket_AWriteThePeerTakesNothingOfFails(t *testing.T) {
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_SEQPACKET, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { unix.Close(pair[0]); unix.Close(pair[1]) })
	s := &l2capSocket{fd: pair[0], sndMTU: 4096}
	if err := s.bound(time.Second, 50*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	// The peer reads nothing, so the kernel's buffer fills and the next write waits.
	sdu := make([]byte, s.sndMTU)
	for range 100000 {
		if _, err = s.Write(sdu); err != nil {
			break
		}
	}
	if !errors.Is(err, unix.EAGAIN) {
		t.Fatalf("a write to a peer that reads nothing ended with %v, want the write limit's error", err)
	}
}
