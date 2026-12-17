package kbfeedback

import (
	"encoding/base64"
	"testing"
	"time"
)

// Oracle: ItemCursor's doc — a cursor carries a timestamp and a valid item
// id ("a:"/"r:" + uuid) and survives the round trip; anything else is
// refused, so the cursor condition only ever compares item ids.
func TestItemCursor(t *testing.T) {
	at := time.Date(2026, 6, 1, 10, 0, 0, 123456000, time.UTC)
	c := ItemCursor{CreatedAt: at, ID: "a:11111111-1111-1111-1111-111111111111"}
	got, err := DecodeItemCursor(c.Encode())
	if err != nil || !got.CreatedAt.Equal(at) || got.ID != c.ID {
		t.Fatalf("round trip = %+v, %v; want %+v", got, err, c)
	}
	enc := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	for _, bad := range []string{
		"%%%",
		enc("no separator"),
		enc("yesterday|a:11111111-1111-1111-1111-111111111111"),
		enc(at.Format(time.RFC3339Nano) + "|x:11111111-1111-1111-1111-111111111111"),
		enc(at.Format(time.RFC3339Nano) + "|a:not-a-uuid"),
	} {
		if _, err := DecodeItemCursor(bad); err == nil {
			t.Errorf("DecodeItemCursor(%q) accepted", bad)
		}
	}
}
