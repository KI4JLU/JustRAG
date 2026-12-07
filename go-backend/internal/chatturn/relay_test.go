package chatturn

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func testRelay(t *testing.T) (*miniredis.Miniredis, *redis.Client, *Relay) {
	t.Helper()
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { require.NoError(t, client.Close()) })
	return server, client, NewRelay(client)
}

func TestRelaySequenceAndTTL(t *testing.T) {
	// Oracle: a repeated batch is idempotent, replay is exclusive, and
	// refresh resets the window without extending it on a read.
	clock, _, relay := testRelay(t)
	ctx := t.Context()
	frames := []frame{{seq: 1, data: `{"content":"a"}`}, {seq: 2, data: `{"content":"b"}`}}
	require.NoError(t, relay.append(ctx, "turn", frames))
	require.NoError(t, relay.append(ctx, "turn", frames))
	got, err := relay.read(ctx, "turn", 1, -1)
	require.NoError(t, err)
	require.Equal(t, frames[1:], got)

	key := streamKey("turn")
	require.Equal(t, streamTTL, clock.TTL(key))
	clock.FastForward(8 * time.Minute)
	require.NoError(t, relay.refresh(ctx, "turn"))
	clock.FastForward(streamTTL - time.Second)
	got, err = relay.read(ctx, "turn", 0, -1)
	require.NoError(t, err)
	require.Equal(t, frames, got)
	clock.FastForward(time.Second)
	require.False(t, clock.Exists(key))
}

func TestRelayCapsAndHoles(t *testing.T) {
	// Oracle: the retained suffix is contiguous and starts exactly where
	// the active budget requires; a deliberate sequence jump survives XREAD.
	for _, tc := range []struct {
		name      string
		count     int
		dataBytes int
		keep      int
	}{
		{name: "entries", count: streamEntries + 3, dataBytes: 2, keep: streamEntries},
		{name: "bytes", count: 260, dataBytes: 8192, keep: streamBytes / (8192 + entryOverhead)},
		{name: "trim more than one range at once", count: 300, dataBytes: 2, keep: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, client, relay := testRelay(t)
			ctx := t.Context()
			for i := 1; i <= tc.count; i += batchFrames {
				last := min(i+batchFrames-1, tc.count)
				entries := make([]frame, 0, last-i+1)
				for seq := i; seq <= last; seq++ {
					size := tc.dataBytes
					if tc.name == "trim more than one range at once" && seq == tc.count {
						size = streamBytes - 3*entryOverhead - 4
					}
					entries = append(entries, frame{seq: int64(seq), data: strings.Repeat("x", size)})
				}
				require.NoError(t, relay.append(ctx, "turn", entries))
			}
			n, err := client.XLen(ctx, streamKey("turn")).Result()
			require.NoError(t, err)
			require.EqualValues(t, tc.keep, n)
			got, err := relay.read(ctx, "turn", 0, -1)
			require.NoError(t, err)
			require.NotEmpty(t, got)
			require.EqualValues(t, tc.count-tc.keep+1, got[0].seq)

			seq := int64(tc.count + 2)
			require.NoError(t, relay.append(ctx, "turn", []frame{{seq: seq, gap: true}}))
			got, err = relay.read(ctx, "turn", int64(tc.count), -1)
			require.NoError(t, err)
			require.Equal(t, []frame{{seq: seq, gap: true}}, got)
			require.Equal(t, fmt.Sprintf("%d-0", seq), streamID(seq))
		})
	}
}
