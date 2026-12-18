package ratelimit

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// gcra is the generic cell rate algorithm in one atomic script. A key holds one number, the
// theoretical arrival time of the next token in milliseconds; a bucket of burst B refilling one
// token every `interval` ms allows a request when the key is at most (B-1) intervals ahead of now.
// Time comes from the Redis server, so replicas with different clocks agree. The key expires once
// the bucket would be full again, so idle keys cost nothing.
//
// KEYS[1] the bucket; ARGV[1] interval in ms; ARGV[2] burst; ARGV[3] "1" to spend a token, "0" to look.
// Returns {allowed (1 or 0), wait in ms}.
const gcra = `
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local interval = tonumber(ARGV[1])
local burst = tonumber(ARGV[2])
local tat = tonumber(redis.call('GET', KEYS[1]))
if tat == nil or tat < now then tat = now end
local allowAt = tat - (burst - 1) * interval
if now < allowAt then
  return {0, allowAt - now}
end
if ARGV[3] == '1' then
  tat = tat + interval
  redis.call('SET', KEYS[1], string.format('%d', tat), 'PX', (tat - now) + 1000)
end
return {1, 0}
`

var gcraScript = redis.NewScript(gcra)

// Redis is a Store whose buckets live in Redis, so that every replica of a role shares them.
type Redis struct {
	Client redis.Scripter
	// Prefix starts every key; it keeps classes (and installations sharing a Redis) apart.
	Prefix string
	Rule   Rule
}

// NewRedis returns the store for one rule, or nil when the rule is "no limit".
func NewRedis(c redis.Scripter, prefix string, r Rule) *Redis {
	if r.PerMinute <= 0 {
		return nil
	}
	return &Redis{Client: c, Prefix: prefix, Rule: r}
}

func (r *Redis) run(ctx context.Context, key string, spend bool) (bool, time.Duration, error) {
	interval := max(1, (60_000+int64(r.Rule.PerMinute)-1)/int64(r.Rule.PerMinute)) // ms per token, rounded up
	burst := max(r.Rule.Burst, 1)
	flag := "0"
	if spend {
		flag = "1"
	}
	res, err := gcraScript.Run(ctx, r.Client, []string{r.Prefix + ":" + key}, interval, burst, flag).Slice()
	if err != nil {
		return false, 0, err
	}
	if len(res) != 2 {
		return false, 0, fmt.Errorf("rate limit script returned %d values", len(res))
	}
	allowed, ok1 := res[0].(int64)
	wait, ok2 := res[1].(int64)
	if !ok1 || !ok2 {
		return false, 0, errors.New("rate limit script returned unexpected types")
	}
	return allowed == 1, time.Duration(wait) * time.Millisecond, nil
}

// Take implements Store.
func (r *Redis) Take(ctx context.Context, key string) (bool, time.Duration, error) {
	if r == nil {
		return true, 0, nil
	}
	return r.run(ctx, key, true)
}

// Blocked implements Store.
func (r *Redis) Blocked(ctx context.Context, key string) (bool, time.Duration, error) {
	if r == nil {
		return false, 0, nil
	}
	ok, wait, err := r.run(ctx, key, false)
	return !ok, wait, err
}
