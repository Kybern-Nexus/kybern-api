package publiccache

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

type ScriptRunner interface {
	RunScript(context.Context, string, []string, ...any) ([]any, error)
}

type RedisStore struct {
	redis ScriptRunner
}

func NewRedisStore(redis ScriptRunner) (*RedisStore, error) {
	if redis == nil {
		return nil, errors.New("public cache Redis client is required")
	}
	return &RedisStore{redis: redis}, nil
}

const lookupScript = `
local generation = redis.call('GET', KEYS[1])
if not generation then generation = '0' end
local payload = redis.call('GET', KEYS[2] .. ':' .. generation)
if not payload then return {generation, '', 0} end
return {generation, payload, 1}
`

func (store *RedisStore) Lookup(ctx context.Context, group, keyHash string) (Record, bool, error) {
	if store == nil || store.redis == nil || !validGroup(group) || !validHash(keyHash) {
		return Record{}, false, ErrInvalidCache
	}
	values, err := store.redis.RunScript(ctx, lookupScript, []string{generationKey(group), entryPrefix(group, keyHash)})
	if err != nil {
		return Record{}, false, err
	}
	if len(values) != 3 {
		return Record{}, false, fmt.Errorf("unexpected Redis cache lookup result length %d", len(values))
	}
	generation, err := redisInt64(values[0])
	if err != nil {
		return Record{}, false, fmt.Errorf("decode cache generation: %w", err)
	}
	found, err := redisInt64(values[2])
	if err != nil {
		return Record{}, false, fmt.Errorf("decode cache hit state: %w", err)
	}
	payload, ok := values[1].(string)
	if !ok {
		return Record{}, false, fmt.Errorf("decode cache payload type %T", values[1])
	}
	return Record{Generation: generation, Payload: []byte(payload)}, found == 1, nil
}

const putScript = `
local generation = redis.call('GET', KEYS[1])
if not generation then generation = '0' end
if generation ~= tostring(ARGV[1]) then return {0} end
redis.call('SET', KEYS[2], ARGV[2], 'PX', ARGV[3])
return {1}
`

func (store *RedisStore) Put(ctx context.Context, group, keyHash string, generation int64, payload []byte, ttl time.Duration) (bool, error) {
	if store == nil || store.redis == nil || !validGroup(group) || !validHash(keyHash) || generation < 0 || ttl <= 0 {
		return false, ErrInvalidCache
	}
	values, err := store.redis.RunScript(ctx, putScript, []string{
		generationKey(group), entryPrefix(group, keyHash) + ":" + strconv.FormatInt(generation, 10),
	}, generation, payload, ttl.Milliseconds())
	if err != nil {
		return false, err
	}
	if len(values) != 1 {
		return false, fmt.Errorf("unexpected Redis cache write result length %d", len(values))
	}
	stored, err := redisInt64(values[0])
	if err != nil {
		return false, fmt.Errorf("decode cache write state: %w", err)
	}
	return stored == 1, nil
}

const invalidateScript = `
local generation = redis.call('INCR', KEYS[1])
return {generation}
`

func (store *RedisStore) Invalidate(ctx context.Context, group string) error {
	if store == nil || store.redis == nil || !validGroup(group) {
		return ErrInvalidCache
	}
	values, err := store.redis.RunScript(ctx, invalidateScript, []string{generationKey(group)})
	if err != nil {
		return err
	}
	if len(values) != 1 {
		return fmt.Errorf("unexpected Redis invalidation result length %d", len(values))
	}
	_, err = redisInt64(values[0])
	return err
}

func generationKey(group string) string {
	return "kybern:public-cache:{" + group + "}:generation"
}

func entryPrefix(group, keyHash string) string {
	return "kybern:public-cache:{" + group + "}:entry:" + keyHash
}

func validHash(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, character := range value {
		if !strings.ContainsRune("0123456789abcdef", character) {
			return false
		}
	}
	return true
}

func redisInt64(value any) (int64, error) {
	switch typed := value.(type) {
	case int64:
		return typed, nil
	case string:
		return strconv.ParseInt(typed, 10, 64)
	default:
		return 0, fmt.Errorf("unexpected Redis integer type %T", value)
	}
}
