package chatturn

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	streamTTL       = 10 * time.Minute
	streamEntries   = 8192
	streamBytes     = 2 << 20
	entryOverhead   = 128
	cancelChannel   = "chat_turns:cancel"
	streamReadCount = 64
)

type frame struct {
	seq                 int64
	data, withCitations string
	gap                 bool
}

// Relay holds the bounded replay history shared by API replicas.
type Relay struct{ client *redis.Client }

// NewRelay uses the server's existing Redis client and connection pool.
func NewRelay(client *redis.Client) *Relay {
	return &Relay{client: client.WithTimeout(redisTimeout)}
}

func streamKey(turnID string) string { return "chat_turns:stream:" + turnID }

func streamID(seq int64) string { return strconv.FormatInt(seq, 10) + "-0" }

// The cumulative byte offset lets a single stream hold all accounting data:
// evicting or expiring that key also discards its accounting. Trimming whole
// prefixes keeps replay contiguous, except for a known oversized/lost frame.
var appendFrames = redis.NewScript(`
local key = KEYS[1]
local limit, count, ttl, overhead = tonumber(ARGV[1]), tonumber(ARGV[2]), ARGV[3], tonumber(ARGV[4])
local last = redis.call('XREVRANGE', key, '+', '-', 'COUNT', 1)
local total, lastseq = 0, 0
if #last > 0 then
    total = tonumber(last[1][2][2])
    lastseq = tonumber(string.match(last[1][1], '^%d+'))
end
for i = 5, #ARGV, 4 do
    local id = ARGV[i]
    if tonumber(string.match(id, '^%d+')) > lastseq then
        local data, cited, gap = ARGV[i+1], ARGV[i+2], ARGV[i+3]
        total = total + #data + #cited + overhead
        redis.call('XADD', key, id, 'offset', string.format('%.0f', total), 'data', data, 'cited', cited, 'gap', gap)
    end
end
redis.call('PEXPIRE', key, ttl)
redis.call('XTRIM', key, 'MAXLEN', count)
local first = redis.call('XRANGE', key, '-', '+', 'COUNT', 128)
while #first > 0 do
    local keep
    for _, entry in ipairs(first) do
        local fields = entry[2]
        local before = tonumber(fields[2]) - #fields[4] - #fields[6] - overhead
        if total - before <= limit then
            keep = entry[1]
            break
        end
    end
    if keep then
        redis.call('XTRIM', key, 'MINID', keep)
        break
    end
    first = redis.call('XRANGE', key, '(' .. first[#first][1], '+', 'COUNT', 128)
end
return 1
`)

func (r *Relay) append(ctx context.Context, turnID string, frames []frame) error {
	if len(frames) == 0 {
		return nil
	}
	args := make([]any, 0, 4+4*len(frames))
	args = append(args, streamBytes, streamEntries, streamTTL.Milliseconds(), entryOverhead)
	for _, f := range frames {
		args = append(args, streamID(f.seq), f.data, f.withCitations, strconv.FormatBool(f.gap))
	}
	if err := appendFrames.Run(ctx, r.client, []string{streamKey(turnID)}, args...).Err(); err != nil {
		return fmt.Errorf("append chat turn frames: %w", err)
	}
	return nil
}

func (r *Relay) refresh(ctx context.Context, turnID string) error {
	if err := r.client.Expire(ctx, streamKey(turnID), streamTTL).Err(); err != nil {
		return fmt.Errorf("refresh chat turn relay: %w", err)
	}
	return nil
}

func (r *Relay) read(ctx context.Context, turnID string, after int64, block time.Duration) ([]frame, error) {
	streams, err := r.client.XRead(ctx, &redis.XReadArgs{
		Streams: []string{streamKey(turnID), streamID(after)}, Count: streamReadCount, Block: block,
	}).Result()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read chat turn relay: %w", err)
	}
	if len(streams) == 0 {
		return nil, nil
	}
	result := make([]frame, 0, len(streams[0].Messages))
	for _, message := range streams[0].Messages {
		seq, err := strconv.ParseInt(strings.TrimSuffix(message.ID, "-0"), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("read chat turn frame sequence: %w", err)
		}
		data, dataOK := message.Values["data"].(string)
		cited, citedOK := message.Values["cited"].(string)
		gap, gapOK := message.Values["gap"].(string)
		result = append(result, frame{seq: seq, data: data, withCitations: cited, gap: !dataOK || !citedOK || !gapOK || gap == "true"})
	}
	return result, nil
}

func (r *Relay) nudge(ctx context.Context, turnID string) error {
	if err := r.client.Publish(ctx, cancelChannel, turnID).Err(); err != nil {
		return fmt.Errorf("publish chat turn cancel: %w", err)
	}
	return nil
}

func (r *Relay) listen(ctx context.Context, nudge func(string)) {
	sub := r.client.Subscribe(ctx, cancelChannel)
	defer func() { _ = sub.Close() }()
	ch := sub.Channel()
	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-ch:
			if !ok {
				return
			}
			nudge(msg.Payload)
		}
	}
}
