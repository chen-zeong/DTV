package douyin

import (
	"encoding/hex"
	"strings"
	"testing"
)

func seqRand(vals ...uint32) func() uint32 {
	idx := 0
	return func() uint32 {
		v := vals[idx%len(vals)]
		idx++
		return v
	}
}

func TestSM3StandardVectors(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", "1ab21d8355cfa17f8e61194831e81a8f22bec8c728fefb747ed035eb5082aa2b"},
		{"abc", "66c7f0f462eeedd9d1f2d46bdc10e4e24167c4875cf2f7a2297da02b8f4ba8e0"},
		{"abcdabcdabcdabcdabcdabcdabcdabcdabcdabcdabcdabcdabcdabcdabcdabcd", "debe9ff92275b8a138604889c18e5a4d6fdb70e5387e5765293dcba39c0c5732"},
	}
	for _, tc := range cases {
		got := hex.EncodeToString(sm3Sum([]byte(tc.in)))
		if got != tc.want {
			t.Errorf("sm3(%q) = %s, want %s", tc.in, got, tc.want)
		}
	}
}

func TestABogusDeterministicAndSensitive(t *testing.T) {
	const q = "app_name=douyin_web&web_rid=646421726887&aid=6383"
	a := generateABogusWith(q, "", desktopUA, abogusDefaultBrowserFP, 1700000000123, 1700000000123, seqRand(1234, 5678, 9012))
	b := generateABogusWith(q, "", desktopUA, abogusDefaultBrowserFP, 1700000000123, 1700000000123, seqRand(1234, 5678, 9012))
	if a != b {
		t.Fatalf("same inputs must produce identical signature: %q != %q", a, b)
	}
	if len(a) == 0 || len(a)%4 != 0 {
		t.Fatalf("signature length must be non-empty multiple of 4, got %d (%q)", len(a), a)
	}
	if strings.Contains(a, " ") {
		t.Fatalf("signature must not contain spaces: %q", a)
	}

	if c := generateABogusWith(q+"&x=1", "", desktopUA, abogusDefaultBrowserFP, 1700000000123, 1700000000123, seqRand(1234, 5678, 9012)); c == a {
		t.Errorf("query change must alter signature")
	}
	if c := generateABogusWith(q, "", "Mozilla/5.0 Test", abogusDefaultBrowserFP, 1700000000123, 1700000000123, seqRand(1234, 5678, 9012)); c == a {
		t.Errorf("UA change must alter signature")
	}
	if c := generateABogusWith(q, "", desktopUA, abogusDefaultBrowserFP, 1800000000123, 1800000000123, seqRand(1234, 5678, 9012)); c == a {
		t.Errorf("timestamp change must alter signature")
	}
	if c := generateABogusWith(q, "", desktopUA, abogusDefaultBrowserFP, 1700000000123, 1700000000123, seqRand(1, 2, 3)); c == a {
		t.Errorf("random prefix change must alter signature")
	}
}

func TestABogusNoSharedStateMutation(t *testing.T) {
	sig1 := generateABogusWith("a=1", "", desktopUA, abogusDefaultBrowserFP, 1700000000000, 1700000000000, seqRand(5, 5, 5))
	sig2 := generateABogusWith("a=1", "", desktopUA, abogusDefaultBrowserFP, 1700000000000, 1700000000000, seqRand(5, 5, 5))
	if sig1 != sig2 {
		t.Fatalf("consecutive calls must not mutate global bigArray: %q != %q", sig1, sig2)
	}
}

func TestABogusEncodePaddingAndJSShiftRight(t *testing.T) {
	if got := abogusBase64Encode([]uint16{0xAA}, abogusAlphabet); len(got) != 4 || !strings.HasSuffix(got, "==") {
		t.Errorf("unexpected base64Encode result: %q", got)
	}
	if gotLow, gotHigh := abogusBase64Encode([]uint16{0x00AA}, abogusAlphabet), abogusBase64Encode([]uint16{0x01AA}, abogusAlphabet); gotLow != gotHigh {
		t.Errorf("base64Encode must mask input to low 8 bits: %q != %q", gotLow, gotHigh)
	}
	longFP := strings.Repeat("a", 300)
	dir := abogusBuildDir("a=1", "", desktopUA, longFP, 1700000000123)
	if dir[65] != (300&255) || dir[66] != ((300>>8)&255) {
		t.Errorf("fpLen must split across d[65]/d[66]: got d[65]=%d d[66]=%d", dir[65], dir[66])
	}
	if got := jsShiftRight(1700000000123, 32); got != 0 {
		t.Errorf("jsShiftRight(..., 32) = %d, want 0", got)
	}
	if got := jsShiftRight(1700000000123, 40); got != 0 {
		t.Errorf("jsShiftRight(..., 40) = %d, want 0", got)
	}
	if got := abogusXorChecksum(&[72]uint32{18: 44, 20: 0xAB}); got != (44 ^ 0xAB) {
		t.Errorf("unexpected xor checksum: %d", got)
	}
}
